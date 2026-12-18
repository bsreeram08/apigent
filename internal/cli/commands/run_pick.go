package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/bsreeram08/apigent/internal/client"
	"github.com/bsreeram08/apigent/internal/extract"
	"github.com/urfave/cli/v3"
)

const pickFlag = "pick"

// picks are the --pick expressions of a run: the parts of each response to
// print instead of the whole body.
type picks []string

// picksOf returns the --pick expressions of c, refusing empty ones and
// combinations that print no response.
func picksOf(c *cli.Command) (picks, error) {
	exprs := c.StringSlice(pickFlag)
	for _, expr := range exprs {
		expr = strings.TrimSpace(expr)
		if expr == "" || expr == "header:" {
			return nil, cli.Exit("--pick needs a path ($.data.id) or header:NAME", 2)
		}
	}
	if len(exprs) > 0 && c.Bool("dry-run") {
		return nil, cli.Exit("--pick cannot be combined with --dry-run (nothing is received)", 2)
	}
	return picks(exprs), nil
}

// apply replaces the body and response headers of out with the picked
// values. out is already masked, so the picked values are too. When an
// expression does not fit the response, out keeps its body, fails, and the
// error is returned.
func (p picks) apply(out runOutput) (runOutput, error) {
	if len(p) == 0 || out.Skipped || out.DryRun || out.Status == 0 {
		return out, nil
	}
	var body []byte
	switch b := out.Body.(type) {
	case json.RawMessage:
		body = b
	case string:
		body = []byte(b)
	}
	headers := make(map[string][]string, len(out.ResponseHeaders))
	for key, value := range out.ResponseHeaders {
		headers[key] = []string{value}
	}
	picked := make(map[string]json.RawMessage, len(p))
	for _, expr := range p {
		value, err := extract.Pick(body, headers, expr)
		if err != nil {
			err = fmt.Errorf("--pick %s: %w", expr, err)
			out.OK = false
			if out.Error == "" {
				out.Error = err.Error()
			}
			return out, err
		}
		picked[expr] = value
	}
	out.Picked = picked
	out.Body = nil
	out.ResponseHeaders = nil
	return out, nil
}

// print writes the picked values of resp, one per line in the order given;
// strings without quotes, anything else as compact JSON.
func (p picks) print(w io.Writer, resp client.Response) error {
	for _, expr := range p {
		value, err := extract.Pick(resp.Body, resp.Headers, expr)
		if err != nil {
			return fmt.Errorf("--pick %s: %w", expr, err)
		}
		if _, err := fmt.Fprintln(w, extract.PickText(value)); err != nil {
			return err
		}
	}
	return nil
}
