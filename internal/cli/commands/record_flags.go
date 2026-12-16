package commands

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

// Flags shared by save and edit that decide how a saved request treats
// per-run secrets: ask variables, and response values kept out of
// execution records.
const (
	askFlag          = "ask"
	redactFlag       = "redact"
	noRecordBodyFlag = "no-record-body"
)

var variableNamePattern = regexp.MustCompile(`^\w+$`)

func recordFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringSliceFlag{
			Name:  askFlag,
			Usage: "Ask for this variable every run, hidden, never stored (= {{NAME:ask}})",
		},
		&cli.StringSliceFlag{
			Name:  redactFlag,
			Usage: "Mask a response value in records: jsonpath:$.a.b or header:NAME",
		},
		&cli.BoolFlag{
			Name:  noRecordBodyFlag,
			Usage: "Keep response bodies out of records",
		},
	}
}

// checkRecordFlags validates the --ask and --redact values of c.
func checkRecordFlags(c *cli.Command, names ...string) error {
	for _, flag := range names {
		for _, value := range c.StringSlice(flag) {
			switch flag {
			case askFlag, "remove-ask":
				if !variableNamePattern.MatchString(value) {
					return cli.Exit(fmt.Sprintf("--%s %q: expected a variable name (letters, digits, _)", flag, value), 2)
				}
			case redactFlag:
				if err := redact.ValidResponseRule(value); err != nil {
					return cli.Exit(err.Error(), 2)
				}
			}
		}
	}
	return nil
}

// applyRecordFlags sets the ask variables and record options of c on req
// and describes what changed.
func applyRecordFlags(c *cli.Command, req *types.SavedRequest) []string {
	var changes []string
	for _, name := range c.StringSlice(askFlag) {
		if !containsString(req.Ask, name) {
			req.Ask = append(req.Ask, name)
			changes = append(changes, "ask "+name+" every run")
		}
	}
	for _, rule := range c.StringSlice(redactFlag) {
		rule = strings.TrimSpace(rule)
		if !containsString(req.RedactResponse, rule) {
			req.RedactResponse = append(req.RedactResponse, rule)
			changes = append(changes, "redact "+rule)
		}
	}
	if c.Bool(noRecordBodyFlag) && !req.NoRecordBody {
		req.NoRecordBody = true
		changes = append(changes, "response bodies not recorded")
	}
	return changes
}

func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func removeString(list []string, s string) ([]string, bool) {
	out := list[:0:0]
	removed := false
	for _, item := range list {
		if item == s {
			removed = true
			continue
		}
		out = append(out, item)
	}
	return out, removed
}
