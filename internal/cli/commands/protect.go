package commands

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

// A protected environment (env protect) is a guardrail for production: in
// agent mode it refuses requests that change data and changes to itself;
// otherwise a person confirms such requests by typing its name, or passes
// --confirm-env <name> in scripts. GET, HEAD and OPTIONS always run.

const confirmEnvFlag = "confirm-env"

func confirmEnvFlagDef() cli.Flag {
	return &cli.StringFlag{
		Name:  confirmEnvFlag,
		Usage: "Protected environment's name: send writes without asking (not in agent mode)",
	}
}

// protectedConfirmIsInteractive reports whether a run may ask to confirm
// a protected environment; replaced in tests.
var protectedConfirmIsInteractive = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// protectGuard checks the requests a run sends to its environment. Once a
// person confirmed, later requests of the same run are not asked again.
type protectGuard struct {
	c         *cli.Command
	env       *env.Environment
	confirmed bool
}

func newProtectGuard(c *cli.Command, e *env.Environment) *protectGuard {
	return &protectGuard{c: c, env: e}
}

// check returns an error when reqs may not be sent to the guard's
// environment: a protected environment, a request that changes data (or
// --persist, which changes the environment), and agent mode, a refused or
// failed confirmation, or no way to ask.
func (g *protectGuard) check(reqs ...*types.SavedRequest) error {
	if g == nil || g.env == nil || !g.env.Protected || g.confirmed {
		return nil
	}
	var writes []string
	for _, req := range reqs {
		if req != nil && env.WriteMethod(req.Method) {
			writes = append(writes, fmt.Sprintf("%s %q", strings.ToUpper(req.Method), req.Name))
		}
	}
	persist := g.c.Bool("persist")
	if len(writes) == 0 && !persist {
		return nil
	}
	what := strings.Join(writes, ", ")
	if persist {
		if what != "" {
			what += " and "
		}
		what += "--persist"
	}
	name := g.env.Name
	if agentMode(g.c) {
		return cli.Exit(fmt.Sprintf("environment %q is protected: agent mode may only send GET, HEAD and OPTIONS requests to it, not %s; ask a person to run this", name, what), 2)
	}
	if confirm := g.c.String(confirmEnvFlag); confirm != "" {
		if confirm != name {
			return cli.Exit(fmt.Sprintf("--confirm-env %q does not match the protected environment %q", confirm, name), 2)
		}
		g.confirmed = true
		return nil
	}
	if !canPrompt(g.c, protectedConfirmIsInteractive) {
		return cli.Exit(fmt.Sprintf("environment %q is protected: pass --confirm-env %s to send %s", name, name, what), 2)
	}
	fmt.Fprintf(os.Stderr, "Environment %q is protected. This run sends %s.\nType the environment name to continue: ", name, what)
	answer, _ := bufio.NewReader(commandReader(g.c)).ReadString('\n')
	if strings.TrimSpace(answer) != name {
		return fmt.Errorf("not confirmed: nothing was sent to protected environment %q", name)
	}
	g.confirmed = true
	return nil
}

// refuseProtectedChange refuses, in agent mode, a command that changes or
// deletes the protected environment e.
func refuseProtectedChange(c *cli.Command, e *env.Environment, action string) error {
	if e == nil || !e.Protected || !agentMode(c) {
		return nil
	}
	return cli.Exit(fmt.Sprintf("environment %q is protected: agent mode cannot %s it; ask a person to do this", e.Name, action), 2)
}

// CollectionRunGuard returns the protected-environment check of a
// collection run against e, called with the collection's requests before
// anything is sent and again after each reload. A confirmation holds for
// the whole run. In JSON mode a refusal is printed as a JSON error.
func CollectionRunGuard(c *cli.Command, e *env.Environment) func([]*types.SavedRequest) error {
	guard := newProtectGuard(c, e)
	return func(reqs []*types.SavedRequest) error {
		err := guard.check(reqs...)
		if err != nil && jsonOutput(c) {
			return reportJSONError(os.Stdout, err)
		}
		return err
	}
}
