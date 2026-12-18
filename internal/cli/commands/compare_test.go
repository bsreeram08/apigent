package commands

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
)

const (
	compareBetaToken = "sk-test-beta-111"
	compareProdToken = "sk-test-prod-222"
)

// compareFixture has environments "beta" and "prod" pointing at servers
// that answer a body (and status) of their own, with ECHO replaced by the
// bearer token the request sent: each environment's secret TOKEN.
func compareFixture(t *testing.T, beta, prod string, prodStatus int) (storage.DB, env.Store) {
	t.Helper()
	store := env.NewMemoryStore()
	for _, side := range []struct {
		name, body, token string
		status            int
	}{{"beta", beta, compareBetaToken, 200}, {"prod", prod, compareProdToken, prodStatus}} {
		body, status := side.body, side.status
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(strings.ReplaceAll(body, "ECHO", strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))))
		}))
		t.Cleanup(server.Close)
		e := env.NewEnvironment(side.name, "")
		e.SetVariable("BASE_URL", server.URL)
		e.SetSecretVariable("TOKEN", side.token)
		if err := store.SaveEnv(e); err != nil {
			t.Fatal(err)
		}
	}
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "info", Method: "GET", URL: "{{BASE_URL}}/info", Headers: []types.Header{{Key: "Authorization", Value: "Bearer {{TOKEN}}"}}})
	return db, store
}

func TestCompareJSONShowsOnlyDifferences(t *testing.T) {
	clearAgentEnv(t)
	db, store := compareFixture(t,
		`{"version":"1.4.2","features":["a"],"requestId":"r1","items":[{"id":1,"at":"t1"}],"echo":"ECHO"}`,
		`{"version":"1.4.1","features":["a","b"],"requestId":"r2","items":[{"id":1,"at":"t2"}],"echo":"ECHO"}`, 200)

	stdout, stderr, err := runWithInput(t, CompareCommand(db, store), "", "compare", "info", "--env", "beta", "--env", "prod", "--json", "--ignore", "$.requestId", "--ignore", "$.items[*].at")
	if err != nil {
		t.Fatalf("compare: %v\n%s", err, stderr)
	}
	if strings.Contains(stdout, compareBetaToken) || strings.Contains(stdout, compareProdToken) {
		t.Fatalf("secret in output:\n%s", stdout)
	}
	got := decodeOne(t, stdout)
	if got["ok"] != true || got["same"] != false || got["status_same"] != true {
		t.Fatalf("summary = %s", stdout)
	}
	body := got["body"].(map[string]any)
	changes, _ := body["changes"].([]any)
	paths := map[string]string{}
	for _, c := range changes {
		change := c.(map[string]any)
		paths[change["path"].(string)] = change["op"].(string)
	}
	want := map[string]string{"/version": "replace", "/features/-": "add"}
	if len(paths) != len(want) {
		t.Fatalf("changes = %v, want %v (requestId, items[*].at ignored; echoed secrets masked alike)", paths, want)
	}
	for path, op := range want {
		if paths[path] != op {
			t.Fatalf("changes = %v, want %v", paths, want)
		}
	}
	if a := got["a"].(map[string]any); a["environment"] != "beta" || a["short_id"] == "" {
		t.Fatalf("a = %v", a)
	}
	req, _ := db.GetRequestByName("info")
	if recs, _ := db.GetHistory(req.ID, 0); len(recs) != 2 {
		t.Fatalf("want both runs recorded, got %d", len(recs))
	}
}

func TestCompareTextAndFail(t *testing.T) {
	clearAgentEnv(t)
	db, store := compareFixture(t, `{"v":1}`, `{"v":2}`, 404)
	stdout, _, err := runWithInput(t, CompareCommand(db, store), "", "compare", "info", "--env", "beta", "--env", "prod")
	if err != nil {
		t.Fatalf("differences without --fail should exit 0: %v", err)
	}
	for _, want := range []string{"info: beta (a) vs prod (b)", "status: 200 → 404", "~ /v: 1 → 2"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("missing %q in:\n%s", want, stdout)
		}
	}
	if _, _, err := runWithInput(t, CompareCommand(db, store), "", "compare", "info", "--env", "beta", "--env", "prod", "--fail"); exitCode(err) != 1 {
		t.Fatalf("--fail with differences: want exit 1, got %v", err)
	}
}

func TestCompareSame(t *testing.T) {
	clearAgentEnv(t)
	db, store := compareFixture(t, `{"v":1,"echo":"ECHO"}`, `{"v":1,"echo":"ECHO"}`, 200)
	stdout, _, err := runWithInput(t, CompareCommand(db, store), "", "compare", "info", "--env", "beta", "--env", "prod", "--fail", "--json")
	if err != nil || decodeOne(t, stdout)["same"] != true {
		t.Fatalf("identical responses: %v\n%s", err, stdout)
	}
}

func TestCompareUsageAndProtection(t *testing.T) {
	clearAgentEnv(t)
	db, store := compareFixture(t, `{}`, `{}`, 200)
	for _, args := range [][]string{
		{"compare", "info", "--env", "beta"},
		{"compare", "--env", "beta", "--env", "prod"},
		{"compare", "info", "--env", "beta", "--env", "prod", "--ignore", "$"},
	} {
		if _, _, err := runWithInput(t, CompareCommand(db, store), "", args...); exitCode(err) != 2 {
			t.Errorf("%v: want exit 2, got %v", args, err)
		}
	}

	t.Setenv(AgentEnvVar, "1")
	pdb, pstore, hits := protectedFixture(t)
	if _, _, err := runWithInput(t, CompareCommand(pdb, pstore), "", "compare", "write", "--env", "dev", "--env", "prod"); exitCode(err) != 2 || hits.Load() != 0 {
		t.Fatalf("agent POST against protected prod: exit %d, %d sent", exitCode(err), hits.Load())
	}
	if _, _, err := runWithInput(t, CompareCommand(pdb, pstore), "", "compare", "read", "--env", "dev", "--env", "prod"); err != nil || hits.Load() != 2 {
		t.Fatalf("agent GET against prod should run: %v, %d sent", err, hits.Load())
	}
}

func TestIgnoredPath(t *testing.T) {
	ignore, err := ignorePathsOf([]string{"$.data.id", "items[*].at", "$.a~b"})
	if err != nil {
		t.Fatal(err)
	}
	for pointer, want := range map[string]bool{
		"/data/id":       true,
		"/data/id/x":     true,
		"/data/idx":      false,
		"/data":          false,
		"/items/3/at":    true,
		"/items/3/other": false,
		"/a~0b":          true,
	} {
		if got := ignoredPath(pointer, ignore); got != want {
			t.Errorf("ignoredPath(%q) = %v, want %v", pointer, got, want)
		}
	}
}

func TestCompareFailedRunSkipsBody(t *testing.T) {
	clearAgentEnv(t)
	db, store := compareFixture(t, `{"v":1}`, `{"v":1}`, 200)
	prod, _ := store.GetEnvByName("prod")
	prod.SetVariable("BASE_URL", "http://127.0.0.1:1")
	if err := store.SaveEnv(prod); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runWithInput(t, CompareCommand(db, store), "", "compare", "info", "--env", "beta", "--env", "prod", "--json")
	got := decodeOne(t, stdout)
	if exitCode(err) != 1 || got["ok"] != false || got["same"] != nil || got["body"] != nil {
		t.Fatalf("a failed run: want exit 1, ok false, same null and no body diff: %v\n%s", err, stdout)
	}
	if b := got["b"].(map[string]any); b["error"] == "" {
		t.Fatalf("b should carry the error: %v", b)
	}
}

// compareWithSaved runs compare on the fixture's "info" request after
// change has edited it.
func compareWithSaved(t *testing.T, change func(*types.SavedRequest), beta, prod string, args ...string) (map[string]any, error) {
	t.Helper()
	clearAgentEnv(t)
	db, store := compareFixture(t, beta, prod, 200)
	req, err := db.GetRequestByName("info")
	if err != nil {
		t.Fatal(err)
	}
	change(req)
	if err := db.SaveRequest(req); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runWithInput(t, CompareCommand(db, store), "", append([]string{"compare", "info", "--env", "beta", "--env", "prod", "--json"}, args...)...)
	return decodeOne(t, stdout), err
}

func TestCompareSkippedRunIsNotCompared(t *testing.T) {
	got, err := compareWithSaved(t, func(r *types.SavedRequest) { r.RunIf = "mode == 'live'" }, `{"v":1}`, `{"v":1}`, "--var", "mode=test")
	a := got["a"].(map[string]any)
	if exitCode(err) != 1 || got["ok"] != false || got["same"] != nil || a["skipped"] != true {
		t.Fatalf("skipped runs: want exit 1, ok false, same null, a.skipped: %v %v", err, got)
	}
}

func TestCompareAssertionFailureFailsTheRun(t *testing.T) {
	got, err := compareWithSaved(t, func(r *types.SavedRequest) {
		r.Assertions = []types.Assertion{{Field: "body.v", Op: "==", Value: "2"}}
	}, `{"v":1}`, `{"v":1}`)
	a := got["a"].(map[string]any)
	if exitCode(err) != 1 || got["ok"] != false || got["same"] != nil || a["failure_phase"] == nil || a["error"] == "" {
		t.Fatalf("failed assertions: want exit 1, ok false, same null and the reason: %v %v", err, got)
	}
}

func TestCompareUnrecordedBodiesAreNotSame(t *testing.T) {
	got, err := compareWithSaved(t, func(r *types.SavedRequest) { r.NoRecordBody = true }, `{"v":1}`, `{"v":2}`, "--fail")
	if exitCode(err) != 1 || got["ok"] != true || got["same"] != nil || got["body_not_recorded"] != true {
		t.Fatalf("unrecorded bodies: want same null and --fail exit 1: %v %v", err, got)
	}
}
