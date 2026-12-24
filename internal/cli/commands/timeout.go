package commands

import (
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

const timeoutFlag = "timeout"

// checkTimeoutFlag makes a --timeout that is not a positive duration a usage
// error. Commands call it before they do anything else.
func checkTimeoutFlag(c *cli.Command) error {
	if !c.IsSet(timeoutFlag) {
		return nil
	}
	if _, err := types.ParseTimeout(c.String(timeoutFlag)); err != nil {
		return cli.Exit("--"+timeoutFlag+" "+err.Error(), 2)
	}
	return nil
}

// withTimeoutFlag returns req with --timeout, when given, in place of its
// saved timeout. req itself is not changed.
func withTimeoutFlag(c *cli.Command, req *types.SavedRequest) *types.SavedRequest {
	if !c.IsSet(timeoutFlag) {
		return req
	}
	override := *req
	override.Timeout = c.String(timeoutFlag)
	return &override
}
