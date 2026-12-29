package repo_test

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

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

// TestHoldLock is not a test of its own: the one below runs it in a second
// process, to have something to interrupt.
func TestHoldLock(t *testing.T) {
	dir := os.Getenv("GROVE_TEST_HOLD_LOCK")
	if dir == "" {
		t.Skip("helper for TestInterruptRemovesTheLock")
	}
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Lock(); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	time.Sleep(time.Minute)
}

// Ctrl+C must not leave a lock behind that every later command trips over.
func TestInterruptRemovesTheLock(t *testing.T) { stopHolder(t, interrupt, 130) }

// stopHolder signals a second process that holds the lock.
func stopHolder(t *testing.T, send func(*os.Process) error, status int) {
	t.Helper()
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHoldLock$")
	cmd.Env = append(os.Environ(), "GROVE_TEST_HOLD_LOCK="+r.WorkTree)
	ownGroup(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(line) != "locked" {
		t.Fatalf("helper said %q, %v", line, err)
	}
	if err := send(cmd.Process); err != nil {
		t.Skipf("cannot interrupt a process here: %v", err)
	}
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != status {
		t.Errorf("helper ended with %v, want exit status %d", err, status)
	}
	if _, err := os.Stat(r.Path("lock")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("lock still there: %v", err)
	}
}
