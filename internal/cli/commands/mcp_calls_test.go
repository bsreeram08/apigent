package commands

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// startChild runs script as the child process of a tool call and returns
// once it is up: the script creates the file named by $READY.
func startChild(t *testing.T, script string, stopWait time.Duration) (cancel context.CancelFunc, done chan struct{}) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs sh and SIGINT")
	}
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	t.Setenv("READY", ready)
	self := filepath.Join(dir, "child")
	if err := os.WriteFile(self, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done = make(chan struct{})
	go func() {
		defer close(done)
		_, _ = childRunner(self, nil, stopWait)(ctx, []string{"r"}, nil)
	}()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			return cancel, done
		}
		if time.Now().After(deadline) {
			t.Fatal("the child did not start")
		}
	}
}

func waitChild(t *testing.T, done chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the child kept running")
	}
}

func TestChildRunnerInterruptsSoTheRunCanSaveItsRecord(t *testing.T) {
	saved := filepath.Join(t.TempDir(), "saved")
	t.Setenv("SAVED", saved)
	cancel, done := startChild(t, `trap 'echo record > "$SAVED"; exit 1' INT
: > "$READY"
while :; do sleep 0.02; done
`, 10*time.Second)
	cancel()
	waitChild(t, done)
	if _, err := os.Stat(saved); err != nil {
		t.Fatalf("the child was not interrupted gracefully: %v", err)
	}
}

func TestChildRunnerKillsAChildThatIgnoresTheInterrupt(t *testing.T) {
	cancel, done := startChild(t, `trap '' INT
: > "$READY"
while :; do sleep 0.02; done
`, 50*time.Millisecond)
	cancel()
	waitChild(t, done)
}
