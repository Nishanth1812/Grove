package repo_test

import (
	"errors"
	"os"
	"testing"

	"github.com/Nishanth1812/grove/internal/repo"
)

func TestLock(t *testing.T) {
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	unlock, err := r.Lock()
	if err != nil {
		t.Fatalf("Lock failed: %v", err)
	}
	if _, err := r.Lock(); !errors.Is(err, repo.ErrLocked) {
		t.Fatalf("second Lock error = %v, want ErrLocked", err)
	}
	// The refused attempt must not remove the holder's lock.
	if _, err := os.Stat(r.Path("lock")); err != nil {
		t.Fatalf("lock file gone after refused Lock: %v", err)
	}

	unlock()
	if _, err := os.Stat(r.Path("lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock file still there after unlock: %v", err)
	}
	unlock2, err := r.Lock()
	if err != nil {
		t.Fatalf("Lock after unlock failed: %v", err)
	}
	unlock2()
}
