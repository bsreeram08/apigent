package runner

import (
	"encoding/json"
	"io"

	"github.com/bsreeram08/apigent/internal/redact"

	"github.com/bsreeram08/apigent/pkg/types"
)

// collectionRunOutput is the JSON output of collection run: one object for
// the whole run, one entry per request per iteration. Errors and assertion
// messages come from the masked execution records.
type collectionRunOutput struct {
	OK          bool                 `json:"ok"`
	DryRun      bool                 `json:"dry_run,omitempty"`
	Collection  string               `json:"collection"`
	Environment string               `json:"environment,omitempty"`
	Total       int                  `json:"total"`
	Passed      int                  `json:"passed"`
	Failed      int                  `json:"failed"`
	Skipped     int                  `json:"skipped"`
	DurationMs  int64                `json:"duration_ms"`
	Requests    []collectionRunEntry `json:"requests"`
}

type collectionRunEntry struct {
	Iteration    int                     `json:"iteration"`
	Request      string                  `json:"request"`
	OK           bool                    `json:"ok"`
	ID           string                  `json:"id,omitempty"`
	ShortID      string                  `json:"short_id,omitempty"`
	Status       int                     `json:"status,omitempty"`
	DurationMs   int64                   `json:"duration_ms"`
	Skipped      bool                    `json:"skipped,omitempty"`
	SkipReason   string                  `json:"skip_reason,omitempty"`
	Error        string                  `json:"error,omitempty"`
	FailurePhase string                  `json:"failure_phase,omitempty"`
	Assertions   []types.AssertionRecord `json:"assertions,omitempty"`
	// Dry runs only: the planned method, where each missing variable will
	// come from, warnings and planned extractions. The URL is left out: a
	// preview may hold secret values.
	Method     string            `json:"method,omitempty"`
	VarSources map[string]string `json:"var_sources,omitempty"`
	Warnings   []string          `json:"warnings,omitempty"`
	Extracts   []types.Extract   `json:"extracts,omitempty"`
}

func collectionRunOutputOf(results []RunResult, collection, envName string, dryRun, ok bool) collectionRunOutput {
	out := collectionRunOutput{
		OK:          ok,
		DryRun:      dryRun,
		Collection:  collection,
		Environment: envName,
		Requests:    []collectionRunEntry{},
	}
	for _, result := range results {
		out.Total += result.Total
		out.Passed += result.Passed
		out.Failed += result.Failed
		out.Skipped += result.Skipped
		out.DurationMs += result.Duration.Milliseconds()
		for _, req := range result.RequestResults {
			out.Requests = append(out.Requests, collectionRunEntryOf(result.Iteration, req))
		}
	}
	return out
}

func collectionRunEntryOf(iteration int, req *RequestResult) collectionRunEntry {
	entry := collectionRunEntry{
		Iteration:    iteration,
		Request:      req.RequestName,
		OK:           req.Passed,
		Status:       req.StatusCode,
		DurationMs:   req.Duration.Milliseconds(),
		Skipped:      req.Skipped,
		SkipReason:   redact.Replace(req.SkipReason, req.secrets),
		Error:        redact.Replace(req.Error, req.secrets),
		FailurePhase: req.FailurePhase,
		Assertions:   AssertionRecords(req.AssertionResults),
	}
	if rec := req.Record; rec != nil {
		entry.OK = !rec.Failed()
		entry.ID = rec.ID
		entry.ShortID = rec.ShortID()
		entry.Status = rec.StatusCode
		entry.Error = rec.Error
		entry.FailurePhase = rec.FailurePhase
		entry.Assertions = rec.Assertions
	}
	if req.DryRun {
		entry.Method = req.PlannedMethod
		entry.VarSources = req.PlannedVarSources
		entry.Warnings = req.DryRunWarnings
		entry.Extracts = req.PlannedExtracts
	}
	return entry
}

func writeCollectionRunJSON(w io.Writer, out any) error {
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}
