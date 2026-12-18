package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/formatter"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/internal/runner"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

// CompareCommand runs one saved request against two environments and
// prints only how the responses differ.
func CompareCommand(db storage.DB, envStorage env.Store, runnerOpts ...runner.Option) *cli.Command {
	return &cli.Command{
		Name:  "compare",
		Usage: "Run a request in two environments; print only the differences",
		UsageText: "apigent compare <name> --env beta --env prod [--ignore '$.id' ...]\n" +
			"   Changes say what b (the second --env) has instead of a.",
		Flags: []cli.Flag{
			&cli.StringSliceFlag{
				Name:    "env",
				Aliases: []string{"e"},
				Usage:   "Environment (exactly two: a, then b)",
			},
			&cli.StringSliceFlag{
				Name:    "var",
				Aliases: []string{"v"},
				Usage:   "Variable for both runs (key=value)",
			},
			&cli.StringSliceFlag{
				Name:  "ignore",
				Usage: "Body path to skip: $.data.id, $.items[*].at",
			},
			&cli.BoolFlag{
				Name:  "fail",
				Usage: "Exit 1 when they differ",
			},
			&cli.StringFlag{
				Name:  "timeout",
				Usage: "Request timeout (e.g. 5s)",
			},
			confirmEnvFlagDef(),
			&cli.BoolFlag{
				Name:    "json",
				Aliases: []string{"j"},
				Usage:   "JSON output",
			},
		},
		Action: jsonAction(func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() < 1 {
				return cli.Exit("request name is required: apigent compare <name> --env a --env b", 2)
			}
			name := c.Args().Get(0)
			envNames := c.StringSlice("env")
			if len(envNames) != 2 {
				return cli.Exit("pass exactly two environments: --env a --env b", 2)
			}
			ignore, err := ignorePathsOf(c.StringSlice("ignore"))
			if err != nil {
				return cli.Exit(err.Error(), 2)
			}
			req, err := db.GetRequestByName(name)
			if err != nil {
				return fmt.Errorf("request not found: %s", name)
			}
			if timeout := c.String("timeout"); timeout != "" {
				copy := *req
				copy.Timeout = timeout
				req = &copy
			}
			envs := make([]*env.Environment, 2)
			for i, envName := range envNames {
				e, err := envStorage.GetEnvByName(envName)
				if err != nil || e == nil {
					return fmt.Errorf("environment '%s' not found", envName)
				}
				if err := newProtectGuard(c, e).check(req); err != nil {
					return err
				}
				envs[i] = e
			}
			in, err := newRunInput(ctx, c)
			if err != nil {
				return err
			}
			if err := in.check(c, req); err != nil {
				return err
			}

			var sides [2]compareSide
			var secrets []string
			var bodies [2]string
			notRecorded := false
			for i, e := range envs {
				scopes := in.scopes(db, e, req.Collection)
				if err := in.fill(ctx, runner.NewRunner(db, envStorage), req, scopes); err != nil {
					return err
				}
				execution := runner.NewRunner(db, envStorage, runnerOpts...).RunSavedRequestInScopes(ctx, req, scopes)
				secrets = append(secrets, execution.Secrets()...)
				side := compareSide{Environment: e.Name}
				rec := execution.Record(e.Name)
				if rec == nil {
					// Skipped by run_if or a script: nothing sent or recorded.
					side.Skipped = true
					side.Error = "skipped: " + execution.Result.SkipReason
					sides[i] = side
					continue
				}
				if err := db.SaveHistory(rec); err != nil {
					fmt.Fprintf(os.Stderr, "warning: failed to save execution record: %v\n", err)
				}
				side.ID, side.ShortID, side.Status, side.OK = rec.ID, rec.ShortID(), rec.StatusCode, !rec.Failed()
				// A non-2xx status is a difference to report, not a failed
				// run; anything else that failed (transport, script,
				// assertion, extraction) is.
				if rec.Failed() && rec.FailurePhase != runner.FailurePhaseStatus {
					side.FailurePhase = rec.FailurePhase
					side.Error = rec.Error
					if side.Error == "" {
						side.Error = recordFailureReason(rec)
					}
				}
				bodies[i] = rec.Response
				notRecorded = notRecorded || rec.BodyNotRecorded
				sides[i] = side
			}
			// Each body is the recorded one (redact rules applied), with the
			// secrets of both runs masked: a value of one environment may
			// show up in the other's response.
			for i := range sides {
				sides[i].Error = redact.Replace(sides[i].Error, secrets)
			}

			out := compareOutput{Request: req.Name, A: sides[0], B: sides[1], StatusSame: sides[0].Status == sides[1].Status}
			out.OK = sides[0].Error == "" && sides[1].Error == ""
			switch {
			case !out.OK:
				// Without both responses there is nothing to compare.
			case notRecorded:
				out.BodyNotRecorded = true
			default:
				out.Body = compareBodies(redact.Replace(bodies[0], secrets), redact.Replace(bodies[1], secrets), ignore)
			}
			// Same is unknown (null) when a run failed, or when the bodies
			// were not recorded and the statuses match.
			switch {
			case !out.OK:
			case !out.StatusSame:
				out.Same = boolPtr(false)
			case out.Body != nil:
				out.Same = boolPtr(out.Body.Identical)
			}
			out.Ignored = c.StringSlice("ignore")

			var failure error
			switch {
			case !out.OK:
				failure = fmt.Errorf("a run failed: %s", strings.TrimSpace(sides[0].Error+" "+sides[1].Error))
			case c.Bool("fail") && out.Same == nil:
				failure = fmt.Errorf("cannot tell whether the responses differ: bodies not recorded")
			case c.Bool("fail") && !*out.Same:
				failure = fmt.Errorf("responses differ")
			}
			if jsonOutput(c) {
				if err := writeJSONLine(os.Stdout, out); err != nil {
					return err
				}
				return markReported(failure)
			}
			printCompare(os.Stdout, out)
			return failure
		}),
	}
}

type compareOutput struct {
	Request string `json:"request"`
	// OK is false when either run failed before a response (transport,
	// script, resolution); a non-2xx status is a difference, not a failure.
	OK bool `json:"ok"`
	// Same is null when it cannot be told: a run failed, or the bodies were
	// not recorded and the statuses match.
	Same       *bool       `json:"same"`
	A          compareSide `json:"a"`
	B          compareSide `json:"b"`
	StatusSame bool        `json:"status_same"`
	// Body compares b's body with a's; nil when a run failed or a body was
	// not recorded.
	Body            *formatter.DiffResult `json:"body,omitempty"`
	BodyNotRecorded bool                  `json:"body_not_recorded,omitempty"`
	Ignored         []string              `json:"ignored,omitempty"`
}

type compareSide struct {
	Environment string `json:"environment"`
	ID          string `json:"id,omitempty"`
	ShortID     string `json:"short_id,omitempty"`
	OK          bool   `json:"ok"`
	Skipped     bool   `json:"skipped,omitempty"`
	Status      int    `json:"status,omitempty"`
	// Error says why the run failed (a non-2xx status alone is not a
	// failure here); FailurePhase is its record's failure phase.
	Error        string `json:"error,omitempty"`
	FailurePhase string `json:"failure_phase,omitempty"`
}

func boolPtr(b bool) *bool { return &b }

// recordFailureReason describes a failed record without an error message:
// its failed assertions, else its failure phase.
func recordFailureReason(rec *types.ExecutionHistory) string {
	var failed []string
	for _, a := range rec.Assertions {
		if !a.Passed {
			failed = append(failed, a.Name)
		}
	}
	if len(failed) > 0 {
		return "assertion failed: " + strings.Join(failed, "; ")
	}
	return rec.FailurePhase + " failed"
}

// compareBodies diffs b against a, leaving out JSON changes under an ignored
// path. A text diff keeps only what changed.
func compareBodies(a, b string, ignore [][]string) *formatter.DiffResult {
	result := formatter.Diff([]byte(a), []byte(b))
	if result.Format == "json" {
		kept := result.Changes[:0]
		for _, change := range result.Changes {
			if !ignoredPath(change.Path, ignore) {
				kept = append(kept, change)
			}
		}
		result.Changes = kept
		result.Identical = len(kept) == 0
		return &result
	}
	var changed []formatter.TextChange
	for _, t := range result.Text {
		if t.Op != "equal" {
			changed = append(changed, t)
		}
	}
	result.Text = changed
	return &result
}

// ignorePathsOf turns --ignore paths ($.a.b[0], a.b, $.items[*].id) into
// JSON pointer segments, "*" matching any one segment.
func ignorePathsOf(paths []string) ([][]string, error) {
	var out [][]string
	for _, path := range paths {
		p := strings.TrimSpace(path)
		p = strings.TrimPrefix(strings.TrimPrefix(p, "$"), ".")
		p = strings.ReplaceAll(p, "[", ".")
		p = strings.ReplaceAll(p, "]", "")
		var segments []string
		for _, s := range strings.Split(p, ".") {
			if s != "" {
				segments = append(segments, s)
			}
		}
		if len(segments) == 0 {
			return nil, fmt.Errorf("--ignore %q names no path; use $.field or $.items[*].field", path)
		}
		out = append(out, segments)
	}
	return out, nil
}

// ignoredPath reports whether the JSON pointer path is at or under one of
// the ignored paths.
func ignoredPath(pointer string, ignore [][]string) bool {
	var segments []string
	for _, s := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		segments = append(segments, strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~"))
	}
	for _, rule := range ignore {
		if len(rule) > len(segments) {
			continue
		}
		match := true
		for i, s := range rule {
			if s != "*" && s != segments[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func printCompare(w io.Writer, out compareOutput) {
	a, b := out.A, out.B
	fmt.Fprintf(w, "%s: %s (a) vs %s (b)\n", out.Request, a.Environment, b.Environment)
	for _, side := range []compareSide{a, b} {
		if side.Error != "" {
			fmt.Fprintf(w, "  %s failed: %s\n", side.Environment, side.Error)
		}
	}
	if out.StatusSame {
		fmt.Fprintf(w, "  status: %d in both\n", a.Status)
	} else {
		fmt.Fprintf(w, "  status: %d → %d\n", a.Status, b.Status)
	}
	switch {
	case !out.OK:
		fmt.Fprintln(w, "  body:   not compared (a run failed)")
	case out.BodyNotRecorded:
		fmt.Fprintln(w, "  body:   not recorded (--no-record-body), not compared; same: unknown")
	case out.Body == nil || out.Body.Identical:
		fmt.Fprintln(w, "  body:   same")
	case out.Body.Format == "json":
		fmt.Fprintf(w, "  body:   %d %s\n", len(out.Body.Changes), pluralizeWord(len(out.Body.Changes), "difference", "differences"))
		for _, change := range out.Body.Changes {
			switch change.Op {
			case "add":
				fmt.Fprintf(w, "    + %s: %s (only in %s)\n", change.Path, compactJSON(change.Value), b.Environment)
			case "remove":
				fmt.Fprintf(w, "    - %s: %s (only in %s)\n", change.Path, compactJSON(change.OldValue), a.Environment)
			case "replace":
				fmt.Fprintf(w, "    ~ %s: %s → %s\n", change.Path, compactJSON(change.OldValue), compactJSON(change.Value))
			default:
				fmt.Fprintf(w, "    %s %s from %s\n", change.Op, change.Path, change.From)
			}
		}
	default:
		fmt.Fprintln(w, "  body:   differs (not JSON)")
		for _, t := range out.Body.Text {
			mark := "+"
			if t.Op == "delete" {
				mark = "-"
			}
			fmt.Fprintf(w, "    %s %q\n", mark, truncate(t.Text, 200))
		}
	}
	if len(out.Ignored) > 0 {
		fmt.Fprintf(w, "  ignored: %s\n", strings.Join(out.Ignored, ", "))
	}
}

func compactJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return truncate(string(b), 200)
}

func pluralizeWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
