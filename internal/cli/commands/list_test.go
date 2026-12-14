package commands

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bsreeram08/apigent/internal/storage/memstore"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

func TestListCommand(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(*mockDB)
		args    []string
		wantErr bool
	}{
		{
			name: "lists all requests",
			setup: func(db *mockDB) {
				db.requests["id1"] = &types.SavedRequest{
					ID:   "id1",
					Name: "request1",
					URL:  "https://example.com",
				}
				db.names["request1"] = "id1"
				db.requests["id2"] = &types.SavedRequest{
					ID:   "id2",
					Name: "request2",
					URL:  "https://test.com",
				}
				db.names["request2"] = "id2"
			},
			args:    []string{},
			wantErr: false,
		},
		{
			name: "filters by collection",
			setup: func(db *mockDB) {
				db.requests["id1"] = &types.SavedRequest{
					ID:         "id1",
					Name:       "api_req",
					URL:        "https://api.example.com",
					Collection: "api",
				}
				db.names["api_req"] = "id1"
				db.requests["id2"] = &types.SavedRequest{
					ID:         "id2",
					Name:       "web_req",
					URL:        "https://web.example.com",
					Collection: "web",
				}
				db.names["web_req"] = "id2"
			},
			args:    []string{"--collection", "api"},
			wantErr: false,
		},
		{
			name: "filters by tag",
			setup: func(db *mockDB) {
				db.requests["id1"] = &types.SavedRequest{
					ID:   "id1",
					Name: "tagged_req",
					URL:  "https://tagged.example.com",
					Tags: []string{"important", "api"},
				}
				db.names["tagged_req"] = "id1"
			},
			args:    []string{"--tag", "important"},
			wantErr: false,
		},
		{
			name: "filters by pattern",
			setup: func(db *mockDB) {
				db.requests["id1"] = &types.SavedRequest{
					ID:   "id1",
					Name: "search_api",
					URL:  "https://api.example.com",
				}
				db.names["search_api"] = "id1"
				db.requests["id2"] = &types.SavedRequest{
					ID:   "id2",
					Name: "other_req",
					URL:  "https://other.com",
				}
				db.names["other_req"] = "id2"
			},
			args:    []string{"--pattern", "api"},
			wantErr: false,
		},
		{
			name: "outputs JSON",
			setup: func(db *mockDB) {
				db.requests["id1"] = &types.SavedRequest{
					ID:   "id1",
					Name: "json_req",
					URL:  "https://json.example.com",
				}
				db.names["json_req"] = "id1"
			},
			args:    []string{"--json"},
			wantErr: false,
		},
		{
			name: "applies limit",
			setup: func(db *mockDB) {
				for i := 0; i < 10; i++ {
					id := "id" + string(rune('0'+i))
					db.requests[id] = &types.SavedRequest{
						ID:   id,
						Name: "req" + string(rune('0'+i)),
						URL:  "https://example.com/" + string(rune('0'+i)),
					}
					db.names["req"+string(rune('0'+i))] = id
				}
			},
			args:    []string{"--limit", "5"},
			wantErr: false,
		},
		{
			name: "sorts by name",
			setup: func(db *mockDB) {
				db.requests["id1"] = &types.SavedRequest{
					ID:        "id1",
					Name:      "zebra",
					URL:       "https://zebra.com",
					UpdatedAt: 1000,
				}
				db.names["zebra"] = "id1"
				db.requests["id2"] = &types.SavedRequest{
					ID:        "id2",
					Name:      "alpha",
					URL:       "https://alpha.com",
					UpdatedAt: 2000,
				}
				db.names["alpha"] = "id2"
			},
			args:    []string{"--sort", "name"},
			wantErr: false,
		},
		{
			name:    "empty list shows no saved requests message",
			setup:   func(db *mockDB) {},
			args:    []string{},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newMockDB()
			if tt.setup != nil {
				tt.setup(db)
			}

			cmd := ListCommand(db)

			fullArgs := append([]string{"list"}, tt.args...)

			err := cmd.Run(context.Background(), fullArgs)

			if tt.wantErr && err == nil {
				t.Error("expected error but got nil")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestListCommandJSONMasksLiteralSecrets(t *testing.T) {
	db := newMockDB()
	db.requests["id1"] = &types.SavedRequest{
		ID:      "id1",
		Name:    "charge",
		URL:     "https://api.example.com",
		Headers: []types.Header{{Key: "Authorization", Value: "Bearer sk_live_123"}, {Key: "X-Key", Value: "{{API_KEY}}"}},
	}
	db.names["charge"] = "id1"

	output := captureStdout(t, func() {
		if err := ListCommand(db).Run(context.Background(), []string{"list", "--json"}); err != nil {
			t.Fatal(err)
		}
	})
	if strings.Contains(output, "sk_live_123") || !strings.Contains(output, "{{API_KEY}}") {
		t.Fatalf("expected literal secret masked and template kept, got:\n%s", output)
	}

	output = captureStdout(t, func() {
		if err := ListCommand(db).Run(context.Background(), []string{"list", "--json", "--reveal"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(output, "sk_live_123") {
		t.Fatalf("expected --reveal to show secret, got:\n%s", output)
	}
}

func nestedFolderDB(t *testing.T) *memstore.DB {
	t.Helper()
	db := memstore.New()
	for i, r := range []types.SavedRequest{
		{Name: "root request", Method: "GET"},
		{Name: "top folder request", Folder: "TMS", Method: "GET"},
		{Name: "publish wifi", Folder: "TMS/V2/Actions", Method: "POST", Collection: "TMS"},
		{Name: "ota surftouch ca", Folder: "TMS/V2/Actions/OTA/surftouch", Method: "POST", Collection: "TMS"},
		{Name: "amex PROD retake order", Folder: "online/amex", Method: "POST", Collection: "online"},
	} {
		r := r
		r.ID = string(rune('a' + i))
		r.URL = "https://example.com"
		if err := db.SaveRequest(&r); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestListTableShowsRequestsInNestedFolders(t *testing.T) {
	db := nestedFolderDB(t)
	out := captureStdout(t, func() {
		if err := ListCommand(db).Run(context.Background(), []string{"list"}); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{"root request", "top folder request", "publish wifi", "ota surftouch ca", "amex PROD retake order", "surftouch/", "5 requests"} {
		if !strings.Contains(out, want) {
			t.Errorf("list output missing %q:\n%s", want, out)
		}
	}
}

func TestListTableOmitsFoldersWithoutMatches(t *testing.T) {
	db := nestedFolderDB(t)
	out := captureStdout(t, func() {
		if err := ListCommand(db).Run(context.Background(), []string{"list", "-p", "AMEX prod"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "amex PROD retake order") || !strings.Contains(out, "1 requests") {
		t.Fatalf("expected the amex request, got:\n%s", out)
	}
	for _, unwanted := range []string{"TMS/", "Actions/", "publish wifi"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("filtered list should not show %q:\n%s", unwanted, out)
		}
	}
}

func TestListFormatListPrintsOneRequestPerLine(t *testing.T) {
	db := nestedFolderDB(t)
	out := captureStdout(t, func() {
		if err := ListCommand(db).Run(context.Background(), []string{"list", "-f", "list", "-c", "TMS", "-s", "name"}); err != nil {
			t.Fatal(err)
		}
	})
	want := "ota surftouch ca\tPOST\tTMS\npublish wifi\tPOST\tTMS\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestListRejectsUnknownFormat(t *testing.T) {
	cmd := ListCommand(memstore.New())
	cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {} // keep cli.Exit from exiting the test
	err := cmd.Run(context.Background(), []string{"list", "-f", "csv"})
	var exitErr cli.ExitCoder
	if err == nil || !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("expected usage error with exit code 2, got %v", err)
	}
}
