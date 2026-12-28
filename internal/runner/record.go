package runner

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bsreeram08/apigent/internal/assertions"
	"github.com/bsreeram08/apigent/internal/client"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/internal/resolve"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/pkg/types"
)

// Attempt is one attempt to run a saved request, as recorded in its
// execution record.
type Attempt struct {
	Saved   *types.SavedRequest
	EnvName string
	// Request is the request as sent, or as far as it was built when the
	// attempt failed earlier; nil means Saved as written.
	Request  *client.Request
	Response *client.Response
	// Vars is the variable view Request was resolved against; nil means
	// resolve.Vars(Scopes).
	Vars   map[string]resolve.Var
	Scopes resolve.Scopes
	// Updates are variables extracted or set by scripts during the attempt.
	Updates map[string]string
	// Conceal are more values to mask (see SingleRequestExecution.Conceal).
	Conceal      []string
	Error        string
	FailurePhase string
	Assertions   []assertions.Result
	Duration     time.Duration
}

// Record returns the execution record of a, with every secret masked (see
// redact.Execution). It is ready to store.
func (a Attempt) Record() *types.ExecutionHistory {
	rec := types.NewExecutionHistory(a.Saved.ID, "", 0, a.Duration.Milliseconds(), 0)
	rec.RequestName = a.Saved.Name
	rec.CollectionName = a.Saved.Collection
	rec.EnvName = a.EnvName

	req := a.Request
	if req == nil {
		req = &client.Request{Method: a.Saved.Method, URL: a.Saved.URL, Headers: convertHeaders(a.Saved.Headers), Body: a.Saved.Body}
	}
	rec.Method = req.Method
	if rec.Method == "" {
		rec.Method = "GET"
	}
	rec.URL = req.URL
	rec.RequestHeaders = convertClientHeadersToTypes(req.Headers)
	rec.RequestBody = req.Body

	if resp := a.Response; resp != nil {
		rec.Response = string(resp.Body)
		rec.StatusCode = resp.StatusCode
		rec.SizeBytes = resp.Size
		rec.DurationMs = resp.Duration.Milliseconds()
		rec.ResponseHeaders = resp.Headers
	}

	if a.Saved.NoRecordBody {
		rec.Response = ""
		rec.BodyNotRecorded = true
	}
	redacted := a.responseValues()
	if len(a.Saved.RedactResponse) > 0 && a.Response != nil {
		var body string
		body, rec.ResponseHeaders, _ = redact.Response(rec.Response, rec.ResponseHeaders, a.Saved.RedactResponse)
		if !rec.BodyNotRecorded {
			rec.Response = body
		}
	}
	// Every other copy of a redacted value, or of a per-run value (an ask
	// variable, a value typed at a hidden prompt) the server echoes, is
	// masked too: redact.Execution leaves response bodies as received.
	if mask := append(a.perRunValues(), redacted...); len(mask) > 0 {
		rec.Response = redact.Replace(rec.Response, mask)
		if rec.ResponseHeaders != nil {
			headers := make(map[string][]string, len(rec.ResponseHeaders))
			for key, values := range rec.ResponseHeaders {
				masked := make([]string, len(values))
				for i, v := range values {
					masked[i] = redact.Replace(v, mask)
				}
				headers[key] = masked
			}
			rec.ResponseHeaders = headers
		}
	}

	rec.Error = a.Error
	rec.FailurePhase = a.FailurePhase
	// A non-2xx status is a failure unless an assertion expected it.
	rec.StatusAsserted = StatusAsserted(a.Assertions)
	if rec.FailurePhase == "" && rec.Error == "" && a.Response != nil && (rec.StatusCode < 200 || rec.StatusCode >= 300) && !rec.StatusAsserted {
		rec.FailurePhase = FailurePhaseStatus
	}
	rec.Assertions = AssertionRecords(a.Assertions)

	vars := a.Vars
	if vars == nil {
		vars = resolve.Vars(a.Scopes)
	}
	for name, v := range vars {
		rec.Vars = append(rec.Vars, types.VarRecord{Name: name, Origin: string(v.Origin), Value: v.Value, Secret: v.Secret})
	}
	sort.Slice(rec.Vars, func(i, j int) bool { return rec.Vars[i].Name < rec.Vars[j].Name })

	redact.Execution(rec, append(a.secrets(), redacted...))
	return rec
}

// secrets are the values masked in a's record.
func (a Attempt) secrets() []string {
	return append(append(redact.ScopeSecrets(a.Scopes, a.Updates), redact.SavedRequestSecrets(a.Saved)...), a.Conceal...)
}

// perRunValues are the values of a's ask variables, of the CLI values
// marked secret (typed at a hidden prompt or passed on stdin), and of the
// runtime values marked secret (taken from a redacted field by an earlier
// flow step), both as the request was resolved and as they stand after the
// attempt: an extraction or script may have overwritten one after the
// original was sent. Concealed values are treated the same.
func (a Attempt) perRunValues() []string {
	values := append([]string(nil), a.Conceal...)
	for _, vars := range []map[string]resolve.Var{a.Vars, resolve.Vars(a.Scopes)} {
		for key, v := range vars {
			if (a.Scopes.Ask[key] || (v.Origin == resolve.OriginCLI && a.Scopes.CLISecrets[key]) || a.Scopes.Runtime[key].Secret) && v.Value != "" {
				values = append(values, v.Value)
			}
		}
	}
	return values
}

// responseValues are the response values the saved request's redact rules
// select (see redact.Response).
func (a Attempt) responseValues() []string {
	if len(a.Saved.RedactResponse) == 0 || a.Response == nil {
		return nil
	}
	_, _, values := redact.Response(string(a.Response.Body), a.Response.Headers, a.Saved.RedactResponse)
	return values
}

// Secrets returns the secret values of e: the values its execution record
// masks (see Attempt.Record), including the response values its redact
// rules select and its per-run values before and after the attempt, for
// masking other output of the same execution, such as the response body in
// agent mode.
func (e *SingleRequestExecution) Secrets() []string {
	if e == nil || e.saved == nil {
		return nil
	}
	var updates map[string]string
	if e.Result != nil {
		updates = e.Result.DirtyVars
	}
	// Vars: the per-run values as sent, too, not only as they stand after
	// an extraction replaced one.
	a := Attempt{Saved: e.saved, Scopes: e.scopes, Updates: updates, Response: e.Response, Vars: e.vars, Conceal: e.conceal}
	return append(append(a.secrets(), a.responseValues()...), a.perRunValues()...)
}

// AssertionRecords converts assertion results for an execution record.
func AssertionRecords(results []assertions.Result) []types.AssertionRecord {
	var records []types.AssertionRecord
	for _, r := range results {
		records = append(records, types.AssertionRecord{
			Name:    strings.TrimSpace(fmt.Sprintf("%s %s %s", r.Assertion.Field, r.Assertion.Op, r.Assertion.Value)),
			Passed:  r.Passed,
			Message: r.Message,
		})
	}
	return records
}

// Conceal makes the execution record and Secrets of e also mask values and
// the response values that rules (see redact.Response) select. With dropBody
// the record leaves the response body out.
func (e *SingleRequestExecution) Conceal(rules, values []string, dropBody bool) {
	saved := *e.saved
	saved.RedactResponse = append(slices.Clone(saved.RedactResponse), rules...)
	saved.NoRecordBody = saved.NoRecordBody || dropBody
	e.saved = &saved
	e.conceal = append(e.conceal, values...)
}

// Record returns the execution record of e, or nil when nothing was
// attempted: dry runs and skipped requests.
func (e *SingleRequestExecution) Record(envName string) *types.ExecutionHistory {
	if e == nil || e.saved == nil || e.Result == nil || e.Result.DryRun || e.Result.Skipped {
		return nil
	}
	return Attempt{
		Saved:        e.saved,
		EnvName:      envName,
		Request:      e.attempted,
		Response:     e.Response,
		Vars:         e.vars,
		Scopes:       e.scopes,
		Updates:      e.Result.DirtyVars,
		Conceal:      e.conceal,
		Error:        e.Result.Error,
		FailurePhase: e.Result.FailurePhase,
		Assertions:   e.Result.AssertionResults,
		Duration:     e.Result.Duration,
	}.Record()
}

// FailureReason is a short reason why rec failed, or "" when it did not.
func FailureReason(rec *types.ExecutionHistory) string {
	if !rec.Failed() {
		return ""
	}
	if rec.Error != "" {
		reason := strings.TrimPrefix(rec.Error, "request failed: ")
		reason = strings.TrimPrefix(reason, "variable substitution failed: ")
		if rec.FailurePhase == FailurePhaseHTTP {
			// Transport errors end with the cause: "...: connection refused".
			if i := strings.LastIndex(reason, ": "); i >= 0 {
				reason = reason[i+2:]
			}
		}
		return reason
	}
	if rec.FailurePhase == FailurePhaseAssertion {
		var failed []string
		for _, a := range rec.Assertions {
			if !a.Passed {
				failed = append(failed, a.Message)
			}
		}
		switch len(failed) {
		case 0:
			return "assertion failed"
		case 1:
			return "assertion failed: " + failed[0]
		}
		return fmt.Sprintf("assertion failed: %s (+%d more)", failed[0], len(failed)-1)
	}
	return fmt.Sprintf("HTTP %d", rec.StatusCode)
}

// FailureNotice is the line printed when an execution fails, naming its
// record, or "" when rec did not fail.
func FailureNotice(rec *types.ExecutionHistory) string {
	reason := FailureReason(rec)
	if reason == "" {
		return ""
	}
	id := rec.ShortID()
	return fmt.Sprintf("request failed: %s (id: %s) — inspect with: apigent diag %s", reason, id, id)
}

// saveRecord stores the record of execution, if any, and returns it; nil
// when nothing was recorded or saving failed (reported to stderr).
func (r *Runner) saveRecord(execution *SingleRequestExecution, envName string) *types.ExecutionHistory {
	rec := execution.Record(envName)
	if rec == nil {
		return nil
	}
	if err := r.db.SaveHistory(rec); err != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to save execution record: %v\n", err)
		return nil
	}
	return rec
}

// StatusAsserted reports whether one of results checked the status, which
// makes a non-2xx status expected rather than a failure.
func StatusAsserted(results []assertions.Result) bool {
	for _, r := range results {
		if field := strings.TrimSpace(r.Assertion.Field); field == "status" || field == "status_code" {
			return true
		}
	}
	return false
}

// WithCollectionRules returns req with the response redact rules of its
// collection added to its own, so the execution record and agent-mode
// output mask them too; req itself when there are none. A collection with
// locked secrets is read as stored (its rules are not encrypted); when that
// fails too, the error says the request must not run.
func WithCollectionRules(db storage.DB, req *types.SavedRequest) (*types.SavedRequest, error) {
	if db == nil || req == nil || req.Collection == "" {
		return req, nil
	}
	collection, err := db.GetCollectionByName(req.Collection)
	if storage.IsCollectionLocked(err) {
		if collection, err = db.GetRawCollectionByName(req.Collection); err != nil {
			return req, fmt.Errorf("cannot read the redact rules of collection %q: %w", req.Collection, err)
		}
	}
	if err != nil || collection == nil || len(collection.RedactResponse) == 0 {
		return req, nil
	}
	merged := *req
	merged.RedactResponse = append([]string(nil), req.RedactResponse...)
	for _, rule := range collection.RedactResponse {
		if !slices.Contains(merged.RedactResponse, rule) {
			merged.RedactResponse = append(merged.RedactResponse, rule)
		}
	}
	return &merged, nil
}
