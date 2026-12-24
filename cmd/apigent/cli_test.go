package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/pkg/types"
)

// runMainEnv makes the test binary run the CLI instead of the tests, for
// tests that need exit codes, signals or `mcp` starting itself.
const runMainEnv = "APIGENT_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// testCLI runs the CLI in child processes on its own data and config.
type testCLI struct {
	dir string
	env []string
}

func newTestCLI(t *testing.T) *testCLI {
	t.Helper()
	dir := t.TempDir()
	c := &testCLI{dir: dir}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "APIGENT_") && !strings.HasPrefix(kv, "GURL_") {
			c.env = append(c.env, kv)
		}
	}
	c.env = append(c.env,
		runMainEnv+"=1",
		"HOME="+dir,
		"APIGENT_DB_PATH="+filepath.Join(dir, "apigent.db"),
		"APIGENT_COOKIE_DB_PATH="+filepath.Join(dir, "cookies.db"),
		"APIGENT_PLUGIN_DIR="+filepath.Join(dir, "plugins"),
		"APIGENT_CONFIG_PATH="+filepath.Join(dir, "config.toml"),
	)
	return c
}

func (c *testCLI) writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(c.dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (c *testCLI) save(t *testing.T, reqs ...*types.SavedRequest) {
	t.Helper()
	db := storage.NewLMDBWithPath(filepath.Join(c.dir, "apigent.db"))
	if err := db.Open(); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, req := range reqs {
		if err := db.SaveRequest(req); err != nil {
			t.Fatal(err)
		}
	}
}

func (c *testCLI) command(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Env = c.env
	cmd.Dir = c.dir
	return cmd
}

func (c *testCLI) run(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := c.command(t, args...)
	var out, errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("%v: %v", args, err)
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

// slowServer answers after delay and counts requests.
func slowServer(t *testing.T, delay time.Duration) (url string, hits *atomic.Int32) {
	t.Helper()
	hits = new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-time.After(delay):
			_, _ = io.WriteString(w, `{"done":true}`)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, hits
}

func get(name, url, timeout string) *types.SavedRequest {
	return &types.SavedRequest{Name: name, Method: "GET", URL: url, Timeout: timeout, Collection: "col"}
}
