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

const collectionRedactToken = "tok-test-9f8e7d"

// redactFixture has collection "pay" with requests "login" and "refresh",
// both answering a token in the body and a cookie header.
func redactFixture(t *testing.T) storage.DB {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "sid="+collectionRedactToken)
		_, _ = w.Write([]byte(`{"token":"` + collectionRedactToken + `","user":"u-1"}`))
	}))
	t.Cleanup(server.Close)
	db := memstore.New()
	if err := db.SaveCollection(types.NewCollection("pay")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"login", "refresh"} {
		saveTestRequest(t, db, &types.SavedRequest{Name: name, Method: "GET", URL: server.URL + "/" + name, Collection: "pay"})
	}
	return db
}

func TestCollectionRedactMasksEveryRequest(t *testing.T) {
	clearAgentEnv(t)
	db := redactFixture(t)
	if _, stderr, err := runWithInput(t, CollectionCommand(db, env.NewMemoryStore()), "", "collection", "redact", "pay", "jsonpath:$.token", "header:Set-Cookie"); err != nil {
		t.Fatalf("collection redact: %v\n%s", err, stderr)
	}

	for _, name := range []string{"login", "refresh"} {
		if _, stderr, err := runGurl(t, db, env.NewMemoryStore(), name); err != nil {
			t.Fatalf("run %s: %v\n%s", name, err, stderr)
		}
	}
	var history []*types.ExecutionHistory
	for _, name := range []string{"login", "refresh"} {
		req, _ := db.GetRequestByName(name)
		recs, err := db.GetHistory(req.ID, 0)
		if err != nil || len(recs) != 1 {
			t.Fatalf("%s: want 1 record, got %d (%v)", name, len(recs), err)
		}
		history = append(history, recs...)
	}
	for _, rec := range history {
		if strings.Contains(rec.Response, collectionRedactToken) || strings.Contains(strings.Join(rec.ResponseHeaders["Set-Cookie"], ""), collectionRedactToken) {
			t.Fatalf("%s: record keeps the token: %s %v", rec.RequestName, rec.Response, rec.ResponseHeaders)
		}
		if !strings.Contains(rec.Response, `"user":"u-1"`) {
			t.Fatalf("%s: other values should stay: %s", rec.RequestName, rec.Response)
		}
	}

	t.Setenv(AgentEnvVar, "1")
	stdout, _, err := runGurl(t, db, env.NewMemoryStore(), "refresh")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout, collectionRedactToken) {
		t.Fatalf("agent-mode output keeps the token:\n%s", stdout)
	}
}

func TestCollectionRedactListRemoveAndRefusals(t *testing.T) {
	clearAgentEnv(t)
	db := redactFixture(t)
	if _, _, err := runWithInput(t, CollectionCommand(db, env.NewMemoryStore()), "", "collection", "redact", "pay", "token"); exitCode(err) != 2 {
		t.Fatalf("an invalid rule should be a usage error, got %v", err)
	}
	if _, _, err := runWithInput(t, CollectionCommand(db, env.NewMemoryStore()), "", "collection", "redact", "pay", "jsonpath:$.token", "header:Set-Cookie"); err != nil {
		t.Fatal(err)
	}

	t.Setenv(AgentEnvVar, "1")
	stdout, _, err := runWithInput(t, CollectionCommand(db, env.NewMemoryStore()), "", "collection", "redact", "pay", "--remove", "jsonpath:$.token")
	if exitCode(err) != 2 || decodeOne(t, stdout)["ok"] != false {
		t.Fatalf("agent mode must not remove rules: %v\n%s", err, stdout)
	}
	stdout, _, err = runWithInput(t, CollectionCommand(db, env.NewMemoryStore()), "", "collection", "redact", "pay")
	if err != nil || !strings.Contains(stdout, `"jsonpath:$.token"`) {
		t.Fatalf("listing in agent mode: %v\n%s", err, stdout)
	}
	stdout, _, _ = runWithInput(t, CollectionCommand(db, env.NewMemoryStore()), "", "collection", "show", "pay")
	if !strings.Contains(stdout, `"redact"`) {
		t.Fatalf("collection show --json should list the rules:\n%s", stdout)
	}

	clearAgentEnv(t)
	if _, _, err := runWithInput(t, CollectionCommand(db, env.NewMemoryStore()), "", "collection", "redact", "pay", "--remove", "jsonpath:$.token"); err != nil {
		t.Fatal(err)
	}
	collection, _ := db.GetCollectionByName("pay")
	if len(collection.RedactResponse) != 1 || collection.RedactResponse[0] != "header:Set-Cookie" {
		t.Fatalf("rules = %v", collection.RedactResponse)
	}
}
