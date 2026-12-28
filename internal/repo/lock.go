package repo

import (
	"errors"
	"fmt"
	"os"
)

// ErrLocked reports that .grove/lock already exists.
var ErrLocked = errors.New("repository is locked")

// Lock creates .grove/lock and returns the function that removes it. Every
// command that changes refs, HEAD, the staging list or the folder holds it.
func (r *Repo) Lock() (unlock func(), err error) {
	path := r.Path("lock")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("%w: another Grove command may be running; if one crashed, delete %s", ErrLocked, path)
	}
	if err != nil {
		return nil, fmt.Errorf("lock repository: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("lock repository: %w", err)
	}
	return func() { _ = os.Remove(path) }, nil
}
