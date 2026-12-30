package repo

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// ErrLocked reports that .grove/lock already exists.
var ErrLocked = errors.New("repository is locked")

func lockedError(path string) error {
	return fmt.Errorf("%w: another Grove command may be running; if one crashed, delete %s", ErrLocked, path)
}

// Locked returns the error Lock would give while the lock is taken, or nil. It
// takes nothing, for a command that only says what another would do.
func (r *Repo) Locked() error {
	path := r.Path("lock")
	if _, err := os.Lstat(path); err != nil {
		return nil
	}
	return lockedError(path)
}

// Lock creates .grove/lock and returns the function that removes it. Every
// command that changes refs, HEAD, the staging list or the folder holds it.
// Ctrl+C or a request to stop removes it too: every write is a temporary file and
// a rename, so ending there leaves the repository readable.
func (r *Repo) Lock() (unlock func(), err error) {
	path := r.Path("lock")
	// Watched from before the file exists, so nothing can slip in between.
	stop := make(chan os.Signal, 1)
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		// One that is ignored, as under nohup, stays ignored.
		if !signal.Ignored(s) {
			signal.Notify(stop, s)
		}
	}
	defer func() {
		if err != nil {
			signal.Stop(stop)
		}
	}()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil, lockedError(path)
	}
	if err != nil {
		return nil, fmt.Errorf("lock repository: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("lock repository: %w", err)
	}
	// Once only, so that a lock made later by someone else is left alone.
	release := sync.OnceFunc(func() { _ = os.Remove(path) })
	done := make(chan struct{})
	go func() {
		select {
		case s := <-stop:
			stopping.Lock()
			release()
			status := 130
			if n, ok := s.(syscall.Signal); ok {
				status = 128 + int(n)
			}
			os.Exit(status)
		case <-done:
		}
	}()
	return sync.OnceFunc(func() {
		release()
		signal.Stop(stop)
		close(done)
	}), nil
}
