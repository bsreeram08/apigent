package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bsreeram08/apigent/internal/assertions"
	"github.com/bsreeram08/apigent/internal/brand"
	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/internal/runner"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

const (
	repeatFlag      = "repeat"
	concurrencyFlag = "concurrency"

	maxRepeat      = 10000
	maxConcurrency = 50
	// maxRepeatFailures is how many failed runs the summary lists.
	maxRepeatFailures = 10
)

func repeatFlagDefs() []cli.Flag {
	return []cli.Flag{
		&cli.IntFlag{
			Name:  repeatFlag,
			Usage: fmt.Sprintf("Send N times (max %d); print one summary, exit 1 if any run failed", maxRepeat),
		},
		&cli.IntFlag{
			Name:  concurrencyFlag,
			Usage: fmt.Sprintf("Requests in flight with --repeat (max %d)", maxConcurrency),
			Value: 1,
		},
	}
}

// repeatOptionsOf returns the --repeat count and concurrency of c; n is 0
// without --repeat. Flags that make no sense with a summary are usage
// errors.
func repeatOptionsOf(c *cli.Command) (n, concurrency int, err error) {
	if !c.IsSet(repeatFlag) {
		if c.IsSet(concurrencyFlag) {
			return 0, 0, cli.Exit("--concurrency needs --repeat N", 2)
		}
		return 0, 0, nil
	}
	n, concurrency = c.Int(repeatFlag), c.Int(concurrencyFlag)
	if n < 1 || n > maxRepeat {
		return 0, 0, cli.Exit(fmt.Sprintf("--repeat must be between 1 and %d", maxRepeat), 2)
	}
	if concurrency < 1 || concurrency > maxConcurrency {
		return 0, 0, cli.Exit(fmt.Sprintf("--concurrency must be between 1 and %d", maxConcurrency), 2)
	}
	for _, flag := range []string{"chain", "data", "dry-run", "persist", "output", pickFlag} {
		if c.IsSet(flag) {
			return 0, 0, cli.Exit(fmt.Sprintf("--repeat cannot be combined with --%s", flag), 2)
		}
	}
	return n, min(concurrency, n), nil
}

// repeatOutput is the summary of a --repeat run.
type repeatOutput struct {
	Request     string `json:"request"`
	Collection  string `json:"collection,omitempty"`
	Environment string `json:"environment,omitempty"`
	OK          bool   `json:"ok"`
	Repeat      int    `json:"repeat"`
	Concurrency int    `json:"concurrency"`
	Succeeded   int    `json:"succeeded"`
	Failed      int    `json:"failed"`
	// Skipped counts runs run_if or a script skipped; they are not failures.
	Skipped int `json:"skipped,omitempty"`
	// Statuses counts runs by HTTP status; "error" counts runs without a
	// response.
	Statuses   map[string]int  `json:"statuses"`
	TotalMs    int64           `json:"total_ms"`
	DurationMs *latencySummary `json:"duration_ms,omitempty"`
	// Failures are the first failed runs, in the order they finished.
	Failures []repeatFailure `json:"failures,omitempty"`
}

type latencySummary struct {
	Min int64 `json:"min"`
	Avg int64 `json:"avg"`
	P50 int64 `json:"p50"`
	P95 int64 `json:"p95"`
	Max int64 `json:"max"`
}

type repeatFailure struct {
	Run          int    `json:"run"`
	ID           string `json:"id,omitempty"`
	ShortID      string `json:"short_id,omitempty"`
	Status       int    `json:"status,omitempty"`
	Error        string `json:"error,omitempty"`
	FailurePhase string `json:"failure_phase,omitempty"`
}

// executeRepeat sends the request n times, concurrency at a time, saves
// every execution record and prints one summary. Records are built and
// saved on this goroutine; only sending runs in parallel.
func executeRepeat(ctx context.Context, db storage.DB, envStorage env.Store, name string, runEnv *env.Environment, in *runInput, c *cli.Command, n, concurrency int, runnerOpts []runner.Option) error {
	req, err := db.GetRequestByName(name)
	if err != nil {
		return fmt.Errorf("request not found: %s", name)
	}
	if err := newProtectGuard(c, runEnv).check(req); err != nil {
		return err
	}
	if timeoutStr := c.String("timeout"); timeoutStr != "" {
		if _, err := time.ParseDuration(timeoutStr); err != nil {
			return cli.Exit(fmt.Sprintf("invalid timeout format '%s': %v", timeoutStr, err), 2)
		}
		copy := *req
		copy.Timeout = timeoutStr
		req = &copy
	}
	var asserts []assertions.Assertion
	if flags := c.StringSlice("assert"); len(flags) > 0 {
		if asserts, err = assertions.NewCLIParser().ParseSlice(flags); err != nil {
			return cli.Exit(fmt.Sprintf("failed to parse assertions: %v", err), 2)
		}
	}
	if err := in.check(c, req); err != nil {
		return err
	}
	scopes := in.scopes(db, runEnv, req.Collection)
	if err := in.fill(ctx, runner.NewRunner(db, envStorage), req, scopes); err != nil {
		return err
	}

	type finished struct {
		run       int
		execution *runner.SingleRequestExecution
	}
	jobs := make(chan int)
	// Saving records is serial and can be slower than sending; the buffer
	// keeps the workers sending at full concurrency meanwhile.
	results := make(chan finished, n)
	var workers sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		r := runner.NewRunner(db, envStorage, runnerOpts...)
		workers.Add(1)
		go func() {
			defer workers.Done()
			for run := range jobs {
				results <- finished{run, r.RunSavedRequestInScopes(ctx, req, scopes)}
			}
		}()
	}
	go func() {
		defer close(results)
		defer workers.Wait()
		defer close(jobs)
		for run := 1; run <= n; run++ {
			select {
			case jobs <- run:
			case <-ctx.Done():
				return
			}
		}
	}()

	start := time.Now()
	out := repeatOutput{Request: req.Name, Collection: req.Collection, Environment: envName(runEnv), Repeat: n, Concurrency: concurrency, Statuses: map[string]int{}}
	var durations []int64
	for f := range results {
		rec := f.execution.Record(envName(runEnv))
		if rec == nil {
			// Skipped by run_if or a script: nothing was sent or recorded.
			out.Skipped++
			continue
		}
		if f.execution.Response != nil && len(asserts) > 0 {
			applyCLIAssertions(rec, f.execution, asserts)
		}
		if err := db.SaveHistory(rec); err != nil {
			fmt.Fprintf(os.Stderr, "warning: run %d: failed to save execution record: %v\n", f.run, err)
		}
		if f.execution.Response != nil {
			out.Statuses[strconv.Itoa(rec.StatusCode)]++
			durations = append(durations, rec.DurationMs)
		} else {
			out.Statuses["error"]++
		}
		if !rec.Failed() {
			out.Succeeded++
			continue
		}
		out.Failed++
		if len(out.Failures) < maxRepeatFailures {
			out.Failures = append(out.Failures, repeatFailure{Run: f.run, ID: rec.ID, ShortID: rec.ShortID(), Status: rec.StatusCode, Error: rec.Error, FailurePhase: rec.FailurePhase})
		}
	}
	out.TotalMs = time.Since(start).Milliseconds()
	out.DurationMs = summarizeLatency(durations)
	if done := out.Succeeded + out.Failed + out.Skipped; done < n {
		out.Failed += n - done // not sent: interrupted
	}
	out.OK = out.Failed == 0

	var failure error
	if !out.OK {
		failure = fmt.Errorf("%d of %d runs failed", out.Failed, n)
	}
	if jsonOutput(c) {
		if err := writeJSONLine(os.Stdout, out); err != nil {
			return err
		}
		return markReported(failure)
	}
	printRepeatSummary(os.Stdout, out)
	return failure
}

// applyCLIAssertions evaluates --assert assertions against the response of
// execution and adds their results to rec, as for a single run. rec is
// already masked, so the messages added, which quote response values, are
// masked here with the secrets of execution; so are the results returned.
func applyCLIAssertions(rec *types.ExecutionHistory, execution *runner.SingleRequestExecution, asserts []assertions.Assertion) []assertions.Result {
	results := assertions.NewEvaluator().Evaluate(execution.Response, asserts, assertionVarsFromResult(execution.Result))
	secrets := execution.Secrets()
	for i := range results {
		results[i].Message = redact.Replace(results[i].Message, secrets)
	}
	rec.Assertions = append(rec.Assertions, runner.AssertionRecords(results)...)
	// A status asserted on the command line is expected, as when saved.
	if runner.StatusAsserted(results) {
		rec.StatusAsserted = true
		if rec.FailurePhase == runner.FailurePhaseStatus {
			rec.FailurePhase = ""
		}
	}
	if assertions.Summarize(results).Failed > 0 && rec.FailurePhase == "" {
		rec.FailurePhase = runner.FailurePhaseAssertion
	}
	return results
}

// summarizeLatency is nil without durations.
func summarizeLatency(durations []int64) *latencySummary {
	if len(durations) == 0 {
		return nil
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	var total int64
	for _, d := range durations {
		total += d
	}
	n := len(durations)
	p95 := (95*n + 99) / 100 // nearest rank
	return &latencySummary{
		Min: durations[0],
		Avg: total / int64(n),
		P50: durations[(n+1)/2-1],
		P95: durations[p95-1],
		Max: durations[n-1],
	}
}

func printRepeatSummary(w io.Writer, out repeatOutput) {
	skipped := ""
	if out.Skipped > 0 {
		skipped = fmt.Sprintf(", %d skipped", out.Skipped)
	}
	fmt.Fprintf(w, "%s: %d runs, %d at a time, %d ok, %d failed%s in %s\n", out.Request, out.Repeat, out.Concurrency, out.Succeeded, out.Failed, skipped, time.Duration(out.TotalMs)*time.Millisecond)
	statuses := make([]string, 0, len(out.Statuses))
	for status := range out.Statuses {
		statuses = append(statuses, status)
	}
	sort.Strings(statuses)
	parts := make([]string, len(statuses))
	for i, status := range statuses {
		parts[i] = fmt.Sprintf("%s ×%d", status, out.Statuses[status])
	}
	fmt.Fprintf(w, "  status:  %s\n", strings.Join(parts, ", "))
	if l := out.DurationMs; l != nil {
		fmt.Fprintf(w, "  latency: min %dms, avg %dms, p50 %dms, p95 %dms, max %dms\n", l.Min, l.Avg, l.P50, l.P95, l.Max)
	}
	for _, f := range out.Failures {
		reason := f.Error
		if reason == "" {
			reason = f.FailurePhase
			if f.Status != 0 {
				reason = fmt.Sprintf("HTTP %d (%s)", f.Status, f.FailurePhase)
			}
		}
		fmt.Fprintf(w, "  run %d failed: %s; %s diag %s\n", f.Run, reason, brand.Name, f.ShortID)
	}
	if out.Failed > len(out.Failures) {
		fmt.Fprintf(w, "  ... %d more failed\n", out.Failed-len(out.Failures))
	}
}
