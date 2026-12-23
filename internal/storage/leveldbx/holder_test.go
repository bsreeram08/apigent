//go:build unix

package leveldbx

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain doubles as the second process: with HOLD_STORE set the test binary
// opens that store, says so, and closes it when stdin does.
func TestMain(m *testing.M) {
	path := os.Getenv("HOLD_STORE")
	if path == "" {
		os.Exit(m.Run())
	}
	db, err := Open(path, nil)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println("open")
	_, _ = io.Copy(io.Discard, os.Stdin)
	db.Close()
	fmt.Println("closed")
	time.Sleep(10 * time.Second) // the test kills it
	os.Exit(0)
}

type holderProcess struct {
	*exec.Cmd
	stdin io.Closer
	lines *bufio.Scanner
}

func startHolder(t *testing.T, path string) *holderProcess {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "mcp", "sk-test-123")
	cmd.Env = append(os.Environ(), "HOLD_STORE="+path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	h := &holderProcess{Cmd: cmd, stdin: stdin, lines: bufio.NewScanner(stdout)}
	if !h.lines.Scan() || h.lines.Text() != "open" {
		t.Fatalf("holder did not open the store: %q", h.lines.Text())
	}
	return h
}

func (h *holderProcess) waitState(t *testing.T, suspended bool) {
	t.Helper()
	for range 100 {
		if state, _, _, ok := inspectProcess(h.Process.Pid); ok && (state == 'T') == suspended {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process never reached suspended=%v", suspended)
}

func shortLockWait(t *testing.T) {
	old := LockWait
	LockWait = 100 * time.Millisecond
	t.Cleanup(func() { LockWait = old })
}

func TestOpenNamesSuspendedHolder(t *testing.T) {
	shortLockWait(t)
	path := filepath.Join(t.TempDir(), "db")
	h := startHolder(t, path)
	pid := h.Process.Pid

	_, err := Open(path, nil)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf(`in use by another apigent process (pid %d, "apigent mcp"`, pid)) {
		t.Fatalf("running holder not named: %v", err)
	}

	if err := h.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	h.waitState(t, true)
	_, err = Open(path, nil)
	if err == nil {
		t.Fatal("expected the store to be locked")
	}
	for _, want := range []string{fmt.Sprintf(`suspended apigent process (pid %d, "apigent mcp")`, pid), "`fg`", fmt.Sprintf("`kill -9 %d`", pid)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "sk-test-123") {
		t.Errorf("error shows the holder's arguments: %v", err)
	}

	if err := h.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	h.stdin.Close()
	LockWait = 5 * time.Second
	db, err := Open(path, nil)
	if err != nil {
		t.Fatalf("store still locked after the holder resumed: %v", err)
	}
	db.Close()
}

func TestCtrlZWaitsUntilStoreIsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	h := startHolder(t, path)
	if err := h.Process.Signal(syscall.SIGTSTP); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if state, _, _, ok := inspectProcess(h.Process.Pid); !ok || state == 'T' {
		t.Fatalf("suspended while holding the store (state %c, found %v)", state, ok)
	}

	h.stdin.Close()
	h.waitState(t, true)
	db, err := Open(path, nil)
	if err != nil {
		t.Fatalf("a suspended process kept the store locked: %v", err)
	}
	db.Close()

	if err := h.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	if !h.lines.Scan() || h.lines.Text() != "closed" {
		t.Fatal("holder did not carry on after SIGCONT")
	}

	// With no store open, Ctrl-Z works at once.
	h.waitState(t, false)
	if err := h.Process.Signal(syscall.SIGTSTP); err != nil {
		t.Fatal(err)
	}
	h.waitState(t, true)
}

func TestStaleHolderRecordNamesNobody(t *testing.T) {
	sleeper := exec.Command("sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = sleeper.Process.Kill()
		_ = sleeper.Wait()
	}()
	exited := exec.Command("true")
	if err := exited.Run(); err != nil {
		t.Fatal(err)
	}

	hourAgo := time.Now().Add(-time.Hour)
	for name, tt := range map[string]struct {
		record  string
		written time.Time
	}{
		"unrelated process":          {strconv.Itoa(sleeper.Process.Pid), time.Now()},
		"exited process":             {strconv.Itoa(exited.Process.Pid), time.Now()},
		"PID reused by apigent":      {strconv.Itoa(os.Getpid()), hourAgo},
		"damaged":                    {"not a pid", time.Now()},
		"process group, not process": {"-1", time.Now()},
	} {
		dir := t.TempDir()
		file := filepath.Join(dir, holderFileName)
		if err := os.WriteFile(file, []byte(tt.record+"\nmcp\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, tt.written, tt.written); err != nil {
			t.Fatal(err)
		}
		if h, ok := findHolder(dir); ok {
			t.Errorf("%s: named %+v", name, h)
		}
	}
}

func TestCloseRemovesHolderRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := findHolder(path); !ok || h.pid != os.Getpid() {
		t.Fatalf("open store not recorded: %+v %v", h, ok)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, holderFileName)); !os.IsNotExist(err) {
		t.Fatalf("record left behind: %v", err)
	}
}
