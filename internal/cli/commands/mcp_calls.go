package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
)

// maxConcurrentReads is how many tool calls that only read (GET, HEAD,
// OPTIONS) run at once; more wait for a free slot.
const maxConcurrentReads = 8

// slots hands out a fixed number of slots in the order they were asked for.
// Asking (join) and waiting are separate steps, so a caller decides the order
// before it starts goroutines and doesn't depend on how they are scheduled.
type slots struct {
	mu      sync.Mutex
	free    int
	waiting []*slot
}

// slot is a place in the queue of a slots.
type slot struct {
	queue   *slots
	granted chan struct{} // closed when the slot is held
	left    bool
}

func newSlots(n int) *slots {
	return &slots{free: n}
}

// join takes a free slot or a place at the end of the queue. The caller must
// call leave when done, whether or not it got the slot.
func (q *slots) join() *slot {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := &slot{queue: q, granted: make(chan struct{})}
	if q.free > 0 {
		q.free--
		close(s.granted)
	} else {
		q.waiting = append(q.waiting, s)
	}
	return s
}

// wait blocks until the slot is held or ctx is done.
func (s *slot) wait(ctx context.Context) error {
	select {
	case <-s.granted:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// leave passes the slot to the next in the queue, or gives up the place in
// it. Calls after the first do nothing.
func (s *slot) leave() {
	q := s.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if s.left {
		return
	}
	s.left = true
	for i, w := range q.waiting {
		if w == s {
			q.waiting = append(q.waiting[:i], q.waiting[i+1:]...)
			return
		}
	}
	if len(q.waiting) == 0 {
		q.free++
		return
	}
	next := q.waiting[0]
	q.waiting = q.waiting[1:]
	close(next.granted)
}

// callSet holds the client's unanswered requests by JSON-RPC id, so that it
// can cancel them.
type callSet struct {
	mu    sync.Mutex
	calls map[string]*pendingCall
}

type pendingCall struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
}

func newCallSet() *callSet {
	return &callSet{calls: map[string]*pendingCall{}}
}

// add registers the request with id. Its context ends with ctx or when the
// client cancels id.
func (s *callSet) add(ctx context.Context, id json.RawMessage) *pendingCall {
	c := &pendingCall{id: normalID(id)}
	c.ctx, c.cancel = context.WithCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[c.id] = c
	return c
}

// cancel cancels the request with id; an unknown or answered id is ignored.
func (s *callSet) cancel(id json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.calls[normalID(id)]; c != nil {
		c.cancel()
	}
}

// finish forgets c and reports whether to answer it: not when it was
// cancelled. A cancellation that comes later finds nothing to cancel.
func (s *callSet) finish(c *pendingCall) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls[c.id] == c {
		delete(s.calls, c.id)
	}
	answer := c.ctx.Err() == nil
	c.cancel()
	return answer
}

// normalID makes JSON-RPC ids comparable. The string "1" and the number 1
// are different ids; "a" and "\u0061" are the same one.
func normalID(id json.RawMessage) string {
	var str string
	if json.Unmarshal(id, &str) == nil {
		return "string " + str
	}
	return "json " + string(bytes.TrimSpace(id))
}
