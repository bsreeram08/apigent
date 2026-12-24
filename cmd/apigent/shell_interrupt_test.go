//go:build darwin || linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// shellProc is a running `apigent shell`.
type shellProc struct {
	t    *testing.T
	cmd  *exec.Cmd
	in   io.Writer
	done chan error

	mu  sync.Mutex
	out bytes.Buffer
}

func startShell(t *testing.T, c *testCLI, tty bool) *shellProc {
	t.Helper()
	p := &shellProc{t: t, cmd: c.command(t, "shell"), done: make(chan error, 1)}
	var out io.Reader
	if tty {
		master, slave := openPTY(t)
		p.cmd.Stdin, p.cmd.Stdout, p.cmd.Stderr = slave, slave, slave
		p.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		p.in, out = master, master
		defer slave.Close()
	} else {
		stdin, err := p.cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		p.cmd.Stdout, p.cmd.Stderr = w, w
		p.in, out = stdin, r
		defer w.Close()
	}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := out.Read(buf)
			p.mu.Lock()
			p.out.Write(buf[:n])
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() { p.done <- p.cmd.Wait() }()
	t.Cleanup(func() { _ = p.cmd.Process.Kill() })
	return p
}

func (p *shellProc) output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.String()
}

func (p *shellProc) write(s string) {
	p.t.Helper()
	if _, err := io.WriteString(p.in, s); err != nil {
		p.t.Fatalf("write %q: %v\n%s", s, err, p.output())
	}
}

func (p *shellProc) waitFor(what string, ok func() bool) {
	p.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			p.t.Fatalf("timed out waiting for %s\n%s", what, p.output())
		}
	}
}

func (p *shellProc) waitExit() error {
	p.t.Helper()
	select {
	case err := <-p.done:
		return err
	case <-time.After(5 * time.Second):
		p.t.Fatalf("shell did not exit\n%s", p.output())
		return nil
	}
}

// openPTY opens a pseudo-terminal with the ioctls of the two systems the
// tests run on, to avoid a dependency for one test.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	ioctl := func(req uintptr, arg unsafe.Pointer) {
		t.Helper()
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req, uintptr(arg)); errno != 0 {
			t.Fatalf("ioctl %#x: %v", req, errno)
		}
	}
	var name string
	if runtime.GOOS == "darwin" {
		var buf [128]byte
		ioctl(0x20007454, nil)                     // TIOCPTYGRANT
		ioctl(0x20007452, nil)                     // TIOCPTYUNLK
		ioctl(0x40807453, unsafe.Pointer(&buf[0])) // TIOCPTYGNAME
		name = string(buf[:bytes.IndexByte(buf[:], 0)])
	} else {
		var unlock, n int32
		ioctl(0x40045431, unsafe.Pointer(&unlock)) // TIOCSPTLCK
		ioctl(0x80045430, unsafe.Pointer(&n))      // TIOCGPTN
		name = fmt.Sprintf("/dev/pts/%d", n)
	}
	slave, err = os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return master, slave
}

func TestShellCtrlCStopsOnlyTheSend(t *testing.T) {
	t.Parallel()
	for _, tty := range []bool{true, false} {
		t.Run(fmt.Sprintf("tty=%v", tty), func(t *testing.T) {
			t.Parallel()
			slow, hits := slowServer(t, 10*time.Second)
			fast, fastHits := slowServer(t, 0)
			c := newTestCLI(t)
			c.save(t, get("slow", slow, ""), get("fast", fast, ""))

			p := startShell(t, c, tty)
			enter, prompt := "\n", "apigent[slow]> "
			interrupt := func() { _ = p.cmd.Process.Signal(syscall.SIGINT) }
			if tty {
				enter = "\r"
				interrupt = func() { p.write("\x03") }
			}
			p.waitFor("the prompt", func() bool { return strings.Contains(p.output(), "apigent> ") })
			p.write("open slow" + enter)
			for i := 1; i <= 2; i++ {
				p.waitFor("the prompt", func() bool { return strings.HasSuffix(p.output(), prompt) })
				p.write("send" + enter)
				p.waitFor("the request", func() bool { return hits.Load() == int32(i) })
				interrupt()
				p.waitFor("the interrupted send", func() bool {
					return strings.Count(p.output(), "error: request failed: interrupted") == i
				})
			}
			p.waitFor("the prompt", func() bool { return strings.HasSuffix(p.output(), prompt) })
			p.write("open fast" + enter + "send" + enter)
			p.waitFor("a normal response", func() bool { return strings.Contains(p.output(), "Status: 200") })
			if fastHits.Load() != 1 {
				t.Errorf("fast was sent %d times", fastHits.Load())
			}
			p.write("quit" + enter)
			if err := p.waitExit(); err != nil {
				t.Errorf("quit: %v", err)
			}

			stdout, stderr, _ := c.run(t, "", "history", "slow", "--json")
			var records []struct {
				Error        string `json:"error"`
				FailurePhase string `json:"failure_phase"`
			}
			if err := json.Unmarshal([]byte(stdout), &records); err != nil {
				t.Fatalf("history: %v\n%s%s", err, stdout, stderr)
			}
			if len(records) != 2 {
				t.Fatalf("want 2 execution records, got %s", stdout)
			}
			for _, r := range records {
				if r.Error != "request failed: interrupted" || r.FailurePhase != "http" {
					t.Errorf("unexpected record %+v", r)
				}
			}
		})
	}
}

// Outside a send, signals behave as they did before sends could be
// interrupted.
func TestShellSignalsOutsideASend(t *testing.T) {
	t.Parallel()
	t.Run("ctrl-c at the prompt exits", func(t *testing.T) {
		t.Parallel()
		p := startShell(t, newTestCLI(t), true)
		p.waitFor("the prompt", func() bool { return strings.HasSuffix(p.output(), "apigent> ") })
		p.write("\x03")
		if err := p.waitExit(); err != nil {
			t.Errorf("want a clean exit, got %v", err)
		}
	})
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String()+" at the prompt ends the session", func(t *testing.T) {
			t.Parallel()
			p := startShell(t, newTestCLI(t), false)
			p.waitFor("the prompt", func() bool { return strings.HasSuffix(p.output(), "apigent> ") })
			_ = p.cmd.Process.Signal(sig)
			time.Sleep(50 * time.Millisecond) // for the signal to arrive before the line
			p.write("help\n")
			if err := p.waitExit(); err == nil || !strings.Contains(p.output(), "context canceled") {
				t.Errorf("want context canceled, got %v\n%s", err, p.output())
			}
		})
	}
	t.Run("SIGTERM during a send ends the session after it", func(t *testing.T) {
		t.Parallel()
		url, hits := slowServer(t, 300*time.Millisecond)
		c := newTestCLI(t)
		c.save(t, get("req", url, ""))
		p := startShell(t, c, false)
		p.write("open req\nsend\n")
		p.waitFor("the request", func() bool { return hits.Load() == 1 })
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		if err := p.waitExit(); err == nil || !strings.Contains(p.output(), "Status: 200") || !strings.Contains(p.output(), "context canceled") {
			t.Errorf("want the response, then context canceled; got %v\n%s", err, p.output())
		}
	})
}
