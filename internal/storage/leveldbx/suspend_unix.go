//go:build unix

package leveldbx

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// A process suspended while it holds a store's lock locks every other
// apigent process out, so Ctrl-Z waits until no store is open.
// SIGSTOP can't be caught; lockedError covers that.
//
// Once caught, SIGTSTP stays caught: the Go runtime keeps its handler after
// signal.Stop, and the signal would then do nothing. So this package suspends
// the process itself, with SIGSTOP, for the rest of its life.
var suspend struct {
	once    sync.Once
	mu      sync.Mutex
	open    int
	pending bool
}

func catchSuspend() {
	if signal.Ignored(syscall.SIGTSTP) {
		return
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTSTP)
	go func() {
		for range signals {
			suspend.mu.Lock()
			suspend.pending = true
			suspendIfClosed()
			suspend.mu.Unlock()
		}
	}()
}

func deferSuspend() {
	suspend.once.Do(catchSuspend)
	suspend.mu.Lock()
	defer suspend.mu.Unlock()
	suspend.open++
}

func allowSuspend() {
	suspend.mu.Lock()
	defer suspend.mu.Unlock()
	suspend.open--
	suspendIfClosed()
}

// suspendIfClosed suspends the process if Ctrl-Z asked for it and no store is
// open. The caller holds suspend.mu, so no store can be opened meanwhile.
func suspendIfClosed() {
	if suspend.open == 0 && suspend.pending {
		suspend.pending = false
		_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
	}
}
