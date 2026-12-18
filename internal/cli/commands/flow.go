package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/bsreeram08/apigent/internal/assertions"
	"github.com/bsreeram08/apigent/internal/brand"
	"github.com/bsreeram08/apigent/internal/core/template"
	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/flow"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/internal/resolve"
	"github.com/bsreeram08/apigent/internal/runner"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/pkg/types"
)

// FlowCommand runs flows: saved requests in order, each step able to use
// values from earlier responses (see package flow).
func FlowCommand(db storage.DB, envStorage env.Store, runnerOpts ...runner.Option) *cli.Command {
	return &cli.Command{
		Name:  "flow",
		Usage: "Run saved requests in order; vars use earlier steps' {{STEP.status}}, {{STEP.header.NAME}}, {{STEP.body[.PATH]}}",
		Commands: []*cli.Command{
			{
				Name:      "run",
				Usage:     "Run a YAML flow (name; steps: id, request, vars, assert); stops at the first failure",
				UsageText: "apigent flow run checkout.yaml --env beta [--until order] [--json]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "env", Aliases: []string{"e"}, Usage: "Environment"},
					&cli.StringSliceFlag{Name: "var", Aliases: []string{"v"}, Usage: "Variable (key=value)"},
					&cli.StringFlag{Name: "until", Usage: "Stop after this step"},
					&cli.BoolFlag{Name: "dry-run", Usage: "Check only; send nothing"},
					&cli.StringFlag{Name: "timeout", Usage: "Request timeout (e.g. 5s)"},
					confirmEnvFlagDef(),
					&cli.BoolFlag{Name: "json", Aliases: []string{"j"}, Usage: "JSON output"},
				},
				Action: jsonAction(func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return cli.Exit("pass one flow file: apigent flow run FILE", 2)
					}
					f, err := flow.Load(c.Args().Get(0))
					if err != nil {
						return cli.Exit(err.Error(), 2)
					}
					last := len(f.Steps) - 1
					if until := c.String("until"); until != "" {
						if last = f.StepIndex(until); last < 0 {
							return cli.Exit(fmt.Sprintf("--until: flow %q has no step %q", f.Name, until), 2)
						}
					}
					if timeout := c.String("timeout"); timeout != "" {
						if _, err := time.ParseDuration(timeout); err != nil {
							return cli.Exit(fmt.Sprintf("invalid --timeout %q", timeout), 2)
						}
					}
					runEnv, err := runEnvOf(envStorage, c.String("env"))
					if err != nil {
						return err
					}
					in, err := newRunInput(ctx, c)
					if err != nil {
						return err
					}
					fr := &flowRun{db: db, envStorage: envStorage, runnerOpts: runnerOpts, c: c, in: in, f: f, steps: f.Steps[:last+1], env: runEnv}
					return fr.run(ctx)
				}),
			},
		},
	}
}

// runEnvOf returns the environment named name, or the active one when name
// is empty (nil when there is none).
func runEnvOf(envStorage env.Store, name string) (*env.Environment, error) {
	if name != "" {
		e, err := envStorage.GetEnvByName(name)
		if err != nil || e == nil {
			return nil, fmt.Errorf("environment '%s' not found", name)
		}
		return e, nil
	}
	if active, err := envStorage.GetActiveEnv(); err == nil && active != "" {
		if e, err := envStorage.GetEnvByName(active); err == nil {
			return e, nil
		}
	}
	return nil, nil
}

type flowRun struct {
	db         storage.DB
	envStorage env.Store
	runnerOpts []runner.Option
	c          *cli.Command
	in         *runInput
	f          *flow.Flow
	steps      []flow.Step
	env        *env.Environment
}

// flowOutput is the result of `flow run --json`.
type flowOutput struct {
	Flow        string           `json:"flow"`
	OK          bool             `json:"ok"`
	DryRun      bool             `json:"dry_run,omitempty"`
	Environment string           `json:"environment,omitempty"`
	Steps       []flowStepOutput `json:"steps"`
	// NotRun are the steps left out after a failed one.
	NotRun     []string `json:"not_run,omitempty"`
	DurationMs int64    `json:"duration_ms"`
}

// flowStepOutput is one step: its id and the run output of its request (as
// `run --json` prints it), or, for a dry run, its request and references.
type flowStepOutput struct {
	Step string `json:"step"`
	runOutput
	Refs []string `json:"refs,omitempty"`
}

func (fr *flowRun) run(ctx context.Context) error {
	c := fr.c
	jsonOut := jsonOutput(c)
	reqs := make([]*types.SavedRequest, len(fr.steps))
	asserts := make([][]assertions.Assertion, len(fr.steps))
	for i, step := range fr.steps {
		req, err := fr.db.GetRequestByName(step.Request)
		if err != nil {
			return fmt.Errorf("flow %q, step %q: request not found: %s", fr.f.Name, step.ID, step.Request)
		}
		if err := fr.in.check(c, req); err != nil {
			return err
		}
		// An ask variable is typed by a person on every run; an agent
		// cannot set one through a flow file either.
		if agentMode(c) {
			for _, name := range resolve.AskVariables(req) {
				if _, set := step.Vars[name]; set {
					return cli.Exit(fmt.Sprintf("flow %q, step %q: %s is asked every run and cannot be set by an agent", fr.f.Name, step.ID, name), 2)
				}
			}
		}
		if timeout := c.String("timeout"); timeout != "" {
			copy := *req
			copy.Timeout = timeout
			req = &copy
		}
		reqs[i] = req
		asserts[i], _ = assertions.NewCLIParser().ParseSlice(step.Assert) // checked by flow.Load
	}
	out := flowOutput{Flow: fr.f.Name, Environment: envName(fr.env)}
	if c.Bool("dry-run") {
		return fr.printPlan(out, reqs)
	}
	// One check for the whole flow, before anything is sent.
	if err := newProtectGuard(c, fr.env).check(reqs...); err != nil {
		return err
	}

	start := time.Now()
	strict := agentMode(c)
	planner := runner.NewRunner(fr.db, fr.envStorage)
	runtime := make(map[string]resolve.Var)
	outputs := make(map[string]flow.Output)
	var failure error
	for i, step := range fr.steps {
		req := reqs[i]
		stepOut := flowStepOutput{Step: step.ID}
		vars, err := fr.stepVars(step, req, runtime, outputs)
		if err != nil {
			stepOut.runOutput = runOutput{Request: req.Name, Environment: out.Environment, Error: err.Error(), FailurePhase: runner.FailurePhaseRequestBuild}
			out.Steps = append(out.Steps, stepOut)
			failure = fmt.Errorf("step %q: %w", step.ID, err)
			fr.markNotRun(&out, i+1)
			break
		}
		scopes := fr.stepScopes(req, vars, runtime)
		if err := fr.in.fill(ctx, planner, req, scopes); err != nil {
			return err
		}
		scopes = fr.stepScopes(req, vars, runtime) // with values just typed

		execution := runner.NewRunner(fr.db, fr.envStorage, fr.runnerOpts...).RunSavedRequestInScopes(ctx, req, scopes)
		// An extracted value that holds a secret of its step (a redacted
		// field, say) stays secret in the steps after it.
		stepSecrets := execution.Secrets()
		for key, value := range execution.Result.DirtyVars {
			runtime[key] = resolve.Var{Value: value, Origin: execution.Result.DirtyVarOrigins[key], Secret: runtime[key].Secret || redact.Replace(value, stepSecrets) != value}
		}
		rec := execution.Record(envName(fr.env))
		if rec == nil {
			// Skipped by run_if or a script: later references to it fail.
			stepOut.runOutput = skippedOutput(execution, out.Environment)
			out.Steps = append(out.Steps, stepOut)
			continue
		}
		if execution.Response != nil {
			if len(asserts[i]) > 0 {
				applyCLIAssertions(rec, execution, asserts[i])
			}
			outputs[step.ID] = flow.Output{Status: execution.Response.StatusCode, Headers: execution.Response.Headers, Body: execution.Response.Body, Secrets: execution.Secrets()}
		}
		if err := fr.db.SaveHistory(rec); err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to save execution record: %v\n", err)
		}
		stepOut.runOutput = executionOutput(execution, rec, strict)
		stepOut.OK = !rec.Failed()
		if rec.Failed() && stepOut.Error == "" {
			stepOut.Error = runner.FailureReason(rec)
		}
		out.Steps = append(out.Steps, stepOut)
		if rec.Failed() {
			failure = fmt.Errorf("step %q failed: %s", step.ID, runner.FailureReason(rec))
			fr.markNotRun(&out, i+1)
			break
		}
	}
	out.OK = failure == nil
	out.DurationMs = time.Since(start).Milliseconds()
	if jsonOut {
		if err := writeJSONLine(os.Stdout, out); err != nil {
			return err
		}
		return markReported(failure)
	}
	printFlow(os.Stdout, out)
	return failure
}

func (fr *flowRun) markNotRun(out *flowOutput, from int) {
	for _, step := range fr.steps[from:] {
		out.NotRun = append(out.NotRun, step.ID)
	}
}

// stepVars fills step's vars from the run's scopes and the outputs of the
// steps before it.
func (fr *flowRun) stepVars(step flow.Step, req *types.SavedRequest, runtime map[string]resolve.Var, outputs map[string]flow.Output) (map[string]resolve.Var, error) {
	refs := make(map[string]resolve.Var)
	why := make(map[string]string)
	for name, ref := range fr.f.Refs(step) {
		output, ok := outputs[ref.Step]
		if !ok {
			why[name] = fmt.Sprintf("step %q got no response", ref.Step)
			continue
		}
		value, secret, err := output.Value(ref)
		if err != nil {
			why[name] = err.Error()
			continue
		}
		refs[name] = resolve.Var{Value: value, Secret: secret}
	}
	base := fr.in.scopes(fr.db, fr.env, req.Collection)
	base.Runtime = runtime
	vars, problems := resolve.FillValues(step.Vars, base, refs)
	// A var that uses a sensitively named variable or reference
	// ({{API_TOKEN}}, {{login.body.access_token}}) is secret too, whatever
	// the var is called.
	for key, v := range vars {
		for _, name := range template.ExtractVarNames(step.Vars[key]) {
			if redact.SensitiveName(name) {
				v.Secret = true
			}
		}
		vars[key] = v
	}
	if len(problems) == 0 {
		for _, name := range resolve.AskVariables(req) {
			if v, set := vars[name]; set {
				if err := checkAskValue(name, v.Value); err != nil {
					return nil, err
				}
			}
		}
		return vars, nil
	}
	msgs := make([]string, 0, len(problems))
	for _, p := range problems {
		if reason, ok := why[p.Variable]; ok {
			msgs = append(msgs, fmt.Sprintf("%s: {{%s}}: %s", p.Location, p.Variable, reason))
		} else {
			msgs = append(msgs, fmt.Sprintf("%s: %s", p.Location, p.Message))
		}
	}
	return nil, fmt.Errorf("%s", strings.Join(msgs, "; "))
}

// stepScopes are the scopes of req in a step: the step's vars over the
// run's --var values (the CLI scope), and the values extracted by earlier
// steps, except those the step's vars set.
func (fr *flowRun) stepScopes(req *types.SavedRequest, vars map[string]resolve.Var, runtime map[string]resolve.Var) resolve.Scopes {
	cliVars := make(map[string]string, len(fr.in.vars)+len(vars))
	secret := make(map[string]bool, len(fr.in.secret)+len(vars))
	for k, v := range fr.in.vars {
		cliVars[k] = v
	}
	for k, v := range fr.in.secret {
		secret[k] = v
	}
	for k, v := range vars {
		cliVars[k] = v.Value
		secret[k] = v.Secret
	}
	s := runner.ScopesFor(fr.db, fr.env, req.Collection, cliVars)
	s.CLISecrets = secret
	s.Runtime = make(map[string]resolve.Var, len(runtime))
	for k, v := range runtime {
		if _, set := vars[k]; !set {
			s.Runtime[k] = v
		}
	}
	return s
}

// printPlan prints the steps that would run, after checking that every
// request exists: dry runs send nothing.
func (fr *flowRun) printPlan(out flowOutput, reqs []*types.SavedRequest) error {
	out.DryRun, out.OK = true, true
	for i, step := range fr.steps {
		refs := make([]string, 0)
		for name := range fr.f.Refs(step) {
			refs = append(refs, name)
		}
		sort.Strings(refs)
		method := reqs[i].Method
		if method == "" {
			method = "GET"
		}
		out.Steps = append(out.Steps, flowStepOutput{Step: step.ID, runOutput: runOutput{Request: reqs[i].Name, Collection: reqs[i].Collection, OK: true, Method: method}, Refs: refs})
	}
	if jsonOutput(fr.c) {
		return writeJSONLine(os.Stdout, out)
	}
	fmt.Fprintf(os.Stdout, "%s: %d %s, nothing sent\n", out.Flow, len(out.Steps), pluralizeWord(len(out.Steps), "step", "steps"))
	for _, s := range out.Steps {
		line := fmt.Sprintf("  %-12s %-7s %s", s.Step, s.Method, s.Request)
		if len(s.Refs) > 0 {
			line += "  uses " + strings.Join(s.Refs, ", ")
		}
		fmt.Fprintln(os.Stdout, line)
	}
	return nil
}

func printFlow(w io.Writer, out flowOutput) {
	ok := 0
	for _, s := range out.Steps {
		mark := "✓"
		detail := fmt.Sprintf("%d  %dms", s.Status, s.DurationMs)
		switch {
		case s.Skipped:
			mark, detail = "-", "skipped: "+s.SkipReason
		case !s.OK:
			mark = "✗"
			if s.Status == 0 {
				detail = s.Error
			} else if s.Error != "" {
				detail += "  " + s.Error
			}
			if s.ShortID != "" {
				detail += fmt.Sprintf("  (inspect: %s diag %s)", brand.Name, s.ShortID)
			}
		default:
			ok++
		}
		fmt.Fprintf(w, "%s %-12s %-20s %s\n", mark, s.Step, s.Request, detail)
	}
	summary := fmt.Sprintf("%s: %d of %d %s ok", out.Flow, ok, len(out.Steps)+len(out.NotRun), pluralizeWord(len(out.Steps)+len(out.NotRun), "step", "steps"))
	if len(out.NotRun) > 0 {
		summary += "; not run: " + strings.Join(out.NotRun, ", ")
	}
	fmt.Fprintln(w, summary)
}
