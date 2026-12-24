package commands

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bsreeram08/apigent/internal/brand"
	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/redact"
	"github.com/bsreeram08/apigent/internal/resolve"
	"github.com/bsreeram08/apigent/internal/runner"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

// The mcp command serves saved requests as Model Context Protocol tools
// over stdio. Each saved request is one tool. A call runs the request
// through `apigent --agent run` in a child process, so it gets exactly the
// agent-mode guarantees of the CLI: one resolution path, masked JSON output,
// an execution record, and no way to reveal secrets.
//
// The environment is fixed when the server starts. A tool's arguments are
// the placeholders that the environment and collection leave undefined;
// an agent cannot override a value they define (such as BASE_URL), so it
// cannot redirect a request, and the secrets attached to it, elsewhere.
//
// Ask variables and secret placeholders (sensitively named ones such as
// CG_TOKEN) are not tool arguments either: the server asks the user for
// them through MCP URL elicitation, on a page apigent serves on 127.0.0.1,
// and hands them to the run on its stdin. The value never passes through
// the client or the model. Form elicitation is not used: MCP forbids it for
// secrets. A client without URL elicitation gets a refusal naming the
// command to run in a terminal instead.
//
// Tool calls run in the background, so a slow one never delays other
// messages: calls that only read run up to maxConcurrentReads at a time, all
// others one at a time in the order they arrived. A call that asks the user
// for values joins its queue once it has them. The client can cancel any of
// them.

// mcpProtocolVersions are the MCP revisions this server speaks, newest first.
var mcpProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// mcpURLElicitationVersion is the first revision with URL elicitation.
const mcpURLElicitationVersion = "2025-11-25"

// mcpElicitationWait is how long a tool call waits for the user to consent
// to and complete a URL elicitation.
const mcpElicitationWait = 10 * time.Minute

// childStopWait is how long an interrupted child process may take to save
// its execution record before it is killed.
const childStopWait = 5 * time.Second

// MCPCommand serves saved requests as MCP tools on stdin/stdout.
func MCPCommand(db storage.DB, envStorage env.Store) *cli.Command {
	return &cli.Command{
		Name:  "mcp",
		Usage: "Serve saved requests as MCP tools over stdio",
		Description: `Starts a Model Context Protocol server on stdin/stdout. Every saved request
(or every request in --collection) becomes a tool. Calls run the request in
agent mode against the environment fixed at start (--env, else the active
one) and return the masked JSON result. Tool arguments can only fill
placeholders the environment and collection leave undefined.

Example client config: {"command": "apigent", "args": ["mcp", "--env", "dev"]}`,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "env", Aliases: []string{"e"}, Usage: "Environment for every call (default: the active one)"},
			&cli.StringFlag{Name: "collection", Aliases: []string{"c"}, Usage: "Expose only the requests in this collection"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			envName := c.String("env")
			if envName != "" {
				if e, err := envStorage.GetEnvByName(envName); err != nil || e == nil {
					return cli.Exit(fmt.Sprintf("environment '%s' not found", envName), 2)
				}
			} else if active, err := envStorage.GetActiveEnv(); err == nil {
				envName = active
			}
			self, err := os.Executable()
			if err != nil {
				return fmt.Errorf("cannot locate the %s binary to run requests: %w", brand.Name, err)
			}
			var global []string
			if dir := c.String("project-dir"); dir != "" {
				global = append(global, "--project-dir", dir)
			}
			srv := &mcpServer{
				db:         db,
				envStorage: envStorage,
				envName:    envName,
				collection: c.String("collection"),
				version:    c.Root().Version,
				runRequest: childRunner(self, global, childStopWait),
			}
			if term.IsTerminal(int(os.Stdin.Fd())) {
				fmt.Fprintf(os.Stderr, "%s mcp is an MCP server: an MCP client such as Claude Code starts it and talks JSON-RPC on stdin.\nAdd it to the client's config instead of running it here. Press Ctrl+C to quit.\n", brand.Name)
			}
			return srv.serve(ctx, os.Stdin, os.Stdout)
		},
	}
}

// childRunner runs `<self> --agent [global...] run <args...>` and returns its
// stdout: one JSON object in agent mode. Stderr is dropped; in agent mode
// every error is also reported on stdout. secrets, when set, are passed as
// JSON on the child's stdin (--vars-stdin), never on its command line. When
// ctx is done the child is interrupted, so it can still save its execution
// record, and killed if it does not exit within stopWait.
func childRunner(self string, global []string, stopWait time.Duration) func(ctx context.Context, args []string, secrets map[string]string) ([]byte, error) {
	return func(ctx context.Context, args []string, secrets map[string]string) ([]byte, error) {
		argv := append(append([]string{"--agent"}, global...), append([]string{"run"}, args...)...)
		var stdin []byte
		if len(secrets) > 0 {
			argv = append(argv, "--"+varsStdinFlag)
			var err error
			if stdin, err = json.Marshal(secrets); err != nil {
				return nil, err
			}
		}
		cmd := exec.CommandContext(ctx, self, argv...)
		cmd.Cancel = func() error {
			err := cmd.Process.Signal(os.Interrupt)
			if err == nil || errors.Is(err, os.ErrProcessDone) {
				return err
			}
			return cmd.Process.Kill() // no interrupt on this platform
		}
		cmd.WaitDelay = stopWait
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stdin = nil
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		err := cmd.Run()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			// A failed request still prints its JSON result.
			err = nil
		}
		return stdout.Bytes(), err
	}
}

type mcpServer struct {
	db         storage.DB
	envStorage env.Store
	envName    string
	collection string
	version    string
	// runRequest runs the CLI run command with args and secret values;
	// replaced in tests.
	runRequest func(ctx context.Context, args []string, secrets map[string]string) ([]byte, error)
	// elicitationWait overrides mcpElicitationWait in tests.
	elicitationWait time.Duration

	// urlElicitation is set when the client declared URL elicitation in a
	// protocol revision that has it. Only serve's loop touches it; each tool
	// call gets the value it had when the call arrived.
	urlElicitation bool

	stop   context.CancelFunc // ends serve and every running call
	outMu  sync.Mutex         // guards out and outErr
	out    io.Writer
	outErr error // the first failed write

	pendMu  sync.Mutex // guards nextID and pending
	nextID  int
	pending map[string]chan rpcMessage
	closed  chan struct{} // closed when the client input ends

	running sync.WaitGroup // goroutines answering a request
	calls   *callSet
	lookups *slots // one at a time: finding the tool a call names
	reads   *slots
	writes  *slots // one at a time
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcRequest is a request or notification the server sends to the client.
type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
)

// serve handles newline-delimited JSON-RPC messages until in is closed or
// ctx is cancelled (Ctrl+C, SIGTERM). Listing and calling tools happens in
// the background; everything else is answered at once, in order. When in is
// closed, calls already received still finish; when ctx is cancelled, they
// are stopped and not answered. No goroutine writes to out after serve
// returns.
func (s *mcpServer) serve(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, s.stop = context.WithCancel(ctx)
	defer s.stop()
	s.out, s.outErr = out, nil
	s.pending = make(map[string]chan rpcMessage)
	s.calls = newCallSet()
	s.lookups, s.reads, s.writes = newSlots(1), newSlots(maxConcurrentReads), newSlots(1)

	// Read in a goroutine: a read from stdin blocks until input arrives and
	// can't be interrupted, so the loop below must not wait on it alone.
	lines := make(chan []byte, 1024)
	s.closed = make(chan struct{})
	var readErr error // set before lines is closed
	go func() {
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 || s.deliver(line) {
				continue
			}
			select {
			case lines <- append([]byte(nil), line...):
			case <-ctx.Done():
				return
			}
		}
		readErr = scanner.Err()
		close(lines)
	}()

	var inputErr error
	for open := true; open && ctx.Err() == nil; {
		select {
		case <-ctx.Done():
		case line, ok := <-lines:
			if !ok {
				open, inputErr = false, readErr
				// No response can arrive any more. Cancellations
				// received before the end have been handled.
				close(s.closed)
				break
			}
			if resp := s.handle(ctx, line); resp != nil {
				_ = s.write(resp) // a failure ends the loop and is returned below
			}
		}
	}
	s.running.Wait()
	if err := s.writeError(); err != nil {
		return err
	}
	return inputErr
}

// write sends one message to the client. The first failure ends serve, which
// returns it.
func (s *mcpServer) write(v any) error {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if s.outErr == nil {
		if s.outErr = writeJSONLine(s.out, v); s.outErr != nil {
			s.stop()
		}
	}
	return s.outErr
}

func (s *mcpServer) writeError() error {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	return s.outErr
}

// deliver hands a response from the client to the call waiting for it and
// reports whether line was such a response.
func (s *mcpServer) deliver(line []byte) bool {
	var msg rpcMessage
	if json.Unmarshal(line, &msg) != nil || msg.Method != "" || len(msg.ID) == 0 {
		return false
	}
	var id string
	if json.Unmarshal(msg.ID, &id) != nil {
		return false
	}
	s.pendMu.Lock()
	ch := s.pending[id]
	delete(s.pending, id)
	s.pendMu.Unlock()
	if ch == nil {
		return true // a response nobody waits for any more
	}
	ch <- msg
	return true
}

// request sends a request to the client and waits for its response.
func (s *mcpServer) request(ctx context.Context, method string, params any, wait time.Duration) (rpcMessage, error) {
	s.pendMu.Lock()
	s.nextID++
	id := fmt.Sprintf("%s-%d", brand.Name, s.nextID)
	ch := make(chan rpcMessage, 1)
	s.pending[id] = ch
	s.pendMu.Unlock()
	defer func() {
		s.pendMu.Lock()
		delete(s.pending, id)
		s.pendMu.Unlock()
	}()
	if err := s.write(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		return rpcMessage{}, err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case msg := <-ch:
		if msg.Error != nil {
			return msg, fmt.Errorf("%s failed: %s", method, msg.Error.Message)
		}
		return msg, nil
	case <-ctx.Done():
		return rpcMessage{}, ctx.Err()
	case <-s.closed:
		return rpcMessage{}, fmt.Errorf("the client closed the connection")
	case <-timer.C:
		return rpcMessage{}, fmt.Errorf("no answer to %s within %s", method, wait)
	}
}

// handle returns the response to one message, or nil when there is none yet
// (listing and calling tools answer from the background) or at all (a
// notification). It never waits for a tool call.
func (s *mcpServer) handle(ctx context.Context, line []byte) *rpcResponse {
	var msg rpcMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		return &rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: rpcParseError, Message: "parse error"}}
	}
	if len(msg.ID) == 0 || string(msg.ID) == "null" {
		if msg.Method == "notifications/cancelled" {
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(msg.Params, &p) == nil {
				s.calls.cancel(p.RequestID)
			}
		}
		return nil // notification (e.g. notifications/initialized): no reply
	}
	resp := &rpcResponse{JSONRPC: "2.0", ID: msg.ID}
	if msg.JSONRPC != "2.0" || msg.Method == "" {
		resp.Error = &rpcError{Code: rpcInvalidRequest, Message: "invalid request"}
		return resp
	}
	switch msg.Method {
	case "initialize":
		resp.Result = s.initialize(msg.Params)
	case "ping":
		resp.Result = struct{}{}
	case "tools/list":
		s.background(ctx, msg.ID, s.listTools)
		return nil
	case "tools/call":
		canAsk := s.urlElicitation
		s.background(ctx, msg.ID, func(ctx context.Context, lookup *slot) (any, *rpcError) {
			return s.callTool(ctx, msg.Params, canAsk, lookup)
		})
		return nil
	default:
		resp.Error = &rpcError{Code: rpcMethodNotFound, Message: "method not found: " + msg.Method}
	}
	return resp
}

// background answers the request with id from a goroutine, unless it is
// cancelled first. do gets a place in the lookup queue, taken in arrival
// order; it must wait for it before it reads the store and should leave as
// soon as it is done with that. What do returns once ctx is done is dropped.
func (s *mcpServer) background(ctx context.Context, id json.RawMessage, do func(ctx context.Context, lookup *slot) (any, *rpcError)) {
	call := s.calls.add(ctx, id)
	lookup := s.lookups.join()
	s.running.Go(func() {
		defer lookup.leave()
		result, rpcErr := do(call.ctx, lookup)
		if !s.calls.finish(call) {
			return
		}
		resp := &rpcResponse{JSONRPC: "2.0", ID: id, Error: rpcErr}
		if rpcErr == nil {
			resp.Result = result
		}
		_ = s.write(resp) // a failure ends serve, which returns it
	})
}

func (s *mcpServer) initialize(params json.RawMessage) any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Elicitation *struct {
				URL *struct{} `json:"url"`
			} `json:"elicitation"`
		} `json:"capabilities"`
	}
	_ = json.Unmarshal(params, &p)
	version := mcpProtocolVersions[0]
	for _, v := range mcpProtocolVersions {
		if v == p.ProtocolVersion {
			version = v
		}
	}
	// Revisions are dates, so they compare as strings.
	s.urlElicitation = version >= mcpURLElicitationVersion && p.Capabilities.Elicitation != nil && p.Capabilities.Elicitation.URL != nil
	instructions := "Each tool runs one saved HTTP request and returns the masked JSON result. " +
		"Secrets stay inside " + brand.Name + "; tool arguments only fill placeholders the environment leaves undefined. " +
		"Secret values a request needs on each run are asked from the user directly, never through tool arguments."
	if s.envName != "" {
		instructions += " Environment: " + s.envName + "."
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": brand.Name, "version": s.version},
		"instructions":    instructions,
	}
}

type mcpTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

// toolEntry is a saved request exposed as a tool.
type toolEntry struct {
	tool mcpTool
	req  *types.SavedRequest
	// write is set when the request may change data. A run sends only this
	// request: scripts cannot change its method, and setNextRequest is only
	// followed with --chain, which a tool call never passes.
	write bool
	// asked are the fillable placeholders the user is asked for through
	// elicitation instead of the agent: ask variables and sensitively
	// named or secret-marked ones.
	asked []string
}

// collectionCache reads each collection from the store once. Planning a
// request looks its collection up, and every store lookup opens the
// database: a listing of hundreds of requests must not do that for each.
// It lives for one listing, so later changes are seen.
type collectionCache struct {
	storage.DB
	found map[string]collectionLookup
	raw   map[string]collectionLookup
}

type collectionLookup struct {
	collection *types.Collection
	err        error
}

func newCollectionCache(db storage.DB) *collectionCache {
	return &collectionCache{DB: db, found: map[string]collectionLookup{}, raw: map[string]collectionLookup{}}
}

func (c *collectionCache) GetCollectionByName(name string) (*types.Collection, error) {
	return lookupOnce(c.found, name, c.DB.GetCollectionByName)
}

func (c *collectionCache) GetRawCollectionByName(name string) (*types.Collection, error) {
	return lookupOnce(c.raw, name, c.DB.GetRawCollectionByName)
}

func lookupOnce(cache map[string]collectionLookup, name string, get func(string) (*types.Collection, error)) (*types.Collection, error) {
	l, ok := cache[name]
	if !ok {
		l.collection, l.err = get(name)
		cache[name] = l
	}
	return l.collection, l.err
}

// tools lists the exposed requests, sorted by name, with unique tool names;
// only the tool named only, when it is not empty.
func (s *mcpServer) tools(ctx context.Context, only string) ([]toolEntry, error) {
	reqs, err := s.db.ListRequests(&storage.ListOptions{Collection: s.collection})
	if err != nil {
		return nil, fmt.Errorf("listing saved requests: %w", err)
	}
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].Name < reqs[j].Name })
	var e *env.Environment
	if s.envName != "" {
		found, err := s.envStorage.GetEnvByName(s.envName)
		if err != nil || found == nil {
			return nil, fmt.Errorf("environment '%s' not found", s.envName)
		}
		e = found
	}
	// Each store lookup opens the database, so look up the environment once
	// and each collection's variables once per listing, not once per request.
	scopes := map[string]resolve.Scopes{}
	db := newCollectionCache(s.db)
	planner := runner.NewRunner(db, s.envStorage)
	used := map[string]bool{}
	entries := make([]toolEntry, 0, len(reqs))
	for _, req := range reqs {
		// Every name counts, wanted or not: it decides the suffixes.
		name := uniqueToolName(req.Name, used)
		if only != "" && name != only {
			continue
		}
		sc, ok := scopes[req.Collection]
		if !ok {
			sc = runner.ScopesFor(db, e, req.Collection, map[string]string{})
			scopes[req.Collection] = sc
		}
		args, asked := splitAsked(req, sc, fillable(ctx, planner, req, sc))
		props := map[string]any{}
		for _, name := range args {
			props[name] = map[string]any{"type": "string", "description": "Value for the {{" + name + "}} placeholder"}
		}
		schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(args) > 0 {
			schema["required"] = args
		}
		shown := redact.SavedRequest(req)
		desc := fmt.Sprintf("%s %s (saved request %q", shown.Method, shown.URL, req.Name)
		if req.Collection != "" {
			desc += ", collection " + req.Collection
		}
		desc += "). Returns the masked JSON result: status, headers, body, assertions, extracted variables."
		if len(asked) > 0 {
			desc += " The user is asked for " + strings.Join(asked, ", ") + " directly on each call; never pass or request those values."
		}
		write := env.WriteMethod(req.Method)
		entries = append(entries, toolEntry{req: req, write: write, asked: asked, tool: mcpTool{
			Name:        name,
			Title:       req.Name,
			Description: desc,
			InputSchema: schema,
			Annotations: map[string]any{
				"readOnlyHint":  !write,
				"openWorldHint": true,
			},
		}})
	}
	return entries, nil
}

// fillable lists the placeholders of req that the pinned environment and
// the request's collection (in scopes) leave undefined: the only values a
// tool call may supply. It plans the request without sending it.
func fillable(ctx context.Context, planner *runner.Runner, req *types.SavedRequest, scopes resolve.Scopes) []string {
	plan := planner.PlanSavedRequest(ctx, req, scopes)
	return plan.Result.Problems.Missing()
}

// splitAsked splits the fillable placeholders of req into tool arguments
// and those the user is asked for: ask variables, secret-marked and
// sensitively named ones. Both are sorted as fillable is.
func splitAsked(req *types.SavedRequest, scopes resolve.Scopes, fillable []string) (args, asked []string) {
	ask := map[string]bool{}
	for _, name := range resolve.AskVariables(req) {
		ask[name] = true
	}
	for _, name := range fillable {
		if ask[name] || scopes.EnvSecrets[name] || scopes.CollectionSecrets[name] || secretArgName(name) {
			asked = append(asked, name)
			continue
		}
		args = append(args, name)
	}
	return args, asked
}

// secretWords are the last words of names that hold a secret: API_KEY,
// adminToken, DB_PASSWORD, MPP_CLIENT_SECRET.
var secretWords = map[string]bool{
	"token": true, "key": true, "apikey": true, "secret": true, "password": true,
	"passwd": true, "pwd": true, "passphrase": true, "credential": true, "credentials": true,
}

// secretArgName reports whether a placeholder name ends in a word that
// names a secret. Only the last word counts, so KEY_ID, KEY_NAME, tokenId
// and tokenize stay ordinary tool arguments.
func secretArgName(name string) bool {
	words := strings.FieldsFunc(camelToSnake(name), func(r rune) bool { return r == '_' || r == '-' || r == '.' })
	return len(words) > 0 && secretWords[strings.ToLower(words[len(words)-1])]
}

// camelToSnake puts an underscore before each upper-case letter that
// follows a lower-case letter or digit: adminToken -> admin_Token.
func camelToSnake(name string) string {
	var b strings.Builder
	for i, r := range name {
		if i > 0 && r >= 'A' && r <= 'Z' {
			if prev := name[i-1]; (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') {
				b.WriteByte('_')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (s *mcpServer) listTools(ctx context.Context, lookup *slot) (any, *rpcError) {
	if lookup.wait(ctx) != nil {
		return nil, nil // cancelled: not answered
	}
	entries, err := s.tools(ctx, "")
	if err != nil {
		return nil, &rpcError{Code: rpcInvalidParams, Message: err.Error()}
	}
	tools := make([]mcpTool, len(entries))
	for i, e := range entries {
		tools[i] = e.tool
	}
	return map[string]any{"tools": tools}, nil
}

// callTool runs one tool call. canAsk tells whether the client can ask the
// user for values. Calls are looked up in arrival order and take their place
// among the reads or writes before the next lookup starts, which keeps
// writes in arrival order. One that asks the user for values takes its place
// once it has them, so an unanswered question holds up no other call.
func (s *mcpServer) callTool(ctx context.Context, params json.RawMessage, canAsk bool, lookup *slot) (any, *rpcError) {
	if lookup.wait(ctx) != nil {
		return nil, nil // cancelled: not answered
	}
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "tools/call needs a tool name"}
	}
	entries, err := s.tools(ctx, p.Name)
	if err != nil {
		return nil, &rpcError{Code: rpcInvalidParams, Message: err.Error()}
	}
	if len(entries) == 0 {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "unknown tool: " + p.Name}
	}
	entry := &entries[0]

	allowed := map[string]bool{}
	if props, ok := entry.tool.InputSchema["properties"].(map[string]any); ok {
		for name := range props {
			allowed[name] = true
		}
	}
	args := []string{entry.req.Name}
	if s.envName != "" {
		args = append(args, "--env", s.envName)
	}
	names := make([]string, 0, len(p.Arguments))
	for name := range p.Arguments {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !allowed[name] {
			return toolError(fmt.Sprintf("argument %q is not allowed: only placeholders the environment leaves undefined can be set (allowed: %s)", name, joinOrNone(entry.tool.InputSchema))), nil
		}
		value, ok := p.Arguments[name].(string)
		if !ok {
			return toolError(fmt.Sprintf("argument %q must be a string", name)), nil
		}
		args = append(args, "--var", name+"="+value)
	}

	queue := s.reads
	if entry.write {
		queue = s.writes
	}
	var turn *slot
	var secrets map[string]string
	if len(entry.asked) == 0 {
		turn = queue.join()
		lookup.leave()
	} else {
		lookup.leave()
		values, refusal := s.elicit(ctx, entry.req, entry.asked, canAsk)
		if refusal != "" {
			return toolError(refusal), nil
		}
		secrets = values
		turn = queue.join()
	}
	defer turn.leave()
	if turn.wait(ctx) != nil {
		return nil, nil // cancelled: not answered
	}

	out, err := s.runRequest(ctx, args, secrets)
	if err != nil {
		return toolError("running the request failed: " + err.Error()), nil
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return toolError("the request produced no result"), nil
	}
	var status struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal([]byte(text), &status)
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": !status.OK,
	}, nil
}

func toolError(msg string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": msg}},
		"isError": true,
	}
}

func joinOrNone(schema map[string]any) string {
	req, _ := schema["required"].([]string)
	if len(req) == 0 {
		return "none"
	}
	return strings.Join(req, ", ")
}

var toolNameInvalid = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// uniqueToolName turns a request name into a tool name that MCP clients
// accept (letters, digits, _ and -, at most 64 characters), unique in used.
func uniqueToolName(name string, used map[string]bool) string {
	base := strings.Trim(toolNameInvalid.ReplaceAllString(name, "_"), "_")
	if base == "" {
		base = "request"
	}
	if len(base) > 60 {
		base = base[:60]
	}
	candidate := base
	for i := 2; used[candidate]; i++ {
		candidate = fmt.Sprintf("%s_%d", base, i)
	}
	used[candidate] = true
	return candidate
}
