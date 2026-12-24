// Package interrupt lets one operation of a long-running command be stopped
// with Ctrl-C without ending the command.
//
// signal.NotifyContext can't do that: its context stays cancelled after the
// first signal, and every handler of a signal receives it.
package interrupt

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

type routerKey struct{}

// router sends each SIGINT either to the open scope or, without one, to the
// root context.
type router struct {
	mu    sync.Mutex
	scope context.CancelFunc
}

// interrupt cancels the open scope and reports whether there was one.
func (r *router) interrupt() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.scope == nil {
		return false
	}
	r.scope()
	return true
}

func (r *router) setScope(cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scope = cancel
}

// NotifyContext is signal.NotifyContext for SIGINT and SIGTERM, except that
// a SIGINT received while a Scope of the context is open cancels only that
// scope. stop restores the default signal handling.
func NotifyContext(parent context.Context) (ctx context.Context, stop context.CancelFunc) {
	r := &router{}
	ctx, cancel := context.WithCancel(context.WithValue(parent, routerKey{}, r))
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-signals:
				if sig == syscall.SIGINT && r.interrupt() {
					continue
				}
				cancel()
			case <-done:
				return
			}
		}
	}()
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			signal.Stop(signals)
			close(done)
			cancel()
		})
	}
}

// Scope returns a child of ctx that the next SIGINT cancels in place of the
// context made by NotifyContext; without one, SIGINT is not handled here.
// Call stop when the operation is over. Scopes don't nest.
func Scope(ctx context.Context) (scope context.Context, stop context.CancelFunc) {
	scope, cancel := context.WithCancel(ctx)
	r, ok := ctx.Value(routerKey{}).(*router)
	if !ok {
		return scope, cancel
	}
	r.setScope(cancel)
	return scope, func() {
		r.setScope(nil)
		cancel()
	}
}
