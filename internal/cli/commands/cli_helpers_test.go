package commands

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"
)

// runWithInput runs cmd with args, keeping cli.Exit from exiting the test,
// with input as its stdin.
func runWithInput(t *testing.T, cmd *cli.Command, input string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}
	cmd.Reader = strings.NewReader(input)
	stdout, stderr = captureStreams(t, func() { err = cmd.Run(context.Background(), args) })
	return stdout, stderr, err
}

// exitCode is the exit code err leads to.
func exitCode(err error) int {
	var exit cli.ExitCoder
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}
