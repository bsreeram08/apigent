package commands

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func setUpdateStallTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := updateStallTimeout
	updateStallTimeout = d
	t.Cleanup(func() { updateStallTimeout = old })
}

func updateServer(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func readAllUpdate(ctx context.Context, url string) (string, error) {
	resp, err := updateGet(ctx, http.DefaultClient, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

func TestUpdateGetTimesOutWithoutResponse(t *testing.T) {
	setUpdateStallTimeout(t, 50*time.Millisecond)
	url := updateServer(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	if _, err := readAllUpdate(t.Context(), url); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected a timeout, got %v", err)
	}
}

func TestUpdateGetTimesOutWhenBodyStalls(t *testing.T) {
	setUpdateStallTimeout(t, 200*time.Millisecond)
	url := updateServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "partial")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	body, err := readAllUpdate(t.Context(), url)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected a timeout, got %v", err)
	}
	if body != "partial" {
		t.Fatalf("body = %q", body)
	}
}

// A slow download that keeps making progress may take longer than the stall
// timeout in total.
func TestUpdateGetAllowsSlowDownload(t *testing.T) {
	setUpdateStallTimeout(t, 500*time.Millisecond)
	url := updateServer(t, func(w http.ResponseWriter, _ *http.Request) {
		for range 10 {
			_, _ = io.WriteString(w, "x")
			w.(http.Flusher).Flush()
			time.Sleep(80 * time.Millisecond)
		}
	})
	body, err := readAllUpdate(t.Context(), url)
	if err != nil || body != "xxxxxxxxxx" {
		t.Fatalf("body = %q, err = %v", body, err)
	}
}

func TestUpdateGetStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	url := updateServer(t, func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})
	if _, err := readAllUpdate(ctx, url); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
