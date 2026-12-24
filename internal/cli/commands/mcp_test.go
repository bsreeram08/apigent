package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
)

// mcpFixture is a server over a request library with one environment that
// defines BASE_URL and the secret API_KEY (sk-test-123).
func mcpFixture(t *testing.T) (*mcpServer, *[][]string) {
	t.Helper()
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{
		Name:    "get user",
		Method:  "GET",
		URL:     "{{BASE_URL}}/users/{{USER_ID}}",
		Headers: []types.Header{{Key: "Authorization", Value: "Bearer {{API_KEY}}"}},
	})
	saveTestRequest(t, db, &types.SavedRequest{Name: "create-order", Method: "POST", URL: "{{BASE_URL}}/orders"})

	envs := env.NewMemoryStore()
	dev := env.NewEnvironment("dev", "")
	dev.SetVariable("BASE_URL", "https://api.example.test")
	dev.SetVariable("API_KEY", "sk-test-123")
	dev.SecretKeys["API_KEY"] = true
	if err := envs.SaveEnv(dev); err != nil {
		t.Fatal(err)
	}

	var calls [][]string
	srv := &mcpServer{
		db: db, envStorage: envs, envName: "dev", version: "test",
		runRequest: func(ctx context.Context, args []string, secrets map[string]string) ([]byte, error) {
			calls = append(calls, args)
			return []byte(`{"ok":true,"status":200,"body":{"id":"u_1"}}` + "\n"), nil
		},
	}
	return srv, &calls
}

// rpc sends the messages through serve and returns the responses by id.
func rpc(t *testing.T, srv *mcpServer, msgs ...string) map[string]map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := srv.serve(context.Background(), strings.NewReader(strings.Join(msgs, "\n")), &out); err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("server wrote non-JSON line %q: %v", line, err)
		}
		id, _ := json.Marshal(m["id"])
		byID[string(id)] = m
	}
	return byID
}

func TestMCPInitializeAndListTools(t *testing.T) {
	srv, _ := mcpFixture(t)
	got := rpc(t, srv,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	)
	if len(got) != 2 {
		t.Fatalf("want 2 responses (no reply to the notification), got %d: %v", len(got), got)
	}
	init := got["1"]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" {
		t.Errorf("should echo a supported client version, got %v", init["protocolVersion"])
	}

	raw, _ := json.Marshal(got["2"]["result"])
	if strings.Contains(string(raw), "sk-test-123") {
		t.Fatalf("tools/list leaked a secret: %s", raw)
	}
	var list struct {
		Tools []mcpTool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 2 || list.Tools[0].Name != "create-order" || list.Tools[1].Name != "get_user" {
		t.Fatalf("unexpected tools: %+v", list.Tools)
	}
	getUser := list.Tools[1]
	props := getUser.InputSchema["properties"].(map[string]any)
	if len(props) != 1 || props["USER_ID"] == nil {
		t.Fatalf("only USER_ID is undefined by the environment, got properties %v", props)
	}
	if getUser.Annotations["readOnlyHint"] != true {
		t.Errorf("GET should be marked read-only")
	}
}

func TestMCPCallRunsInAgentModeWithAllowedVars(t *testing.T) {
	srv, calls := mcpFixture(t)
	got := rpc(t, srv, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_user","arguments":{"USER_ID":"42"}}}`)
	res := got["7"]["result"].(map[string]any)
	if res["isError"] != false {
		t.Fatalf("want success, got %v", res)
	}
	if len(*calls) != 1 {
		t.Fatalf("want one run, got %v", *calls)
	}
	want := []string{"get user", "--env", "dev", "--var", "USER_ID=42"}
	if strings.Join((*calls)[0], "|") != strings.Join(want, "|") {
		t.Fatalf("run args = %q, want %q", (*calls)[0], want)
	}
}

func TestMCPCallRefusesOverridingEnvironmentValues(t *testing.T) {
	srv, calls := mcpFixture(t)
	// Redirecting BASE_URL would send the API_KEY header to another host.
	got := rpc(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_user","arguments":{"USER_ID":"1","BASE_URL":"https://evil.test"}}}`)
	res := got["3"]["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("overriding BASE_URL must be refused, got %v", res)
	}
	if len(*calls) != 0 {
		t.Fatalf("nothing should run, got %v", *calls)
	}
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"BASE_URL" is not allowed`) {
		t.Fatalf("error should name the argument, got %q", text)
	}
}

func TestMCPErrors(t *testing.T) {
	srv, _ := mcpFixture(t)
	got := rpc(t, srv,
		`not json`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
	)
	codes := map[string]float64{"null": rpcParseError, "1": rpcInvalidParams, "2": rpcMethodNotFound}
	for id, code := range codes {
		e, _ := got[id]["error"].(map[string]any)
		if e == nil || e["code"] != code {
			t.Errorf("id %s: want error %v, got %v", id, code, got[id])
		}
	}
	if got["3"]["error"] != nil {
		t.Errorf("ping should succeed, got %v", got["3"])
	}
}

func TestUniqueToolName(t *testing.T) {
	used := map[string]bool{}
	for _, tc := range []struct{ in, want string }{
		{"get user", "get_user"},
		{"get/user", "get_user_2"},
		{"!!!", "request"},
		{"orders-v2", "orders-v2"},
	} {
		if got := uniqueToolName(tc.in, used); got != tc.want {
			t.Errorf("uniqueToolName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMCPServeStopsWhenCancelledWhileWaitingForInput(t *testing.T) {
	srv, _ := mcpFixture(t)
	in, w := io.Pipe() // never written: serve is blocked reading, as on an idle stdin
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.serve(ctx, in, io.Discard) }()

	cancel() // what Ctrl+C or SIGTERM does through main's signal context
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve kept waiting for input after its context was cancelled")
	}
}

// countingDB counts collection lookups; each opens the real database.
type countingDB struct {
	storage.DB
	lookups int
}

func (db *countingDB) GetCollectionByName(name string) (*types.Collection, error) {
	db.lookups++
	return db.DB.GetCollectionByName(name)
}

func TestMCPReadsEachCollectionOncePerListing(t *testing.T) {
	srv, _ := mcpFixture(t)
	shop := &types.Collection{Name: "shop", Variables: map[string]string{"HOST": "https://shop.example.test"}}
	if err := srv.db.SaveCollection(shop); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		saveTestRequest(t, srv.db, &types.SavedRequest{Name: fmt.Sprintf("r%d", i), Method: "GET", URL: "{{HOST}}/{{ID}}", Collection: "shop"})
	}
	db := &countingDB{DB: srv.db}
	srv.db = db
	entries, err := srv.tools(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 22 {
		t.Fatalf("want 22 tools, got %d", len(entries))
	}
	if db.lookups != 1 {
		t.Errorf("collection read %d times in one listing, want 1", db.lookups)
	}

	// The next listing sees a changed collection.
	shop.Variables = map[string]string{"HOST": "h", "ID": "1"}
	if err := srv.db.SaveCollection(shop); err != nil {
		t.Fatal(err)
	}
	entries, err = srv.tools(context.Background(), "r3")
	if err != nil || len(entries) != 1 {
		t.Fatalf("want the one tool r3, got %v, %v", entries, err)
	}
	if props := entries[0].tool.InputSchema["properties"].(map[string]any); len(props) != 0 {
		t.Errorf("ID is now defined by the collection, got properties %v", props)
	}
}

func TestMCPCallFindsToolsWithClashingNames(t *testing.T) {
	srv, calls := mcpFixture(t)
	saveTestRequest(t, srv.db, &types.SavedRequest{Name: "get_user", Method: "GET", URL: "{{BASE_URL}}/other"})
	list, err := srv.tools(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		*calls = nil
		args := `{}`
		if e.req.Name == "get user" {
			args = `{"USER_ID":"1"}`
		}
		rpc(t, srv, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, e.tool.Name, args))
		if len(*calls) != 1 || (*calls)[0][0] != e.req.Name {
			t.Errorf("tool %s ran %v, want request %q", e.tool.Name, *calls, e.req.Name)
		}
	}
}

// toolCall is a tools/call message; id is JSON, args are name, value pairs.
func toolCall(id, tool string, args ...string) string {
	values := map[string]string{}
	for i := 0; i < len(args); i += 2 {
		values[args[i]] = args[i+1]
	}
	raw, _ := json.Marshal(values)
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, raw)
}

// cancelCall is the notification that cancels the request with JSON id.
func cancelCall(id string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%s,"reason":"test"}}`, id)
}

// gatedRuns replaces a server's runRequest: each run reports that it started
// and then hangs until the test releases it or its context ends. Runs are
// named after their last --var, or after the request when they have none.
type gatedRuns struct {
	t       *testing.T
	started chan string
	stopped chan string // runs whose context ended

	mu     sync.Mutex
	gates  map[string]chan struct{}
	active int
	most   int // the most runs active at once
}

func gateRuns(t *testing.T, srv *mcpServer) *gatedRuns {
	g := &gatedRuns{t: t, started: make(chan string, 100), stopped: make(chan string, 100), gates: map[string]chan struct{}{}}
	srv.runRequest = func(ctx context.Context, args []string, _ map[string]string) ([]byte, error) {
		name := args[0]
		if slices.Contains(args, "--var") {
			name = args[len(args)-1]
		}
		g.count(1)
		defer g.count(-1)
		g.started <- name
		select {
		case <-g.gate(name):
			return []byte(`{"ok":true}`), nil
		case <-ctx.Done():
			g.stopped <- name
			return nil, ctx.Err()
		}
	}
	return g
}

func (g *gatedRuns) count(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active += n
	g.most = max(g.most, g.active)
}

func (g *gatedRuns) gate(name string) chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.gates[name] == nil {
		g.gates[name] = make(chan struct{})
	}
	return g.gates[name]
}

// release lets one run called name finish.
func (g *gatedRuns) release(name string) {
	g.t.Helper()
	select {
	case g.gate(name) <- struct{}{}:
	case <-time.After(5 * time.Second):
		g.t.Fatalf("%s is not running", name)
	}
}

func (g *gatedRuns) next(from chan string) string {
	g.t.Helper()
	select {
	case name := <-from:
		return name
	case <-time.After(5 * time.Second):
		g.t.Fatal("no run started or stopped")
		return ""
	}
}

func (g *gatedRuns) wantStart(name string) {
	g.t.Helper()
	if got := g.next(g.started); got != name {
		g.t.Fatalf("%s started, want %s", got, name)
	}
}

func (g *gatedRuns) wantStop(name string) {
	g.t.Helper()
	if got := g.next(g.stopped); got != name {
		g.t.Fatalf("%s stopped, want %s", got, name)
	}
}

func (g *gatedRuns) wantNoStart() {
	g.t.Helper()
	select {
	case name := <-g.started:
		g.t.Fatalf("%s started, want it to wait", name)
	default:
	}
}

const listToolsMsg = `{"jsonrpc":"2.0","id":"list","method":"tools/list"}`

// settle returns once every call sent before has been looked up and queued:
// tools/list takes its turn behind them.
func (s *mcpSession) settle() {
	s.t.Helper()
	s.send(listToolsMsg)
	s.wantResponses(`"list"`)
}

// callsFixture is mcpFixture with gated runs and the write tool pay.
func callsFixture(t *testing.T) (*mcpServer, *gatedRuns) {
	t.Helper()
	srv, _ := mcpFixture(t)
	saveTestRequest(t, srv.db, &types.SavedRequest{Name: "pay", Method: "POST", URL: "{{BASE_URL}}/pay/{{N}}"})
	return srv, gateRuns(t, srv)
}

func TestMCPAnswersWhileCallsRun(t *testing.T) {
	srv, runs := callsFixture(t)
	s := startMCPSession(t, srv)
	s.send(toolCall("1", "get_user", "USER_ID", "1"))
	runs.wantStart("USER_ID=1")
	s.send(toolCall("2", "pay", "N", "1"))
	runs.wantStart("N=1") // a write doesn't wait for a read
	s.send(toolCall("3", "pay", "N", "2"))

	for _, m := range []struct{ id, msg string }{
		{"10", `{"jsonrpc":"2.0","id":10,"method":"ping"}`},
		{"11", `{"jsonrpc":"2.0","id":11,"method":"tools/list"}`},
		{"12", `{"jsonrpc":"2.0","id":12,"method":"initialize","params":{}}`},
	} {
		s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		s.send(m.msg)
		if resp := s.wantResponses(m.id)[m.id]; resp["result"] == nil {
			t.Fatalf("want a result, got %v", resp)
		}
	}

	runs.release("USER_ID=1")
	s.wantResponses("1")
	runs.release("N=1")
	s.wantResponses("2")
	runs.release("N=2")
	s.wantResponses("3")
	s.finish()
}

func TestMCPReadsRunTogetherUpToTheCap(t *testing.T) {
	srv, runs := callsFixture(t)
	s := startMCPSession(t, srv)
	const reads = maxConcurrentReads + 2
	var ids []string
	for i := range reads {
		id := strconv.Itoa(i)
		ids = append(ids, id)
		s.send(toolCall(id, "get_user", "USER_ID", id))
	}
	running := map[string]bool{}
	for range maxConcurrentReads {
		running[runs.next(runs.started)] = true
	}
	for i := range maxConcurrentReads {
		if !running[fmt.Sprintf("USER_ID=%d", i)] {
			t.Fatalf("the first %d reads should run, got %v", maxConcurrentReads, running)
		}
	}
	s.settle() // also: the queued reads hold up nothing else
	runs.wantNoStart()

	// Each read that ends lets the next one in line start.
	runs.release("USER_ID=3")
	s.wantResponses("3")
	runs.wantStart(fmt.Sprintf("USER_ID=%d", maxConcurrentReads))
	for i, id := range ids {
		if i != 3 {
			go func() { runs.gate("USER_ID=" + id) <- struct{}{} }()
		}
	}
	s.responses(reads - 1)
	s.finish()
	if runs.most != maxConcurrentReads {
		t.Errorf("%d reads ran at once, want %d", runs.most, maxConcurrentReads)
	}
}

func TestMCPReadsDontWaitForWrites(t *testing.T) {
	srv, runs := callsFixture(t)
	s := startMCPSession(t, srv)
	s.send(toolCall("1", "pay", "N", "1"))
	runs.wantStart("N=1")
	s.send(toolCall("2", "pay", "N", "2"))
	s.send(toolCall("3", "get_user", "USER_ID", "1"))
	runs.wantStart("USER_ID=1")
	runs.release("USER_ID=1")
	s.wantResponses("3")
	runs.release("N=1")
	runs.wantStart("N=2")
	runs.release("N=2")
	s.wantResponses("1", "2")
	s.finish()
}

func TestMCPWritesRunOneAtATimeInArrivalOrder(t *testing.T) {
	srv, _ := callsFixture(t)
	// Not synchronised on purpose: the race detector reports overlapping runs.
	var order, want []string
	srv.runRequest = func(_ context.Context, args []string, _ map[string]string) ([]byte, error) {
		order = append(order, args[len(args)-1])
		return []byte(`{"ok":true}`), nil
	}
	var msgs []string
	for i := range 50 {
		msgs = append(msgs, toolCall(strconv.Itoa(i), "pay", "N", strconv.Itoa(i)))
		want = append(want, fmt.Sprintf("N=%d", i))
	}
	if got := rpc(t, srv, msgs...); len(got) != len(msgs) {
		t.Fatalf("want %d responses, got %d", len(msgs), len(got))
	}
	if !slices.Equal(order, want) {
		t.Fatalf("writes ran in order %v", order)
	}
}

func TestMCPSecondWriteWaitsForTheFirst(t *testing.T) {
	srv, runs := callsFixture(t)
	s := startMCPSession(t, srv)
	s.send(toolCall("1", "pay", "N", "1"))
	s.send(toolCall("2", "pay", "N", "2"))
	runs.wantStart("N=1")
	s.settle()
	runs.wantNoStart()
	runs.release("N=1")
	runs.wantStart("N=2")
	runs.release("N=2")
	s.wantResponses("1", "2")
	s.finish()
	if runs.most != 1 {
		t.Errorf("%d writes ran at once", runs.most)
	}
}

func TestMCPCancelStopsRunningAndQueuedCalls(t *testing.T) {
	srv, runs := callsFixture(t)
	s := startMCPSession(t, srv)
	s.send(toolCall("1", "pay", "N", "1"))
	runs.wantStart("N=1")
	s.send(toolCall(`"1"`, "pay", "N", "2")) // the string "1" is another id
	s.send(toolCall("3", "pay", "N", "3"))
	s.settle()

	// Unknown ids and malformed params are ignored.
	s.send(cancelCall(`"nope"`))
	s.send(cancelCall(`null`))
	s.send(`{"jsonrpc":"2.0","method":"notifications/cancelled"}`)

	s.send(cancelCall(`"1"`)) // queued: never runs
	s.send(cancelCall("1"))   // running: stopped, and the next one starts
	runs.wantStop("N=1")
	runs.wantStart("N=3")
	runs.release("N=3")
	s.wantResponses("3")

	s.send(cancelCall("3")) // already answered
	s.send(toolCall("3", "get_user", "USER_ID", "1"))
	runs.wantStart("USER_ID=1") // a later call may reuse the id
	runs.release("USER_ID=1")
	s.wantResponses("3")
	s.finish() // no response for the cancelled calls
	runs.wantNoStart()
}

func TestMCPCallsFinishAfterInputEnds(t *testing.T) {
	srv, runs := callsFixture(t)
	s := startMCPSession(t, srv)
	s.send(toolCall("1", "pay", "N", "1"))
	s.send(toolCall("2", "pay", "N", "2"))
	s.send(toolCall("3", "get_user", "USER_ID", "1"))
	s.in.Close()
	for range 2 { // the write and the read, in any order
		runs.next(runs.started)
	}
	runs.release("N=1")
	s.wantResponses("1")
	runs.wantStart("N=2")
	runs.release("N=2")
	s.wantResponses("2")
	runs.release("USER_ID=1")
	s.wantResponses("3")
	s.finish()
}

func TestMCPStopsCallsWhenItsContextIsCancelled(t *testing.T) {
	srv, runs := callsFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	s := startMCPSessionContext(ctx, t, srv)
	s.send(toolCall("1", "pay", "N", "1"))
	runs.wantStart("N=1")
	s.send(toolCall("2", "pay", "N", "2"))
	s.settle()
	cancel()
	if err := s.wait(); err != nil {
		t.Fatalf("serve returned %v, want nil", err)
	}
	// Runs have ended by the time serve returns, and nothing was answered.
	if runs.active != 0 || len(runs.stopped) != 1 {
		t.Fatalf("%d runs still active, %d stopped", runs.active, len(runs.stopped))
	}
	runs.wantNoStart()
	if s.lines.Scan() {
		t.Fatalf("unexpected message: %s", s.lines.Text())
	}
}

// failingWriter fails every write and counts them.
type failingWriter struct {
	err    error
	writes int
}

func (w *failingWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, w.err
}

func TestMCPWriteErrorEndsServe(t *testing.T) {
	srv, runs := callsFixture(t)
	in, w := io.Pipe() // stays open: only the failed write ends serve
	defer w.Close()
	out := &failingWriter{err: errors.New("broken pipe")}
	done := make(chan error, 1)
	go func() { done <- srv.serve(context.Background(), in, out) }()
	fmt.Fprintln(w, toolCall("1", "pay", "N", "1"))
	runs.wantStart("N=1")
	fmt.Fprintln(w, toolCall("2", "get_user", "USER_ID", "1"))
	runs.wantStart("USER_ID=1")
	runs.release("USER_ID=1") // its answer can't be written
	select {
	case err := <-done:
		if !errors.Is(err, out.err) {
			t.Fatalf("serve returned %v, want %v", err, out.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve kept running after a failed write")
	}
	runs.wantStop("N=1")
	if out.writes != 1 {
		t.Errorf("%d writes after the output failed", out.writes-1)
	}
}

// A post-response script can name a next request, but a tool call never
// passes --chain, so a read stays a read.
func TestMCPReadToolNeverChains(t *testing.T) {
	srv, calls := mcpFixture(t)
	saveTestRequest(t, srv.db, &types.SavedRequest{Name: "poll", Method: "GET", URL: "{{BASE_URL}}/poll", PostScript: `gurl.setNextRequest("create-order")`})
	rpc(t, srv, toolCall("1", "poll"))
	if want := []string{"poll", "--env", "dev"}; len(*calls) != 1 || !slices.Equal((*calls)[0], want) {
		t.Fatalf("run args = %v, want %v", *calls, want)
	}
}
