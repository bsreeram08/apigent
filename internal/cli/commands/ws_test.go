package commands

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/urfave/cli/v3"
)

// wsEcho echoes messages; "binary" gets bytes that are not UTF-8.
func wsEcho(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if string(data) == "binary" {
			kind, data = websocket.BinaryMessage, []byte{0xff, 0x00}
		}
		if conn.WriteMessage(kind, data) != nil {
			return
		}
	}
}

// runProtocol runs apigent with only cmd and returns its stdout.
func runProtocol(t *testing.T, cmd *cli.Command, args ...string) (string, error) {
	t.Helper()
	app := &cli.Command{
		Name: "apigent", Flags: GlobalFlags(), Commands: []*cli.Command{cmd},
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
	}
	var err error
	out := captureStdout(t, func() { err = app.Run(context.Background(), append([]string{"apigent"}, args...)) })
	return out, err
}

// writeServerCA saves the certificate of srv as a CA file.
func writeServerCA(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// tlsListener listens on localhost with the certificate of srv.
func tlsListener(t *testing.T, srv *httptest.Server) net.Listener {
	t.Helper()
	l, err := tls.Listen("tcp", "127.0.0.1:0", srv.TLS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func TestWSOneShotJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(wsEcho))
	defer srv.Close()
	url := "ws" + srv.URL[4:]
	for send, want := range map[string]string{
		"hi":                          `{"ok":true,"type":"text","body":"hi"}`,
		`{"id":12345678901234567890}`: `{"ok":true,"type":"text","body":{"id":12345678901234567890}}`,
		"binary":                      `{"ok":true,"type":"binary","body_base64":"/wA="}`,
	} {
		for _, args := range [][]string{{"--agent", "ws", url, "--send", send}, {"ws", "--json", "--send", send, url}} {
			out, err := runProtocol(t, WSCommand(), args...)
			if err != nil || strings.TrimSpace(out) != want {
				t.Errorf("%q: got %q, %v; want %s", args, out, err, want)
			}
		}
	}
	if out, err := runProtocol(t, WSCommand(), "ws", url, "--send", "plain"); err != nil || out != "plain\n" {
		t.Errorf("text output = %q, %v", out, err)
	}
}

func TestWSErrorsAreJSONInAgentMode(t *testing.T) {
	for _, args := range [][]string{{"--agent", "ws"}, {"--agent", "ws", "ws://127.0.0.1:1", "--send", "x"}} {
		out, err := runProtocol(t, WSCommand(), args...)
		var got jsonError
		if err == nil || json.Unmarshal([]byte(out), &got) != nil || got.OK || got.Error == "" {
			t.Errorf("%q: want a JSON error, got %q, %v", args, out, err)
		}
	}
}

func TestWSTLSFlags(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(wsEcho))
	defer srv.Close()
	url := "wss" + srv.URL[5:]
	ca := writeServerCA(t, srv)
	for _, c := range []struct {
		name  string
		flags []string
		fails string
	}{
		{"none", nil, "certificate"},
		{"insecure", []string{"-k"}, ""},
		{"cacert", []string{"--cacert", ca}, ""},
		{"wrong server name", []string{"--cacert", ca, "--server-name", "other.test"}, "other.test"},
		{"cert without key", []string{"--cert", ca}, "--key"},
		{"missing cacert", []string{"--cacert", ca + ".nope"}, "CA file"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := runProtocol(t, WSCommand(), append([]string{"ws", url, "--send", "hi"}, c.flags...)...)
			if c.fails == "" {
				if err != nil || out != "hi\n" {
					t.Errorf("got %q, %v", out, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Errorf("want an error with %q, got %v", c.fails, err)
			}
		})
	}
}
