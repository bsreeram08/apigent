package commands

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/internal/resolve"
	"github.com/bsreeram08/apigent/internal/runner"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

// varsStdinFlag makes run read secret CLI values as JSON from stdin.
const varsStdinFlag = "vars-stdin"

// runInput holds the CLI scope of one run: values from --var, from
// --vars-stdin, and those typed at a prompt.
type runInput struct {
	vars map[string]string
	// secret names the values that are secret: read from --vars-stdin or
	// typed at a hidden prompt. They are masked in records and output.
	secret map[string]bool
	// flagged names the variables set with --var.
	flagged map[string]bool
	// agent is set in agent mode, where an ask variable cannot be set with
	// --var.
	agent bool
	// prompt asks the user for a value; nil when the run must not prompt.
	prompt func(ctx context.Context, label string, hidden bool) (string, error)
}

// runStdinIsTerminal reports whether stdin is a terminal; run only prompts
// for unfilled placeholders on one. Replaced in tests.
var runStdinIsTerminal = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// runPrompt asks for one value on stderr and reads it from stdin, without
// echo when hidden. Ctrl+C (which cancels ctx) stops it and restores the
// terminal. Replaced in tests.
var runPrompt = func(ctx context.Context, label string, hidden bool) (string, error) {
	fd := int(os.Stdin.Fd())
	fmt.Fprintf(os.Stderr, "%s: ", label)
	var state *term.State
	if hidden {
		state, _ = term.GetState(fd)
	}
	type read struct {
		value string
		err   error
	}
	done := make(chan read, 1)
	go func() {
		if hidden {
			b, err := term.ReadPassword(fd)
			done <- read{string(b), err}
			return
		}
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err == io.EOF && line != "" {
			err = nil
		}
		done <- read{line, err}
	}()
	select {
	case r := <-done:
		if hidden {
			fmt.Fprintln(os.Stderr)
		}
		return strings.TrimRight(r.value, "\r\n"), r.err
	case <-ctx.Done():
		if state != nil {
			_ = term.Restore(fd, state)
		}
		fmt.Fprintln(os.Stderr)
		return "", ctx.Err()
	}
}

// newRunInput reads the CLI scope of c: --var values, then --vars-stdin
// values, which win. Prompting is enabled when c may prompt.
func newRunInput(ctx context.Context, c *cli.Command) (*runInput, error) {
	in := &runInput{
		vars:    make(map[string]string),
		secret:  make(map[string]bool),
		flagged: make(map[string]bool),
		agent:   agentMode(c),
	}
	for _, pair := range c.StringSlice("var") {
		if idx := strings.Index(pair, "="); idx != -1 {
			in.vars[pair[:idx]] = pair[idx+1:]
			in.flagged[pair[:idx]] = true
		}
	}
	if c.Bool(varsStdinFlag) {
		var values map[string]string
		if err := json.NewDecoder(os.Stdin).Decode(&values); err != nil {
			return nil, cli.Exit("--"+varsStdinFlag+" needs a JSON object of strings on stdin", 2)
		}
		for name, value := range values {
			in.vars[name] = value
			in.secret[name] = true
			delete(in.flagged, name)
		}
	} else if canPrompt(c, runStdinIsTerminal) {
		in.prompt = runPrompt
	}
	return in, nil
}

// scopes are the resolution scopes of a run of a request in collection.
func (in *runInput) scopes(db storage.DB, runEnv *env.Environment, collection string) resolve.Scopes {
	s := runner.ScopesFor(db, runEnv, collection, in.vars)
	s.CLISecrets = in.secret
	return s
}

// check refuses, in agent mode, --var values for the ask variables of req:
// those are typed by a person, never supplied by an agent. In every mode it
// refuses ask values too short to be masked in records.
func (in *runInput) check(c *cli.Command, req *types.SavedRequest) error {
	for _, name := range resolve.AskVariables(req) {
		if v, ok := in.vars[name]; ok {
			if err := checkAskValue(name, v); err != nil {
				return err
			}
		}
	}
	if !in.agent {
		return nil
	}
	var set []string
	for _, name := range resolve.AskVariables(req) {
		if in.flagged[name] {
			set = append(set, name)
		}
	}
	if len(set) == 0 {
		return nil
	}
	return cli.Exit(fmt.Sprintf("%s %s asked every run and cannot be set by an agent: a person runs %q in a terminal, or approves the value in an MCP client", strings.Join(set, ", "), isOrAre(len(set)), req.Name), 2)
}

func isOrAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// fill asks for every placeholder of req that scopes leave unfilled, when
// the run may prompt. Values typed for ask variables, secret-marked or
// sensitively named variables are hidden and kept secret. Pre-request
// scripts run first (as in a dry run), so a value a script sets is not
// asked for.
func (in *runInput) fill(ctx context.Context, planner *runner.Runner, req *types.SavedRequest, scopes resolve.Scopes) error {
	if in.prompt == nil {
		return nil
	}
	plan := planner.PlanSavedRequest(ctx, req, scopes)
	if plan.Result.Error != "" || plan.Result.Skipped {
		return nil // the run itself reports it
	}
	ask := make(map[string]bool)
	for _, name := range resolve.AskVariables(req) {
		ask[name] = true
	}
	for _, name := range plan.Result.Problems.Missing() {
		hidden := ask[name] || scopes.EnvSecrets[name] || scopes.CollectionSecrets[name] || redact.SensitiveName(name)
		if err := in.ask(ctx, name, hidden, ask[name]); err != nil {
			return err
		}
	}
	return nil
}

// askOnce asks, before a data-driven run, for the ask variables of req
// that neither --var nor the data file's columns provide.
func (in *runInput) askOnce(ctx context.Context, req *types.SavedRequest, columns []string) error {
	provided := make(map[string]bool, len(columns))
	for _, col := range columns {
		provided[col] = true
	}
	var missing []string
	for _, name := range resolve.AskVariables(req) {
		if _, ok := in.vars[name]; !ok && !provided[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 || in.prompt == nil {
		return nil
	}
	sort.Strings(missing)
	for _, name := range missing {
		if err := in.ask(ctx, name, true, true); err != nil {
			return err
		}
	}
	return nil
}

func (in *runInput) ask(ctx context.Context, name string, hidden, everyRun bool) error {
	label := name
	switch {
	case everyRun:
		label += " (hidden, asked every run)"
	case hidden:
		label += " (hidden)"
	}
	value, err := in.prompt(ctx, label, hidden)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("cancelled while asking for %s", name)
		}
		return fmt.Errorf("failed to read %s: %w", name, err)
	}
	if value == "" {
		return fmt.Errorf("no value entered for %s", name)
	}
	if everyRun {
		if err := checkAskValue(name, value); err != nil {
			return err
		}
	}
	in.vars[name] = value
	if hidden {
		in.secret[name] = true
	}
	return nil
}

// checkAskValue refuses a value for ask variable name that is too short to
// be masked wherever it appears in an execution record.
func checkAskValue(name, value string) error {
	if len(value) < redact.MinSecretLen {
		return fmt.Errorf("%s is shorter than %d characters, too short to keep out of execution records; nothing was sent", name, redact.MinSecretLen)
	}
	return nil
}
