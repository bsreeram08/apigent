package commands

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
)

const flowToken = "tok-test-flow-4821"

const checkoutFlow = `
name: checkout
steps:
  - id: login
    request: login
  - id: order
    request: create-order
    vars:
      bearer: "{{login.body.access_token}}"
    assert: ["status=201"]
  - id: fetch
    request: get-order
    vars:
      orderId: "{{order.body.data.id}}"
      from: "{{order.header.Location}}"
`

// flowFixture serves a login that returns flowToken, an order endpoint
// that wants it in the body, and an order lookup; seen records each request
// as "METHOD PATH?QUERY BODY".
type flowFixture struct {
	db    storage.DB
	store env.Store
	mu    sync.Mutex
	seen  []string
}

func newFlowFixture(t *testing.T) *flowFixture {
	t.Helper()
	fx := &flowFixture{db: memstore.New(), store: env.NewMemoryStore()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fx.mu.Lock()
		body, _ := io.ReadAll(r.Body)
		fx.seen = append(fx.seen, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		fx.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/login":
			_, _ = w.Write([]byte(`{"access_token":"` + flowToken + `","user":"u-5"}`))
		case r.URL.Path == "/orders" && strings.Contains(string(body), flowToken):
			w.Header().Set("Location", "/orders/o-77")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"data":{"id":"o-77"}}`))
		case r.URL.Path == "/echo":
			_, _ = w.Write(body)
		case r.URL.Path == "/rotate": // a new session, and the old one echoed back
			var in struct{ S string }
			_ = json.Unmarshal(body, &in)
			_, _ = w.Write([]byte(`{"s":"tok-test-rotated-0001","old":"` + in.S + `"}`))
		case strings.HasPrefix(r.URL.Path, "/orders/"):
			_, _ = w.Write([]byte(`{"id":"` + strings.TrimPrefix(r.URL.Path, "/orders/") + `","state":"paid"}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(server.Close)
	beta := env.NewEnvironment("beta", "")
	beta.SetVariable("BASE", server.URL)
	if err := fx.store.SaveEnv(beta); err != nil {
		t.Fatal(err)
	}
	saveTestRequest(t, fx.db, &types.SavedRequest{Name: "login", Method: "POST", URL: "{{BASE}}/login",
		Extracts: []types.Extract{{Name: "user", Source: "jsonpath:$.user"}}, RedactResponse: []string{"jsonpath:$.access_token"}})
	saveTestRequest(t, fx.db, &types.SavedRequest{Name: "create-order", Method: "POST", URL: "{{BASE}}/orders",
		Body: `{"ref":"{{bearer}}"}`})
	saveTestRequest(t, fx.db, &types.SavedRequest{Name: "get-order", Method: "GET", URL: "{{BASE}}/orders/{{orderId}}?user={{user}}&from={{from}}"})
	return fx
}

func (fx *flowFixture) requests() []string {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return append([]string(nil), fx.seen...)
}

func writeFlow(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "flow.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (fx *flowFixture) run(t *testing.T, args ...string) (map[string]any, string, error) {
	t.Helper()
	stdout, stderr, err := runWithInput(t, FlowCommand(fx.db, fx.store), "", append([]string{"flow", "run"}, args...)...)
	// Outside agent mode the body is printed as received, as by run --json.
	if os.Getenv(AgentEnvVar) != "" && (strings.Contains(stdout, flowToken) || strings.Contains(stderr, flowToken)) {
		t.Fatalf("agent mode: the redacted token is in the output:\n%s\n%s", stdout, stderr)
	}
	if !strings.Contains(strings.Join(args, " "), "--json") && os.Getenv(AgentEnvVar) == "" {
		return nil, stdout, err
	}
	return decodeOne(t, stdout), stdout, err
}

func flowSteps(got map[string]any) []map[string]any {
	var steps []map[string]any
	for _, s := range got["steps"].([]any) {
		steps = append(steps, s.(map[string]any))
	}
	return steps
}

func TestFlowPassesValuesBetweenSteps(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv(AgentEnvVar, "1")
	fx := newFlowFixture(t)
	got, stdout, err := fx.run(t, writeFlow(t, checkoutFlow), "--env", "beta")
	if err != nil {
		t.Fatalf("flow run: %v\n%s", err, stdout)
	}
	steps := flowSteps(got)
	if got["ok"] != true || len(steps) != 3 || got["not_run"] != nil {
		t.Fatalf("flow output: %s", stdout)
	}
	if steps[1]["step"] != "order" || steps[1]["status"] != 201.0 || steps[2]["body"].(map[string]any)["state"] != "paid" {
		t.Fatalf("steps: %s", stdout)
	}
	seen := fx.requests()
	want := []string{
		"POST /login ",
		"POST /orders {\"ref\":\"" + flowToken + "\"}", // the token reached the server
		"GET /orders/o-77?user=u-5&from=/orders/o-77 ",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Fatalf("server saw:\n%s\nwant:\n%s", strings.Join(seen, "\n"), strings.Join(want, "\n"))
	}
	// The token came from a redacted field, so it stays masked in records.
	records := 0
	for _, name := range []string{"login", "create-order", "get-order"} {
		req, err := fx.db.GetRequestByName(name)
		if err != nil {
			t.Fatal(err)
		}
		history, err := fx.db.GetHistory(req.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		records += len(history)
		raw, _ := json.Marshal(history)
		if strings.Contains(string(raw), flowToken) {
			t.Fatalf("token in the execution record of %s: %s", name, raw)
		}
	}
	if records != 3 {
		t.Fatalf("want one execution record per step, got %d", records)
	}
}

func TestFlowStopsAtFailedStep(t *testing.T) {
	clearAgentEnv(t)
	fx := newFlowFixture(t)
	failing := strings.Replace(checkoutFlow, `["status=201"]`, `["status=200"]`, 1)
	got, stdout, err := fx.run(t, writeFlow(t, failing), "--env", "beta", "--json")
	steps := flowSteps(got)
	if exitCode(err) != 1 || got["ok"] != false || len(steps) != 2 || steps[1]["ok"] != false || steps[1]["failure_phase"] != "assertion" {
		t.Fatalf("want exit 1 at step order: %v\n%s", err, stdout)
	}
	if notRun := got["not_run"].([]any); len(notRun) != 1 || notRun[0] != "fetch" || len(fx.requests()) != 2 {
		t.Fatalf("fetch must not run: %s (%d sent)", stdout, len(fx.requests()))
	}
}

func TestFlowMissingReferenceStopsBeforeSending(t *testing.T) {
	clearAgentEnv(t)
	fx := newFlowFixture(t)
	bad := strings.Replace(checkoutFlow, "order.body.data.id", "order.body.data.nope", 1)
	got, stdout, err := fx.run(t, writeFlow(t, bad), "--env", "beta", "--json")
	steps := flowSteps(got)
	if exitCode(err) != 1 || len(steps) != 3 || !strings.Contains(steps[2]["error"].(string), "$.data.nope is missing") || len(fx.requests()) != 2 {
		t.Fatalf("want the reason and nothing sent for fetch: %v\n%s", err, stdout)
	}
}

func TestFlowUntilAndText(t *testing.T) {
	clearAgentEnv(t)
	fx := newFlowFixture(t)
	_, stdout, err := fx.run(t, writeFlow(t, checkoutFlow), "--env", "beta", "--until", "order")
	if err != nil || len(fx.requests()) != 2 || !strings.Contains(stdout, "✓ order") || !strings.Contains(stdout, "checkout: 2 of 2 steps ok") {
		t.Fatalf("--until order: %v\n%s", err, stdout)
	}
}

func TestFlowDryRunSendsNothing(t *testing.T) {
	clearAgentEnv(t)
	fx := newFlowFixture(t)
	got, stdout, err := fx.run(t, writeFlow(t, checkoutFlow), "--env", "beta", "--dry-run", "--json")
	steps := flowSteps(got)
	if err != nil || got["dry_run"] != true || len(fx.requests()) != 0 || len(steps) != 3 {
		t.Fatalf("dry run: %v\n%s", err, stdout)
	}
	if refs := steps[2]["refs"].([]any); len(refs) != 2 || refs[0] != "order.body.data.id" {
		t.Fatalf("refs: %s", stdout)
	}
}

func TestFlowUsageErrors(t *testing.T) {
	clearAgentEnv(t)
	fx := newFlowFixture(t)
	path := writeFlow(t, checkoutFlow)
	for _, args := range [][]string{
		{writeFlow(t, "name: x\nsteps: []")},
		{filepath.Join(t.TempDir(), "missing.yaml")},
		{path, "--until", "nope"},
		{path, "--timeout", "soon"},
		{},
	} {
		if _, _, err := runWithInput(t, FlowCommand(fx.db, fx.store), "", append([]string{"flow", "run"}, args...)...); exitCode(err) != 2 {
			t.Errorf("%v: want exit 2, got %v", args, err)
		}
	}
	if _, _, err := fx.run(t, writeFlow(t, strings.Replace(checkoutFlow, "request: get-order", "request: no-such", 1)), "--env", "beta"); err == nil || len(fx.requests()) != 0 {
		t.Fatalf("an unknown request must stop the flow before anything is sent: %v", err)
	}
}

func TestFlowProtectedEnvironmentRefusesAgentWrites(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv(AgentEnvVar, "1")
	fx := newFlowFixture(t)
	beta, _ := fx.store.GetEnvByName("beta")
	beta.Protected = true
	if err := fx.store.SaveEnv(beta); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.run(t, writeFlow(t, checkoutFlow), "--env", "beta"); exitCode(err) != 2 || len(fx.requests()) != 0 {
		t.Fatalf("agent writes to a protected environment: want exit 2 and nothing sent, got %v (%d sent)", err, len(fx.requests()))
	}
}

func TestFlowAgentCannotSetAskVariable(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv(AgentEnvVar, "1")
	fx := newFlowFixture(t)
	saveTestRequest(t, fx.db, &types.SavedRequest{Name: "confirm", Method: "POST", URL: "{{BASE}}/confirm?otp={{otp:ask}}"})
	f := "name: x\nsteps:\n  - id: c\n    request: confirm\n    vars: {otp: '123456'}\n"
	if _, _, err := fx.run(t, writeFlow(t, f), "--env", "beta"); exitCode(err) != 2 || len(fx.requests()) != 0 {
		t.Fatalf("want exit 2, got %v", err)
	}
}

// recordsOf returns the execution records of the saved request name, as
// JSON.
func (fx *flowFixture) recordsOf(t *testing.T, name string) string {
	t.Helper()
	req, err := fx.db.GetRequestByName(name)
	if err != nil {
		t.Fatal(err)
	}
	history, err := fx.db.GetHistory(req.ID, 0)
	if err != nil || len(history) == 0 {
		t.Fatalf("no records of %s: %v", name, err)
	}
	raw, _ := json.Marshal(history)
	return string(raw)
}

func TestFlowKeepsSecretsSecretAcrossSteps(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv(AgentEnvVar, "1")
	fx := newFlowFixture(t)
	login, _ := fx.db.GetRequestByName("login")
	login.Extracts = append(login.Extracts, types.Extract{Name: "session", Source: "jsonpath:$.access_token"})
	if err := fx.db.SaveRequest(login); err != nil {
		t.Fatal(err)
	}
	beta, _ := fx.store.GetEnvByName("beta")
	beta.SetVariable("API_TOKEN", "sk-test-flow-env-55") // sensitive by name, not marked secret
	if err := fx.store.SaveEnv(beta); err != nil {
		t.Fatal(err)
	}
	saveTestRequest(t, fx.db, &types.SavedRequest{Name: "use-session", Method: "POST", URL: "{{BASE}}/orders", Body: `{"ref":"{{session}}"}`})
	saveTestRequest(t, fx.db, &types.SavedRequest{Name: "echo-key", Method: "POST", URL: "{{BASE}}/echo", Body: `{"k":"{{carry}}"}`})
	saveTestRequest(t, fx.db, &types.SavedRequest{Name: "rotate", Method: "POST", URL: "{{BASE}}/rotate", Body: `{"s":"{{session}}"}`,
		Extracts: []types.Extract{{Name: "session", Source: "jsonpath:$.s"}, {Name: "old", Source: "jsonpath:$.old"}}})
	saveTestRequest(t, fx.db, &types.SavedRequest{Name: "echo-session", Method: "POST", URL: "{{BASE}}/echo", Body: `{"s":"{{session}}"}`,
		Extracts: []types.Extract{{Name: "session", Source: "jsonpath:$.s"}}}) // the echo overwrites session
	f := `
name: secrets
steps:
  - id: login
    request: login
    assert: ["body.access_token contains tok-"]
  - id: order
    request: use-session
  - id: echo
    request: echo-key
    vars: {carry: "{{API_TOKEN}}"}
  - id: echo2
    request: echo-session
  - id: echo3
    request: echo-session
  - id: rotate
    request: rotate
`
	got, stdout, err := fx.run(t, writeFlow(t, f), "--env", "beta")
	if err != nil || got["ok"] != true {
		t.Fatalf("flow: %v\n%s", err, stdout)
	}
	if seen := fx.requests(); !strings.Contains(seen[1], flowToken) || !strings.Contains(seen[2], "sk-test-flow-env-55") {
		t.Fatalf("the values must reach the server: %v", seen)
	}
	// echo-session's response echoes the extracted token back.
	for name, secret := range map[string]string{"login": flowToken, "use-session": flowToken, "echo-key": "sk-test-flow-env-55", "echo-session": flowToken, "rotate": flowToken} {
		if records := fx.recordsOf(t, name); strings.Contains(records, secret) {
			t.Errorf("%s's record holds a secret: %s", name, records)
		}
	}
	if strings.Contains(stdout, "sk-test-flow-env-55") {
		t.Fatalf("agent output holds the env token: %s", stdout)
	}
}

func TestRunAssertionMessagesAreMasked(t *testing.T) {
	clearAgentEnv(t)
	fx := newFlowFixture(t)
	if _, stderr, err := runGurl(t, fx.db, fx.store, "login", "--env", "beta", "--assert", "body.access_token contains tok-"); err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	} else if strings.Contains(stderr, flowToken) {
		t.Fatalf("assertion message on stderr holds the redacted value: %s", stderr)
	}
	if records := fx.recordsOf(t, "login"); strings.Contains(records, flowToken) || !strings.Contains(records, "access_token") {
		t.Fatalf("login's record: %s", records)
	}
}
