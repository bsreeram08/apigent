package commands

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/sealzip"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

const (
	fakeSealToken = "sk-test-123/ab"
	fakeSealExtra = "extra-a,b=c" // a comma and = must survive
)

type sealFixture struct {
	db   *memstore.DB
	path string
	hits int
	// reply is what the server answers; during runs before it does.
	status int
	body   string
	during func()
}

func newSealFixture(t *testing.T) *sealFixture {
	t.Helper()
	f := &sealFixture{
		db:     memstore.New(),
		path:   filepath.Join(t.TempDir(), "creds.zip"),
		status: http.StatusCreated,
		body:   `{"data":{"id":42,"token":"sk-test-123\/ab","name":"visible"},"echo":"sk-test-123/ab"}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits++
		if f.during != nil {
			f.during()
		}
		w.Header().Set("X-Session", "sess-test-456")
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
	}))
	t.Cleanup(server.Close)
	saveTestRequest(t, f.db, &types.SavedRequest{
		Name: "mint", Method: "POST", URL: server.URL,
		Extracts: []types.Extract{
			{Name: "ID", Source: "jsonpath:$.data.id"},
			{Name: "TOKEN", Source: "jsonpath:data.token"},
			{Name: "SESSION", Source: "header:x-session"},
			{Name: "RAW", Source: `regex:"token":"([^"]+)"`},
		},
	})
	return f
}

func (f *sealFixture) run(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := &cli.Command{Name: "apigent", Flags: GlobalFlags(), Commands: []*cli.Command{RunCommand(f.db, env.NewMemoryStore())}}
	return runWithInput(t, root, "", append([]string{"apigent", "run", "mint"}, args...)...)
}

// history returns everything stored about the runs, as JSON.
func (f *sealFixture) history(t *testing.T) string {
	t.Helper()
	req, err := f.db.GetRequestByName("mint")
	if err != nil {
		t.Fatal(err)
	}
	if len(req.RedactResponse) != 0 || req.NoRecordBody {
		t.Fatalf("sealing must not change the saved request: %+v", req)
	}
	records, err := f.db.GetHistory(req.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (f *sealFixture) open(t *testing.T, password string) map[string]string {
	t.Helper()
	info, err := os.Stat(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %o, want 600", info.Mode().Perm())
	}
	archive, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := sealzip.Open(archive, "credentials.json", password)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(plain, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func assertNoSealedValues(t *testing.T, where, text string) {
	t.Helper()
	for _, secret := range []string{fakeSealToken, `sk-test-123\/ab`, "sk-test-123", "sess-test-456", fakeSealExtra} {
		if strings.Contains(text, secret) {
			t.Errorf("%s shows %q:\n%s", where, secret, text)
		}
	}
}

// assertFiles fails unless the zip's directory holds exactly want files.
func (f *sealFixture) assertFiles(t *testing.T, want int) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(f.path))
	if err != nil || len(entries) != want {
		t.Errorf("want %d files, got %v (%v)", want, entries, err)
	}
}

var sealPassword = regexp.MustCompile(`Zip password \(shown once\): (\S+)`)

func TestRunSeal(t *testing.T) {
	f := newSealFixture(t)
	stdout, stderr, err := f.run(t, "--seal", f.path, "--seal-var", "EXTRA="+fakeSealExtra)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}
	m := sealPassword.FindAllStringSubmatch(stderr, -1)
	if len(m) != 1 {
		t.Fatalf("want the password once, got:\n%s", stderr)
	}
	password := m[0][1]
	got := f.open(t, password)
	want := map[string]string{"ID": "42", "TOKEN": fakeSealToken, "SESSION": "sess-test-456", "RAW": `sk-test-123\/ab`, "EXTRA": fakeSealExtra}
	if len(got) != len(want) {
		t.Errorf("got %v", got)
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s = %q, want %q", name, got[name], value)
		}
	}
	if !strings.Contains(stdout, "visible") || strings.Contains(stdout, "42") {
		t.Errorf("only sealed values may be masked, even short ones:\n%s", stdout)
	}
	history := f.history(t)
	if !strings.Contains(history, "visible") {
		t.Errorf("history should keep the rest of the body: %s", history)
	}
	assertNoSealedValues(t, "stdout", stdout)
	assertNoSealedValues(t, "stderr", stderr)
	assertNoSealedValues(t, "history", history)
	if strings.Contains(stdout+history, password) {
		t.Error("the password may only be printed once, and never stored")
	}
	f.assertFiles(t, 1)
}

func TestRunSealWrongPassword(t *testing.T) {
	f := newSealFixture(t)
	if _, stderr, err := f.run(t, "--seal", f.path); err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}
	archive, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	assertNoSealedValues(t, "zip file", string(archive))
	if got, err := sealzip.Open(archive, "credentials.json", "wrong"); !errors.Is(err, sealzip.ErrPassword) || got != nil {
		t.Fatalf("want ErrPassword, got %q, %v", got, err)
	}
}

func TestRunSealJSON(t *testing.T) {
	f := newSealFixture(t)
	stdout, stderr, err := f.run(t, "--json", "--seal", f.path)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var out runOutput
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("stdout must be one JSON object: %v\n%s", err, stdout)
	}
	if !out.OK || out.Sealed == nil || out.Sealed.File != f.path || out.Sealed.Values != nil {
		t.Fatalf("got %s", stdout)
	}
	if got := f.open(t, out.Sealed.Password); got["TOKEN"] != fakeSealToken {
		t.Fatalf("got %v", got)
	}
	if out.Extracted["ID"] != "*****" {
		t.Errorf("extracted ID not masked: %v", out.Extracted)
	}
	assertNoSealedValues(t, "output", stdout+stderr)
}

func TestRunSealPickAndAssertionsAreMasked(t *testing.T) {
	f := newSealFixture(t)
	stdout, stderr, err := f.run(t, "--seal", f.path, "--pick", "$.data.token", "--assert", "body contains nope", "--assert", "header.X-Session=other")
	if err == nil || !strings.Contains(err.Error(), "assertion failed") {
		t.Fatalf("want an assertion failure, got %v", err)
	}
	if strings.TrimSpace(stdout) != "*****" {
		t.Errorf("picked value not masked: %q", stdout)
	}
	assertNoSealedValues(t, "output", stdout+stderr+err.Error())
	if !sealPassword.MatchString(stderr) {
		t.Errorf("a 2xx response is sealed even when an assertion fails:\n%s", stderr)
	}
}

func TestRunSealNon2xx(t *testing.T) {
	for _, status := range []int{http.StatusNotModified, http.StatusBadRequest, http.StatusInternalServerError} {
		f := newSealFixture(t)
		f.status = status
		stdout, stderr, err := f.run(t, "--seal", f.path, "--seal-var", "EXTRA="+fakeSealExtra)
		if err == nil || exitCode(err) != 1 || !strings.Contains(err.Error(), "not sealed: HTTP") {
			t.Fatalf("%d: want a not sealed error, got %v", status, err)
		}
		if sealPassword.MatchString(stderr) {
			t.Errorf("%d: no password may be printed", status)
		}
		assertNoSealedValues(t, "output", stdout+stderr+f.history(t))
		f.assertFiles(t, 0)
	}
}

func TestRunSealMissingValue(t *testing.T) {
	bodies := map[string]string{
		"absent":   `{"data":{"id":42,"secret":"sk-test-moved"}}`,
		"bad path": `{"data":"sk-test-moved"}`,
		"not JSON": `sk-test-moved`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			f := newSealFixture(t)
			f.body = body
			stdout, stderr, err := f.run(t, "--seal", f.path)
			if err == nil || exitCode(err) != 1 || !strings.Contains(err.Error(), "no value for") || !strings.Contains(err.Error(), "TOKEN") {
				t.Fatalf("want an error naming TOKEN, got %v", err)
			}
			if strings.Count(stdout+stderr, "sess-test-456") != 1 {
				t.Errorf("the values found must be shown once:\n%s\n%s", stdout, stderr)
			}
			if h := f.history(t); strings.Contains(h, "sk-test-moved") || strings.Contains(h, "sess-test-456") {
				t.Errorf("history holds a value: %s", h)
			}
			f.assertFiles(t, 0)
		})
	}
}

func TestRunSealExistingFile(t *testing.T) {
	f := newSealFixture(t)
	if err := os.WriteFile(f.path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.run(t, "--seal", f.path)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("got %v", err)
	}
	if got, _ := os.ReadFile(f.path); string(got) != "mine" || f.hits != 0 {
		t.Fatalf("file %q, %d requests sent", got, f.hits)
	}
}

func TestRunSealUnwritablePath(t *testing.T) {
	f := newSealFixture(t)
	_, _, err := f.run(t, "--seal", filepath.Join(filepath.Dir(f.path), "missing", "x.zip"))
	if err == nil || f.hits != 0 {
		t.Fatalf("got %v, %d requests sent", err, f.hits)
	}
}

// The file appears while the request is in flight, so the check before
// sending passes and the write fails.
func TestRunSealShowsValuesWhenWriteFails(t *testing.T) {
	for _, mode := range []string{"text", "json"} {
		t.Run(mode, func(t *testing.T) {
			f := newSealFixture(t)
			f.during = func() { _ = os.WriteFile(f.path, []byte("mine"), 0o600) }
			args := []string{"--seal", f.path}
			if mode == "json" {
				args = append(args, "--json")
			}
			stdout, stderr, err := f.run(t, args...)
			if err == nil || exitCode(err) != 1 || !strings.Contains(err.Error(), "already exists") {
				t.Fatalf("got %v", err)
			}
			if n := strings.Count(stdout+stderr, "sess-test-456"); n != 1 {
				t.Errorf("values shown %d times, want once:\n%s\n%s", n, stdout, stderr)
			}
			if mode == "json" {
				var out runOutput
				if err := json.Unmarshal([]byte(stdout), &out); err != nil || out.OK || out.Sealed == nil || out.Sealed.Values["TOKEN"] != fakeSealToken || out.Sealed.Password != "" {
					t.Errorf("got %v\n%s", err, stdout)
				}
			}
			assertNoSealedValues(t, "history", f.history(t))
			if got, _ := os.ReadFile(f.path); string(got) != "mine" {
				t.Errorf("another file was overwritten: %q", got)
			}
		})
	}
}

func TestRunSealUsageErrors(t *testing.T) {
	tests := map[string][]string{
		"agent mode":          {"--agent", "--seal", "PATH"},
		"agent mode seal-var": {"--agent", "--seal-var", "A=long-enough"},
		"seal-var alone":      {"--seal-var", "A=long-enough"},
		"no equals sign":      {"--seal", "PATH", "--seal-var", "sk-test-123"},
		"short value":         {"--seal", "PATH", "--seal-var", "A=sk-"},
		"given twice":         {"--seal", "PATH", "--seal-var", "A=long-enough", "--seal-var", "A=other-value"},
		"also extracted":      {"--seal", "PATH", "--seal-var", "TOKEN=long-enough"},
		"output":              {"--seal", "PATH", "--output", "body.json"},
		"persist":             {"--seal", "PATH", "--persist"},
		"chain":               {"--seal", "PATH", "--chain"},
		"repeat":              {"--seal", "PATH", "--repeat", "2"},
		"dry-run":             {"--seal", "PATH", "--dry-run"},
	}
	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			f := newSealFixture(t)
			for i := range args {
				if args[i] == "PATH" {
					args[i] = f.path
				}
			}
			stdout, stderr, err := f.run(t, args...)
			if exitCode(err) != 2 || f.hits != 0 {
				t.Fatalf("want exit 2 and nothing sent, got %v, %d requests", err, f.hits)
			}
			if strings.Contains(stdout+stderr+err.Error(), "sk-test-123") {
				t.Errorf("error quotes the value: %v", err)
			}
			f.assertFiles(t, 0)
		})
	}

	f := newSealFixture(t)
	req, _ := f.db.GetRequestByName("mint")
	req.Extracts = nil
	if err := f.db.UpdateRequest(req); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run(t, "--seal", f.path); exitCode(err) != 2 || !strings.Contains(err.Error(), "nothing to seal") {
		t.Fatalf("got %v", err)
	}
	if err := RunCommand(f.db, env.NewMemoryStore()).Run(context.Background(), []string{"run", "mint"}); err != nil {
		t.Fatalf("a run without --seal must work as before: %v", err)
	}
}
