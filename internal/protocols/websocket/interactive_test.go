package websocket

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func connected(t *testing.T, url string) *Client {
	t.Helper()
	c := NewClient()
	if err := c.Connect(context.Background(), url, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not finish within %s", what, d)
	}
}

func TestSendAndCloseWhileWaitingForAMessage(t *testing.T) {
	server := newTestServer()
	defer server.Close()
	c := connected(t, server.URL())

	got := make(chan string, 1)
	readEnd := make(chan error, 1)
	go func() {
		data, _, _ := c.Receive()
		got <- string(data)
		_, _, err := c.Receive()
		readEnd <- err
	}()
	time.Sleep(50 * time.Millisecond) // let the read start
	within(t, 2*time.Second, "SendText", func() {
		if err := c.SendText("hello"); err != nil {
			t.Error(err)
		}
	})
	if m := <-got; m != "hello" {
		t.Fatalf("got %q", m)
	}
	time.Sleep(50 * time.Millisecond)
	within(t, 2*time.Second, "Close", func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := <-readEnd; !IsClosed(err) {
		t.Errorf("the pending read should end with a close error, got %v", err)
	}
}

func TestInteractiveSendsEachLineAndPrintsRepliesBeforeClosing(t *testing.T) {
	server := newTestServer()
	defer server.Close()
	var out, errOut bytes.Buffer
	r := &InteractiveRunner{
		client: connected(t, server.URL()),
		stdin:  strings.NewReader("one\n{\"id\": 12345678901234567890}\r\nlast"),
		stdout: &out, stderr: &errOut,
	}
	within(t, 3*time.Second, "Run", func() {
		if err := r.Run(context.Background()); err != nil {
			t.Error(err)
		}
	})
	sent := []string{"one", `{"id": 12345678901234567890}`, "last"}
	if got := server.Messages(); strings.Join(got, "|") != strings.Join(sent, "|") {
		t.Errorf("server got %q, want %q", got, sent)
	}
	for _, m := range sent {
		if !strings.Contains(out.String(), "RECV: "+m+"\n") {
			t.Errorf("reply %q missing from output:\n%s", m, out.String())
		}
	}
}

func TestInteractiveEndsWhenTheServerCloses(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.WriteMessage(websocket.TextMessage, []byte("bye"))
		conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		conn.ReadMessage()
	}))
	defer srv.Close()
	stdin, w := io.Pipe() // never ends, like an idle terminal
	defer w.Close()
	var seen []string
	r := &InteractiveRunner{
		client: connected(t, "ws"+srv.URL[4:]), stdin: stdin, stdout: io.Discard, stderr: io.Discard,
		config: InteractiveConfig{OnMessage: func(data []byte, _ MessageType) error {
			seen = append(seen, string(data))
			return nil
		}},
	}
	within(t, 3*time.Second, "Run", func() {
		if err := r.Run(context.Background()); err != nil {
			t.Error(err)
		}
	})
	if len(seen) != 1 || seen[0] != "bye" {
		t.Errorf("messages = %q", seen)
	}
}

func TestInteractiveStopsWhenCancelled(t *testing.T) {
	server := newTestServer()
	defer server.Close()
	stdin, w := io.Pipe()
	defer w.Close()
	r := &InteractiveRunner{client: connected(t, server.URL()), stdin: stdin, stdout: io.Discard, stderr: io.Discard}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	within(t, 3*time.Second, "Run", func() {
		if err := r.Run(ctx); err != nil {
			t.Error(err)
		}
	})
}

func TestFormatHexPadsAShortLine(t *testing.T) {
	var got string
	within(t, time.Second, "FormatHex", func() { got = FormatHex([]byte("0123456789abcdefXY"), 16) })
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[1], "|XY|") || strings.Index(lines[1], "|") != strings.Index(lines[0], "|") {
		t.Errorf("unexpected dump:\n%s", got)
	}
}
