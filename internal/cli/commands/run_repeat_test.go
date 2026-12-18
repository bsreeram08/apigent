package commands

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
)

// repeatServer answers 200, or 500 for every request whose number is a
// multiple of failEvery (0: never), after a short delay, and tracks the
// most requests it had in flight at once.
func repeatServer(t *testing.T, failEvery int32) (url string, hits, maxInFlight *atomic.Int32) {
	t.Helper()
	hits, maxInFlight = new(atomic.Int32), new(atomic.Int32)
	var inFlight atomic.Int32
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		now := inFlight.Add(1)
		defer inFlight.Add(-1)
		mu.Lock()
		if now > maxInFlight.Load() {
			maxInFlight.Store(now)
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		if failEvery > 0 && n%failEvery == 0 {
			w.WriteHeader(http.StatusInternalServerError)
		}
		_, _ = w.Write([]byte(`{"n":1}`))
	}))
	t.Cleanup(server.Close)
	return server.URL, hits, maxInFlight
}

func TestRunRepeatJSONSummary(t *testing.T) {
	clearAgentEnv(t)
	url, hits, maxInFlight := repeatServer(t, 0)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "ping", Method: "GET", URL: url})

	stdout, stderr, err := runGurl(t, db, env.NewMemoryStore(), "ping", "--repeat", "20", "--concurrency", "4", "--json")
	if err != nil {
		t.Fatalf("run --repeat: %v\n%s", err, stderr)
	}
	got := decodeOne(t, stdout)
	if got["ok"] != true || got["succeeded"] != 20.0 || got["failed"] != 0.0 || got["repeat"] != 20.0 || got["concurrency"] != 4.0 {
		t.Fatalf("summary = %s", stdout)
	}
	if statuses, _ := got["statuses"].(map[string]any); statuses["200"] != 20.0 {
		t.Fatalf("statuses = %v", got["statuses"])
	}
	latency, _ := got["duration_ms"].(map[string]any)
	for _, key := range []string{"min", "avg", "p50", "p95", "max"} {
		if _, ok := latency[key]; !ok {
			t.Fatalf("duration_ms.%s missing: %s", key, stdout)
		}
	}
	if hits.Load() != 20 {
		t.Fatalf("server got %d requests, want 20", hits.Load())
	}
	if m := maxInFlight.Load(); m < 2 || m > 4 {
		t.Fatalf("max in flight = %d, want 2..4", m)
	}
	req, _ := db.GetRequestByName("ping")
	if recs, _ := db.GetHistory(req.ID, 0); len(recs) != 20 {
		t.Fatalf("want 20 records, got %d", len(recs))
	}
}

func TestRunRepeatReportsFailures(t *testing.T) {
	clearAgentEnv(t)
	url, _, _ := repeatServer(t, 3)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "flaky", Method: "GET", URL: url})

	stdout, _, err := runGurl(t, db, env.NewMemoryStore(), "flaky", "--repeat", "9", "--json")
	if err == nil || !isReported(err) {
		t.Fatalf("want a reported failure, got %v", err)
	}
	got := decodeOne(t, stdout)
	failures, _ := got["failures"].([]any)
	if got["ok"] != false || got["failed"] != 3.0 || got["succeeded"] != 6.0 || len(failures) != 3 {
		t.Fatalf("summary = %s", stdout)
	}
	if f := failures[0].(map[string]any); f["status"] != 500.0 || f["short_id"] == "" || f["failure_phase"] != "status" {
		t.Fatalf("failure = %v", f)
	}

	stdout, _, err = runGurl(t, db, env.NewMemoryStore(), "flaky", "--repeat", "3")
	if err == nil || !strings.Contains(stdout, "flaky: 3 runs, 1 at a time, 2 ok, 1 failed") || !strings.Contains(stdout, "run 3 failed: HTTP 500") {
		t.Fatalf("text summary: %v\n%s", err, stdout)
	}
}

func TestRunRepeatAssertExpectsStatus(t *testing.T) {
	clearAgentEnv(t)
	url, _, _ := repeatServer(t, 1)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "down", Method: "GET", URL: url})
	stdout, stderr, err := runGurl(t, db, env.NewMemoryStore(), "down", "--repeat", "4", "--concurrency", "2", "--assert", "status=500", "--json")
	if err != nil || decodeOne(t, stdout)["succeeded"] != 4.0 {
		t.Fatalf("an asserted 500 should pass: %v\n%s%s", err, stdout, stderr)
	}
}

func TestRunRepeatUsageErrors(t *testing.T) {
	clearAgentEnv(t)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "ping", Method: "GET", URL: "http://127.0.0.1:1"})
	for _, args := range [][]string{
		{"ping", "--concurrency", "2"},
		{"ping", "--repeat", "0"},
		{"ping", "--repeat", "10001"},
		{"ping", "--repeat", "5", "--concurrency", "51"},
		{"ping", "--repeat", "5", "--chain"},
		{"ping", "--repeat", "5", "--dry-run"},
		{"ping", "--repeat", "5", "--persist"},
	} {
		if _, _, err := runWithInput(t, RunCommand(db, env.NewMemoryStore()), "", append([]string{"run"}, args...)...); exitCode(err) != 2 {
			t.Errorf("%v: want exit 2, got %v", args, err)
		}
	}
}

func TestRunRepeatRespectsProtectedEnv(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv(AgentEnvVar, "1")
	db, store, hits := protectedFixture(t)
	if _, _, err := runWithInput(t, RunCommand(db, store), "", "run", "write", "--env", "prod", "--repeat", "3"); exitCode(err) != 2 || hits.Load() != 0 {
		t.Fatalf("want refusal before sending, got %v with %d requests", err, hits.Load())
	}
}

func TestRunRepeatCountsSkippedRuns(t *testing.T) {
	clearAgentEnv(t)
	url, hits, _ := repeatServer(t, 0)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "never", Method: "GET", URL: url, RunIf: "mode == 'live'"})
	stdout, stderr, err := runGurl(t, db, env.NewMemoryStore(), "never", "--repeat", "3", "--json", "--var", "mode=test")
	if err != nil {
		t.Fatalf("skipped runs are not failures: %v\n%s", err, stderr)
	}
	got := decodeOne(t, stdout)
	if got["ok"] != true || got["skipped"] != 3.0 || got["failed"] != 0.0 || hits.Load() != 0 {
		t.Fatalf("summary = %s (%d sent)", stdout, hits.Load())
	}
}
