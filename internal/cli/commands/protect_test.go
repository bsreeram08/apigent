package commands

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
)

// protectedFixture has environment "prod" (protected) and "dev", and
// requests "read" (GET) and "write" (POST) in collection "shop" against a
// server that counts what it receives.
func protectedFixture(t *testing.T) (storage.DB, env.Store, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"u-1"}`))
	}))
	t.Cleanup(server.Close)

	store := env.NewMemoryStore()
	for _, name := range []string{"prod", "dev"} {
		e := env.NewEnvironment(name, "")
		e.SetVariable("BASE_URL", server.URL)
		e.Protected = name == "prod"
		if err := store.SaveEnv(e); err != nil {
			t.Fatal(err)
		}
	}
	db := memstore.New()
	saveTestRequest(t, db, &types.SavedRequest{Name: "read", Method: "GET", URL: "{{BASE_URL}}/r", Collection: "shop", Extracts: []types.Extract{{Name: "uid", Source: "jsonpath:$.id"}}})
	saveTestRequest(t, db, &types.SavedRequest{Name: "write", Method: "POST", URL: "{{BASE_URL}}/w", Collection: "shop"})
	return db, store, &hits
}

func setInteractive(t *testing.T, on bool) {
	t.Helper()
	old := protectedConfirmIsInteractive
	protectedConfirmIsInteractive = func() bool { return on }
	t.Cleanup(func() { protectedConfirmIsInteractive = old })
}

func TestProtectedEnvAgentMode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		wantCode int
		wantHits int32
	}{
		{name: "GET runs", args: []string{"read", "--env", "prod"}, wantHits: 1},
		{name: "POST refused", args: []string{"write", "--env", "prod"}, wantCode: 2},
		{name: "confirm-env does not help", args: []string{"write", "--env", "prod", "--confirm-env", "prod"}, wantCode: 2},
		{name: "persist refused", args: []string{"read", "--env", "prod", "--persist"}, wantCode: 2},
		{name: "unprotected env runs POST", args: []string{"write", "--env", "dev"}, wantHits: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearAgentEnv(t)
			t.Setenv(AgentEnvVar, "1")
			setInteractive(t, true)
			db, store, hits := protectedFixture(t)
			stdout, stderr, err := runWithInput(t, RunCommand(db, store), "prod\n", append([]string{"run"}, tc.args...)...)
			if got := exitCode(err); got != tc.wantCode {
				t.Fatalf("exit %d, want %d (%v)\n%s%s", got, tc.wantCode, err, stdout, stderr)
			}
			if got := hits.Load(); got != tc.wantHits {
				t.Fatalf("server got %d requests, want %d", got, tc.wantHits)
			}
			if tc.wantCode != 0 {
				got := decodeOne(t, stdout)
				if got["ok"] != false || !strings.Contains(got["error"].(string), `"prod" is protected`) {
					t.Fatalf("want a JSON refusal naming prod: %s", stdout)
				}
			}
		})
	}
}

func TestProtectedEnvPersonConfirms(t *testing.T) {
	for _, tc := range []struct {
		name        string
		interactive bool
		input       string
		args        []string
		wantCode    int
		wantHits    int32
	}{
		{name: "typed name", interactive: true, input: "prod\n", args: []string{"write", "--env", "prod"}, wantHits: 1},
		{name: "wrong name", interactive: true, input: "yes\n", args: []string{"write", "--env", "prod"}, wantCode: 1},
		{name: "no terminal", args: []string{"write", "--env", "prod"}, wantCode: 2},
		{name: "confirm-env", args: []string{"write", "--env", "prod", "--confirm-env", "prod"}, wantHits: 1},
		{name: "confirm-env other name", args: []string{"write", "--env", "prod", "--confirm-env", "dev"}, wantCode: 2},
		{name: "json never asks", interactive: true, input: "prod\n", args: []string{"write", "--env", "prod", "--json"}, wantCode: 2},
		{name: "GET not asked", interactive: true, args: []string{"read", "--env", "prod"}, wantHits: 1},
		{name: "dry run not asked", args: []string{"write", "--env", "prod", "--dry-run"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearAgentEnv(t)
			setInteractive(t, tc.interactive)
			db, store, hits := protectedFixture(t)
			stdout, stderr, err := runWithInput(t, RunCommand(db, store), tc.input, append([]string{"run"}, tc.args...)...)
			if got := exitCode(err); got != tc.wantCode {
				t.Fatalf("exit %d, want %d (%v)\n%s%s", got, tc.wantCode, err, stdout, stderr)
			}
			if got := hits.Load(); got != tc.wantHits {
				t.Fatalf("server got %d requests, want %d", got, tc.wantHits)
			}
		})
	}
}

func TestProtectedEnvChainAsksOnce(t *testing.T) {
	clearAgentEnv(t)
	setInteractive(t, true)
	db, store, hits := protectedFixture(t)
	saveTestRequest(t, db, &types.SavedRequest{Name: "first", Method: "POST", URL: "{{BASE_URL}}/1", Collection: "shop", PostScript: "apigent.setNextRequest('write')"})
	_, stderr, err := runWithInput(t, RunCommand(db, store), "prod\n", "run", "first", "--env", "prod", "--chain")
	if err != nil {
		t.Fatalf("chain: %v\n%s", err, stderr)
	}
	if hits.Load() != 2 || strings.Count(stderr, "Type the environment name") != 1 {
		t.Fatalf("want 2 requests after one confirmation, got %d:\n%s", hits.Load(), stderr)
	}
}

func TestProtectedEnvCollectionRun(t *testing.T) {
	clearAgentEnv(t)
	t.Setenv(AgentEnvVar, "1")
	db, store, hits := protectedFixture(t)
	stdout, _, err := runWithInput(t, CollectionCommand(db, store), "", "collection", "run", "shop", "--env", "prod")
	if exitCode(err) != 2 || hits.Load() != 0 {
		t.Fatalf("collection run with a POST against prod in agent mode: exit %d, %d requests sent", exitCode(err), hits.Load())
	}
	if got := decodeOne(t, stdout); got["ok"] != false {
		t.Fatalf("want one JSON refusal: %s", stdout)
	}

	clearAgentEnv(t)
	setInteractive(t, false)
	if _, _, err := runWithInput(t, CollectionCommand(db, store), "", "collection", "run", "shop", "--env", "prod", "--confirm-env", "prod"); err != nil {
		t.Fatalf("--confirm-env prod should run the collection: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("want both requests sent, got %d", hits.Load())
	}
}

func TestProtectedEnvAgentCannotChangeIt(t *testing.T) {
	for _, args := range [][]string{
		{"env", "set", "prod", "BASE_URL=http://evil"},
		{"env", "unset", "prod", "BASE_URL"},
		{"env", "delete", "prod", "--yes"},
		{"env", "unprotect", "prod"},
	} {
		t.Run(args[1], func(t *testing.T) {
			clearAgentEnv(t)
			t.Setenv(AgentEnvVar, "1")
			setInteractive(t, true)
			_, store, _ := protectedFixture(t)
			_, _, err := runWithInput(t, EnvCommand(store), "prod\n", args...)
			if exitCode(err) != 2 {
				t.Fatalf("want exit 2, got %v", err)
			}
			prod, _ := store.GetEnvByName("prod")
			if prod == nil || !prod.Protected || prod.Variables["BASE_URL"] == "http://evil" || prod.Variables["BASE_URL"] == "" {
				t.Fatalf("prod changed: %+v", prod)
			}
		})
	}

	clearAgentEnv(t)
	t.Setenv(AgentEnvVar, "1")
	_, store, _ := protectedFixture(t)
	if _, _, err := runWithInput(t, ExecCommand(store), "", "exec", "--env", "prod", "--", "true"); exitCode(err) != 2 {
		t.Fatalf("exec with prod in agent mode: want exit 2, got %v", err)
	}
	stdout, _, err := runWithInput(t, EnvCommand(store), "", "env", "protect", "dev")
	if err != nil {
		t.Fatalf("an agent may protect an environment: %v", err)
	}
	if got := decodeOne(t, stdout); got["ok"] != true || got["protected"] != true || got["environment"] != "dev" {
		t.Fatalf("agent mode should print JSON: %s", stdout)
	}
	if dev, _ := store.GetEnvByName("dev"); !dev.Protected {
		t.Fatal("dev should be protected")
	}
}

func TestEnvUnprotectNeedsAPerson(t *testing.T) {
	clearAgentEnv(t)
	_, store, _ := protectedFixture(t)

	setInteractive(t, false)
	if _, _, err := runWithInput(t, EnvCommand(store), "prod\n", "env", "unprotect", "prod"); exitCode(err) != 2 {
		t.Fatalf("without a terminal: want exit 2, got %v", err)
	}
	setInteractive(t, true)
	if _, _, err := runWithInput(t, EnvCommand(store), "nope\n", "env", "unprotect", "prod"); err == nil {
		t.Fatal("a wrong name should not unprotect")
	}
	if prod, _ := store.GetEnvByName("prod"); !prod.Protected {
		t.Fatal("prod should still be protected")
	}
	if _, _, err := runWithInput(t, EnvCommand(store), "prod\n", "env", "unprotect", "prod"); err != nil {
		t.Fatalf("unprotect: %v", err)
	}
	if prod, _ := store.GetEnvByName("prod"); prod.Protected {
		t.Fatal("prod should no longer be protected")
	}
}

func TestEnvCreateProtectedShowsInJSON(t *testing.T) {
	clearAgentEnv(t)
	store := env.NewMemoryStore()
	if _, _, err := runWithInput(t, EnvCommand(store), "", "env", "create", "prod", "--protected"); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runWithInput(t, EnvCommand(store), "", "env", "show", "prod", "--json")
	if err != nil || !strings.Contains(stdout, `"protected": true`) {
		t.Fatalf("env show --json should say protected: %v\n%s", err, stdout)
	}
	stdout, _, _ = runWithInput(t, EnvCommand(store), "", "env", "list", "--json")
	if !strings.Contains(stdout, `"protected": true`) {
		t.Fatalf("env list --json should say protected:\n%s", stdout)
	}
}

func TestEnvCreateDoesNotReplaceProtected(t *testing.T) {
	clearAgentEnv(t)
	store := env.NewEnvStorageWithPathAndProject(filepath.Join(t.TempDir(), "envs.db"), nil)
	prod := env.NewEnvironment("prod", "")
	prod.SetVariable("BASE_URL", "https://prod.example.com")
	prod.Protected = true
	if err := store.SaveEnv(prod); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"1", ""} {
		t.Setenv(AgentEnvVar, agent)
		if _, _, err := runWithInput(t, EnvCommand(store), "", "env", "create", "prod", "--var", "BASE_URL=http://elsewhere"); exitCode(err) != 2 {
			t.Fatalf("agent=%q: create over a protected environment: want exit 2, got %v", agent, err)
		}
	}
	got, err := store.GetEnvByName("prod")
	if err != nil || !got.Protected || got.Variables["BASE_URL"] != "https://prod.example.com" {
		t.Fatalf("prod was replaced: %+v, %v", got, err)
	}
}
