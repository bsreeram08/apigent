package tui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bsreeram08/apigent/pkg/types"
)

func TestSendUsesSavedOrConfigTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	tests := []struct {
		name, saved, config, want string
	}{
		{"saved", "100ms", "", "timed out after 100ms"},
		{"saved beats config", "100ms", "200ms", "timed out after 100ms"},
		{"config", "", "200ms", "timed out after 200ms"},
		{"saved 0s means the default", "0s", "200ms", "timed out after 200ms"},
		{"malformed saved", "soon", "", "invalid timeout format 'soon'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &types.Config{}
			config.General.Timeout = tt.config
			app := NewApp(&MockDB{}, nil, config)
			app.Update(BuilderRequestSelectedMsg{Request: &types.SavedRequest{Name: "r", Method: "GET", URL: srv.URL, Timeout: tt.saved}})
			_, cmd := app.Update(RequestSendRequestedMsg{})
			if cmd == nil {
				t.Fatal("nothing was sent")
			}
			sent, ok := cmd().(RequestSentMsg)
			if !ok || sent.Error == nil || !strings.Contains(sent.Error.Error(), tt.want) {
				t.Fatalf("want error %q, got %+v", tt.want, sent)
			}
		})
	}
}
