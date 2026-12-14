// Package leveldbx opens LevelDB stores shared by several apigent processes.
package leveldbx

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/opt"
)

// LockWait is how long Open waits for another process to release the store.
var LockWait = 5 * time.Second

// Open opens the LevelDB store at path. LevelDB allows one process at a time,
// and every apigent process (an MCP server's tool calls, a run in another
// terminal) takes that lock briefly, so Open waits up to LockWait for it
// instead of failing at once. Other errors are returned immediately.
func Open(path string, o *opt.Options) (*leveldb.DB, error) {
	deadline := time.Now().Add(LockWait)
	delay := 10 * time.Millisecond
	for {
		db, err := leveldb.OpenFile(path, o)
		if err == nil || !isLocked(err) {
			return db, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%s is in use by another apigent process (waited %s): %w", path, LockWait, err)
		}
		time.Sleep(delay)
		if delay < 200*time.Millisecond {
			delay *= 2
		}
	}
}

// isLocked reports whether err is the lock file being held elsewhere.
func isLocked(err error) bool {
	return errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK)
}
