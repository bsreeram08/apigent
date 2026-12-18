package commands

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

func TestRunPickJSONReplacesBodyAndHeaders(t *testing.T) {
	clearAgentEnv(t)
	server := quietServer(t)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "ok", Method: "GET", URL: server.URL + "/ok"})

	stdout, stderr, err := runGurl(t, db, env.NewMemoryStore(), "ok", "--json", "--pick", "$.id", "--pick", "header:content-type", "--pick", "$.missing")
	if err != nil {
		t.Fatalf("run --pick: %v\nstderr: %s", err, stderr)
	}
	got := decodeOne(t, stdout)
	if _, ok := got["body"]; ok {
		t.Errorf("body should be left out with --pick: %s", stdout)
	}
	if _, ok := got["response_headers"]; ok {
		t.Errorf("response headers should be left out with --pick: %s", stdout)
	}
	picked, _ := got["picked"].(map[string]any)
	if picked["$.id"] != "u-1" || picked["header:content-type"] != "application/json" {
		t.Errorf("picked = %#v", got["picked"])
	}
	if v, ok := picked["$.missing"]; !ok || v != nil {
		t.Errorf("a missing path should be null, got %#v", picked)
	}
	if got["ok"] != true || got["status"] != 200.0 {
		t.Errorf("status fields should stay: %s", stdout)
	}
}

func TestRunPickAgentModeMasksSecrets(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv(AgentEnvVar, "1")
	server := echoServer(t)
	db := memstore.New()
	saveTestRequest(t, db, secretRequest("echo", server.URL))

	stdout, stderr, err := runGurl(t, db, secretEnvStore(t), "echo", "--env", "dev", "--pick", "$.auth", "--pick", "$")
	if err != nil {
		t.Fatalf("run --pick: %v\nstderr: %s", err, stderr)
	}
	if strings.Contains(stdout+stderr, agentTestSecret) {
		t.Fatalf("secret leaked through --pick:\n%s\n%s", stdout, stderr)
	}
	picked, _ := decodeOne(t, stdout)["picked"].(map[string]any)
	if auth, _ := picked["$.auth"].(string); !strings.HasPrefix(auth, "Bearer ") {
		t.Errorf("picked auth = %#v", picked["$.auth"])
	}
}

func TestRunPickTextPrintsOnlyValues(t *testing.T) {
	clearAgentEnv(t)
	server := quietServer(t)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "ok", Method: "GET", URL: server.URL + "/ok"})

	stdout, stderr, err := runGurl(t, db, env.NewMemoryStore(), "ok", "--pick", "$.id", "--pick", "$.ok")
	if err != nil {
		t.Fatalf("run --pick: %v\nstderr: %s", err, stderr)
	}
	if stdout != "u-1\ntrue\n" {
		t.Fatalf("stdout = %q, want the picked values only", stdout)
	}
}

func TestRunPickNotJSONFails(t *testing.T) {
	clearAgentEnv(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("plain text"))
	}))
	t.Cleanup(server.Close)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "text", Method: "GET", URL: server.URL})

	stdout, _, err := runGurl(t, db, env.NewMemoryStore(), "text", "--json", "--pick", "$.id")
	if err == nil || !isReported(err) {
		t.Fatalf("want a reported error, got %v", err)
	}
	got := decodeOne(t, stdout)
	if got["ok"] != false || got["body"] != "plain text" || !strings.Contains(got["error"].(string), "--pick $.id") {
		t.Fatalf("want ok=false with the body kept and the pick error: %s", stdout)
	}

	_, _, err = runGurl(t, db, env.NewMemoryStore(), "text", "--pick", "$.id")
	if err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Fatalf("text mode: want a not-JSON error, got %v", err)
	}
}

func TestRunPickUsageErrors(t *testing.T) {
	clearAgentEnv(t)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "ok", Method: "GET", URL: "http://127.0.0.1:1"})
	for _, args := range [][]string{
		{"ok", "--pick", "  "},
		{"ok", "--pick", "header:"},
		{"ok", "--pick", "$.id", "--dry-run"},
	} {
		cmd := RunCommand(db, env.NewMemoryStore())
		cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {} // keep cli.Exit from exiting the test
		var err error
		captureStreams(t, func() { err = cmd.Run(context.Background(), append([]string{"run"}, args...)) })
		var exit cli.ExitCoder
		if err == nil || !errors.As(err, &exit) || exit.ExitCode() != 2 {
			t.Errorf("%v: want usage exit 2, got %v", args, err)
		}
	}
}

func TestRunPickDataRows(t *testing.T) {
	clearAgentEnv(t)
	server := echoServer(t)
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "row", Method: "GET", URL: server.URL + "/u/{{uid}}"})
	data := filepath.Join(t.TempDir(), "rows.csv")
	if err := os.WriteFile(data, []byte("uid\na\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := runGurl(t, db, env.NewMemoryStore(), "row", "--data", data, "--json", "--pick", "$.path")
	if err != nil {
		t.Fatalf("run --data --pick: %v\nstderr: %s", err, stderr)
	}
	lines := decodeLines(t, stdout)
	if len(lines) != 2 {
		t.Fatalf("want 2 rows: %s", stdout)
	}
	for i, want := range []string{"/u/a", "/u/b"} {
		picked, _ := lines[i]["picked"].(map[string]any)
		if picked["$.path"] != want || lines[i]["body"] != nil {
			t.Errorf("row %d = %v", i+1, lines[i])
		}
	}
}
