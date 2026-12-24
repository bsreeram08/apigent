package commands

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bsreeram08/apigent/pkg/types"
)

// secretToolFixture adds "rotate key" to mcpFixture: ADMIN_TOKEN is an ask
// variable and DB_PASSWORD has a secret-like name, so neither may be a tool
// argument; NAME is an ordinary one.
func secretToolFixture(t *testing.T) (*mcpServer, *[][]string, *[]map[string]string) {
	t.Helper()
	srv, calls := mcpFixture(t)
	saveTestRequest(t, srv.db, &types.SavedRequest{
		Name:    "rotate key",
		Method:  "POST",
		URL:     "{{BASE_URL}}/keys/{{NAME}}",
		Headers: []types.Header{{Key: "X-Admin", Value: "{{ADMIN_TOKEN:ask}}"}},
		Body:    `{"db":"{{DB_PASSWORD}}"}`,
	})
	var secrets []map[string]string
	run := srv.runRequest
	srv.runRequest = func(ctx context.Context, args []string, s map[string]string) ([]byte, error) {
		secrets = append(secrets, s)
		return run(ctx, args, s)
	}
	srv.elicitationWait = 5 * time.Second
	return srv, calls, &secrets
}

const (
	initURLElicitation = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{"elicitation":{"url":{}}},"clientInfo":{"name":"t","version":"0"}}}`
	callRotateKey      = `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"rotate_key","arguments":{"NAME":"k1"}}}`
)

func TestMCPToolsLeaveAskedValuesOutOfArguments(t *testing.T) {
	srv, _, _ := secretToolFixture(t)
	got := rpc(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	var list struct {
		Tools []mcpTool `json:"tools"`
	}
	raw, _ := json.Marshal(got["2"]["result"])
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	var rotate *mcpTool
	for i := range list.Tools {
		if list.Tools[i].Name == "rotate_key" {
			rotate = &list.Tools[i]
		}
	}
	if rotate == nil {
		t.Fatalf("no rotate_key tool in %s", raw)
	}
	props := rotate.InputSchema["properties"].(map[string]any)
	if len(props) != 1 || props["NAME"] == nil {
		t.Fatalf("only NAME may be an argument, got %v", props)
	}
	if !strings.Contains(rotate.Description, "ADMIN_TOKEN, DB_PASSWORD") {
		t.Errorf("description should say the user is asked for them: %s", rotate.Description)
	}

	// Passing one anyway is refused.
	got = rpc(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"rotate_key","arguments":{"NAME":"k1","ADMIN_TOKEN":"sk-test-123"}}}`)
	if res, _ := got["3"]["result"].(map[string]any); res == nil || res["isError"] != true {
		if got["3"]["error"] == nil {
			t.Fatalf("an asked value passed as argument must be refused, got %v", got["3"])
		}
	}
}

func TestMCPRefusesAskedValuesWithoutURLElicitation(t *testing.T) {
	for name, init := range map[string]string{
		"no elicitation": `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{}}}`,
		"form only":      `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{"elicitation":{}}}}`,
		"old revision":   `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{"elicitation":{"url":{}}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, calls, _ := secretToolFixture(t)
			got := rpc(t, srv, init, callRotateKey)
			res := got["9"]["result"].(map[string]any)
			text, _ := json.Marshal(res["content"])
			if res["isError"] != true || !strings.Contains(string(text), "does not support URL elicitation") || !strings.Contains(string(text), `run \"rotate key\" --env dev`) {
				t.Fatalf("want a refusal naming the terminal command, got %v", res)
			}
			if len(*calls) != 0 {
				t.Fatalf("nothing may run: %v", *calls)
			}
		})
	}
}

// mcpSession runs serve over pipes so the test can answer the server's
// requests.
type mcpSession struct {
	t     *testing.T
	in    *io.PipeWriter
	lines *bufio.Scanner
	done  chan error
}

func startMCPSession(t *testing.T, srv *mcpServer) *mcpSession {
	t.Helper()
	return startMCPSessionContext(context.Background(), t, srv)
}

func startMCPSessionContext(ctx context.Context, t *testing.T, srv *mcpServer) *mcpSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &mcpSession{t: t, in: inW, lines: bufio.NewScanner(outR), done: make(chan error, 1)}
	go func() {
		s.done <- srv.serve(ctx, inR, outW)
		outW.Close()
	}()
	t.Cleanup(func() {
		inW.Close()
		outR.Close()
	})
	return s
}

func (s *mcpSession) send(line string) {
	s.t.Helper()
	if _, err := io.WriteString(s.in, line+"\n"); err != nil {
		s.t.Fatal(err)
	}
}

func (s *mcpSession) next() map[string]any {
	s.t.Helper()
	got := make(chan map[string]any, 1)
	go func() {
		if !s.lines.Scan() {
			got <- nil
			return
		}
		var m map[string]any
		_ = json.Unmarshal(s.lines.Bytes(), &m)
		got <- m
	}()
	select {
	case m := <-got:
		if m == nil {
			s.t.Fatal("server output ended")
		}
		return m
	case <-time.After(5 * time.Second):
		s.t.Fatal("no message from the server")
	}
	return nil
}

// elicitation starts a rotate key call and returns the elicitation/create
// request the server sends for it.
func (s *mcpSession) elicitation() (id any, params map[string]any) {
	s.t.Helper()
	s.send(initURLElicitation)
	if init := s.next(); init["result"] == nil {
		s.t.Fatalf("initialize failed: %v", init)
	}
	s.send(callRotateKey)
	req := s.next()
	if req["method"] != "elicitation/create" {
		s.t.Fatalf("want elicitation/create, got %v", req)
	}
	return req["id"], req["params"].(map[string]any)
}

// responses reads n responses, which may come in any order, by JSON id.
func (s *mcpSession) responses(n int) map[string]map[string]any {
	s.t.Helper()
	byID := map[string]map[string]any{}
	for range n {
		m := s.next()
		if m["method"] != nil {
			s.t.Fatalf("want a response, got %v", m)
		}
		id, _ := json.Marshal(m["id"])
		byID[string(id)] = m
	}
	return byID
}

// wantResponses reads one response for each JSON id and fails on any other.
func (s *mcpSession) wantResponses(ids ...string) map[string]map[string]any {
	s.t.Helper()
	got := s.responses(len(ids))
	for _, id := range ids {
		if got[id] == nil {
			s.t.Fatalf("no response for %s, got %v", id, got)
		}
	}
	return got
}

// finish closes the input and fails unless serve ends without an error and
// without another message.
func (s *mcpSession) finish() {
	s.t.Helper()
	s.in.Close()
	if s.lines.Scan() {
		s.t.Fatalf("unexpected message: %s", s.lines.Text())
	}
	if err := s.wait(); err != nil {
		s.t.Fatalf("serve returned %v", err)
	}
}

// wait returns what serve returned.
func (s *mcpSession) wait() error {
	s.t.Helper()
	select {
	case err := <-s.done:
		return err
	case <-time.After(5 * time.Second):
		s.t.Fatal("serve did not return")
		return nil
	}
}

func (s *mcpSession) answer(id any, action string) {
	s.t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"action": action}})
	s.send(string(raw))
}

func TestMCPAsksThroughURLElicitation(t *testing.T) {
	srv, calls, secrets := secretToolFixture(t)
	s := startMCPSession(t, srv)
	id, params := s.elicitation()
	if params["mode"] != "url" || params["elicitationId"] == "" {
		t.Fatalf("want URL mode with an id, got %v", params)
	}
	link := params["url"].(string)
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "http" || !strings.HasPrefix(u.Host, "127.0.0.1:") || len(u.Path) < len("/ask/")+40 {
		t.Fatalf("want an unguessable 127.0.0.1 link, got %q", link)
	}
	s.answer(id, "accept")

	page, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != 200 || page.Header.Get("Cache-Control") != "no-store" || !strings.Contains(string(body), `name="ADMIN_TOKEN" type="password"`) {
		t.Fatalf("form page: %d %v\n%s", page.StatusCode, page.Header, body)
	}

	// Another origin, another path or a missing value is refused.
	form := url.Values{"ADMIN_TOKEN": {"sk-test-admin"}, "DB_PASSWORD": {"sk-test-db"}}
	cross, _ := http.NewRequest(http.MethodPost, link, strings.NewReader(form.Encode()))
	cross.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cross.Header.Set("Origin", "https://evil.example")
	if resp, err := http.DefaultClient.Do(cross); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin post: %v %v", resp, err)
	}
	if resp, err := http.PostForm("http://"+u.Host+"/ask/guess", form); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("wrong token: %v %v", resp, err)
	}
	if resp, err := http.PostForm(link, url.Values{"ADMIN_TOKEN": {"x"}}); err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing value: %v %v", resp, err)
	}

	resp, err := http.PostForm(link, form)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("submit: %v %v", resp, err)
	}
	resp.Body.Close()

	complete := s.next()
	if complete["method"] != "notifications/elicitation/complete" || complete["params"].(map[string]any)["elicitationId"] != params["elicitationId"] {
		t.Fatalf("want elicitation/complete, got %v", complete)
	}
	result := s.next()
	res := result["result"].(map[string]any)
	if result["id"] != float64(9) || res["isError"] != false {
		t.Fatalf("want the tool result, got %v", result)
	}
	if len(*calls) != 1 || strings.Contains(strings.Join((*calls)[0], " "), "sk-test") {
		t.Fatalf("secrets must not be in the arguments: %v", *calls)
	}
	if got := (*secrets)[0]; got["ADMIN_TOKEN"] != "sk-test-admin" || got["DB_PASSWORD"] != "sk-test-db" || len(got) != 2 {
		t.Fatalf("want the typed values handed to the run, got %v", got)
	}
	if _, err := http.Get(link); err == nil {
		t.Fatal("the page must stop once the values are sent")
	}
}

func TestMCPDeclinedElicitationRunsNothing(t *testing.T) {
	srv, calls, _ := secretToolFixture(t)
	s := startMCPSession(t, srv)
	id, params := s.elicitation()
	s.answer(id, "decline")
	result := s.next()
	res := result["result"].(map[string]any)
	text, _ := json.Marshal(res["content"])
	if res["isError"] != true || !strings.Contains(string(text), "did not provide") {
		t.Fatalf("want a refusal, got %v", result)
	}
	if len(*calls) != 0 {
		t.Fatalf("nothing may run: %v", *calls)
	}
	if _, err := http.Get(params["url"].(string)); err == nil {
		t.Fatal("the page must stop after a decline")
	}
}

func TestSecretArgName(t *testing.T) {
	for name, want := range map[string]bool{
		"API_KEY": true, "API_SECRET": true, "adminToken": true, "authToken": true, "SA_KEY": true,
		"LOGIN_PASSWORD": true, "MPP_CLIENT_SECRET": true, "pmKey": true, "TOKEN": true, "token": true,
		"KEY_ID": false, "KEY_NAME": false, "tokenId": false, "tokenize": false,
		"enforcedTokenisation": false, "USER_ID": false, "MERCHANT_ID": false, "keyword": false,
	} {
		if got := secretArgName(name); got != want {
			t.Errorf("secretArgName(%q) = %v, want %v", name, got, want)
		}
	}
}

// askRotateKey starts a rotate key call and returns the server's question.
func (s *mcpSession) askRotateKey(id int, name string) (askID any, link string) {
	s.t.Helper()
	s.send(toolCall(strconv.Itoa(id), "rotate_key", "NAME", name))
	req := s.next()
	if req["method"] != "elicitation/create" {
		s.t.Fatalf("want elicitation/create, got %v", req)
	}
	return req["id"], req["params"].(map[string]any)["url"].(string)
}

// submitForm enters value for both secrets of rotate key.
func submitForm(t *testing.T, link, value string) {
	t.Helper()
	resp, err := http.PostForm(link, url.Values{"ADMIN_TOKEN": {value}, "DB_PASSWORD": {value}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("submit: %d", resp.StatusCode)
	}
}

func TestMCPUnansweredElicitationBlocksNoOtherCall(t *testing.T) {
	srv, _, _ := secretToolFixture(t)
	runs := gateRuns(t, srv)
	s := startMCPSession(t, srv)
	s.send(initURLElicitation)
	s.wantResponses("1")
	askID, link := s.askRotateKey(9, "k1")

	// Reads and writes that arrive later run while the question is open.
	s.send(toolCall("2", "create-order"))
	runs.wantStart("create-order")
	runs.release("create-order")
	s.wantResponses("2")
	s.send(toolCall("3", "get_user", "USER_ID", "1"))
	runs.wantStart("USER_ID=1")
	runs.release("USER_ID=1")
	s.wantResponses("3")

	// With its values, the call queues behind the write that is running.
	s.send(toolCall("4", "create-order"))
	runs.wantStart("create-order")
	s.answer(askID, "accept")
	submitForm(t, link, "sk-test-1")
	if m := s.next(); m["method"] != "notifications/elicitation/complete" {
		t.Fatalf("want elicitation/complete, got %v", m)
	}
	s.send(`{"jsonrpc":"2.0","id":5,"method":"ping"}`)
	s.wantResponses("5")
	runs.wantNoStart()
	runs.release("create-order")
	s.wantResponses("4")
	runs.wantStart("NAME=k1")
	runs.release("NAME=k1")
	s.wantResponses("9")
	s.finish()
}

func TestMCPConcurrentElicitationsAreIndependent(t *testing.T) {
	srv, _, _ := secretToolFixture(t)
	got := make(chan string, 2)
	srv.runRequest = func(_ context.Context, args []string, secrets map[string]string) ([]byte, error) {
		got <- args[len(args)-1] + " " + secrets["ADMIN_TOKEN"]
		return []byte(`{"ok":true}`), nil
	}
	s := startMCPSession(t, srv)
	s.send(initURLElicitation)
	s.wantResponses("1")
	ask1, link1 := s.askRotateKey(11, "k1")
	ask2, link2 := s.askRotateKey(12, "k2")
	if ask1 == ask2 || link1 == link2 {
		t.Fatalf("the questions share an id or a page: %v %v", ask1, ask2)
	}

	// The second is answered first; the first keeps waiting.
	for _, c := range []struct {
		ask              any
		link, value, run string
		id               string
	}{
		{ask2, link2, "sk-test-2", "NAME=k2 sk-test-2", "12"},
		{ask1, link1, "sk-test-1", "NAME=k1 sk-test-1", "11"},
	} {
		s.answer(c.ask, "accept")
		submitForm(t, c.link, c.value)
		if m := s.next(); m["method"] != "notifications/elicitation/complete" {
			t.Fatalf("want elicitation/complete, got %v", m)
		}
		s.wantResponses(c.id)
		if run := <-got; run != c.run {
			t.Fatalf("ran %q, want %q", run, c.run)
		}
	}
	s.finish()
}

func TestMCPCancelWhileEliciting(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprintf("accepted=%v", accepted), func(t *testing.T) {
			srv, calls, _ := secretToolFixture(t)
			s := startMCPSession(t, srv)
			s.send(initURLElicitation)
			s.wantResponses("1")
			askID, link := s.askRotateKey(9, "k1")
			if accepted {
				s.answer(askID, "accept")
			}
			s.send(cancelCall("9"))
			s.finish() // no response
			if len(*calls) != 0 {
				t.Fatalf("nothing may run: %v", *calls)
			}
			if _, err := http.Get(link); err == nil {
				t.Fatal("the page must stop when the call is cancelled")
			}
		})
	}
}

func TestMCPElicitationFailsWhenInputEnds(t *testing.T) {
	srv, calls, _ := secretToolFixture(t)
	srv.elicitationWait = time.Hour
	s := startMCPSession(t, srv)
	s.send(initURLElicitation)
	s.wantResponses("1")
	s.askRotateKey(9, "k1")
	s.in.Close()
	res := s.wantResponses("9")["9"]["result"].(map[string]any)
	text, _ := json.Marshal(res["content"])
	if res["isError"] != true || !strings.Contains(string(text), "closed the connection") {
		t.Fatalf("want a refusal, got %v", res)
	}
	s.finish()
	if len(*calls) != 0 {
		t.Fatalf("nothing may run: %v", *calls)
	}
}
