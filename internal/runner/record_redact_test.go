package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bsreeram08/apigent/internal/client"
	"github.com/bsreeram08/apigent/internal/resolve"
	"github.com/bsreeram08/apigent/pkg/types"
)

func TestRecordMasksEchoedCopiesOfRedactedValues(t *testing.T) {
	a := Attempt{
		Saved: &types.SavedRequest{Name: "login", RedactResponse: []string{"header:X-Session", "jsonpath:$.password"}},
		Response: &client.Response{
			StatusCode: 200,
			Headers:    map[string][]string{"X-Session": {"sess-abc-123"}, "X-Echo": {"pw=pw-one-time"}},
			Body:       []byte(`{"password":"pw-one-time","session":"sess-abc-123"}`),
		},
	}
	rec := a.Record()
	raw, _ := json.Marshal(rec)
	for _, secret := range []string{"sess-abc-123", "pw-one-time"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("record holds %q: %s", secret, raw)
		}
	}
}

func TestRecordMasksOriginalAskValueAfterRuntimeOverwrite(t *testing.T) {
	scopes := resolve.Scopes{
		CLI:     map[string]string{"TOK": "typed-tok-111"},
		Runtime: map[string]resolve.Var{"TOK": {Value: "new-tok-222", Origin: resolve.OriginCLI}},
		Ask:     map[string]bool{"TOK": true},
	}
	sent := resolve.Vars(resolve.Scopes{CLI: scopes.CLI, Ask: scopes.Ask})
	a := Attempt{
		Saved:    &types.SavedRequest{Name: "r", Ask: []string{"TOK"}},
		Vars:     sent,
		Scopes:   scopes,
		Updates:  map[string]string{"TOK": "new-tok-222"},
		Response: &client.Response{StatusCode: 200, Body: []byte(`{"echo":"typed-tok-111","tok":"new-tok-222"}`)},
	}
	raw, _ := json.Marshal(a.Record())
	for _, secret := range []string{"typed-tok-111", "new-tok-222"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("record holds %q: %s", secret, raw)
		}
	}
}
