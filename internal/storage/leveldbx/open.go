// Package leveldbx opens LevelDB stores shared by several apigent processes.
package leveldbx

import (
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"

	"github.com/bsreeram08/apigent/internal/brand"
	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/opt"
)

// LockWait is how long Open waits for another process to release the store.
var LockWait = 5 * time.Second

// DB is an open store. While it is open this process holds the store's lock,
// so Ctrl-Z only takes effect once it is closed.
type DB struct {
	*leveldb.DB
	path    string
	release sync.Once
}

// Close closes the store and releases its lock.
func (db *DB) Close() error {
	err := leveldb.ErrClosed
	db.release.Do(func() {
		// Before the lock goes: afterwards the file may be the next holder's.
		removeHolder(db.path)
		err = db.DB.Close()
		allowSuspend()
	})
	return err
}

// Open opens the LevelDB store at path. LevelDB allows one process at a time,
// and every apigent process (an MCP server's tool calls, a run in another
// terminal) takes that lock briefly, so Open waits up to LockWait for it
// instead of failing at once. Other errors are returned immediately.
func Open(path string, o *opt.Options) (*DB, error) {
	deadline := time.Now().Add(LockWait)
	delay := 10 * time.Millisecond
	for {
		deferSuspend()
		db, err := leveldb.OpenFile(path, o)
		if err == nil {
			writeHolder(path)
			return &DB{DB: db, path: path}, nil
		}
		allowSuspend()
		if !isLocked(err) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, lockedError(path, err)
		}
		time.Sleep(delay)
		if delay < 200*time.Millisecond {
			delay *= 2
		}
	}
}

// lockedError explains a lock that was not released in time, naming the
// process that holds it when that is certain.
func lockedError(path string, err error) error {
	h, ok := findHolder(path)
	switch {
	case !ok:
		return fmt.Errorf("%s is in use by another %s process (waited %s): %w", path, brand.Name, LockWait, err)
	case h.suspended:
		return fmt.Errorf("%s is locked by a suspended %s process (pid %d, %q). Resume it with `fg` in its terminal, or stop it with `kill -9 %d`: %w", path, brand.Name, h.pid, h.command, h.pid, err)
	default:
		return fmt.Errorf("%s is in use by another %s process (pid %d, %q; waited %s): %w", path, brand.Name, h.pid, h.command, LockWait, err)
	}
}

// isLocked reports whether err is the lock file being held elsewhere.
func isLocked(err error) bool {
	return errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK)
}
