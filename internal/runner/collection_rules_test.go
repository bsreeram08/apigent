package runner

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bsreeram08/apigent/internal/env"
	"github.com/bsreeram08/apigent/internal/resolve"
	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
)

const lockedRuleToken = "tok-test-locked-42"

// lockedCollectionDB serves collection "pay" as locked (its secrets cannot
// be decrypted); raw, when set, is what reading it as stored returns.
type lockedCollectionDB struct {
	storage.DB
	raw *types.Collection
}

func (db lockedCollectionDB) GetCollectionByName(name string) (*types.Collection, error) {
	return nil, &storage.CollectionLockedError{Name: name}
}

func (db lockedCollectionDB) GetRawCollectionByName(name string) (*types.Collection, error) {
	if db.raw == nil {
		return nil, errors.New("collection file unreadable")
	}
	return db.raw, nil
}

func TestCollectionRulesApplyWhenCollectionIsLocked(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"token":"` + lockedRuleToken + `"}`))
	}))
	defer server.Close()
	req := &types.SavedRequest{ID: "r1", Name: "login", Method: "GET", URL: server.URL, Collection: "pay"}

	raw := types.NewCollection("pay")
	raw.RedactResponse = []string{"jsonpath:$.token"}
	db := lockedCollectionDB{DB: memstore.New(), raw: raw}
	execution := NewRunner(db, env.NewMemoryStore()).RunSavedRequestInScopes(context.Background(), req, resolve.Scopes{})
	rec := execution.Record("")
	if rec == nil || strings.Contains(rec.Response, lockedRuleToken) {
		t.Fatalf("the locked collection's rule should still mask the record: %+v", rec)
	}

	db.raw = nil
	execution = NewRunner(db, env.NewMemoryStore()).RunSavedRequestInScopes(context.Background(), req, resolve.Scopes{})
	if !strings.Contains(execution.Result.Error, "redact rules") || hits.Load() != 1 {
		t.Fatalf("unreadable rules must stop the run before sending: error %q, %d sent", execution.Result.Error, hits.Load())
	}
}
