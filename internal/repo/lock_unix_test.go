//go:build !windows

package repo_test

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
)

func ownGroup(*exec.Cmd) {}

func interrupt(p *os.Process) error { return p.Signal(os.Interrupt) }

// A request to stop removes the lock too, and ends as the shell expects.
func TestStopRequestsRemoveTheLock(t *testing.T) {
	for _, s := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		stopHolder(t, func(p *os.Process) error { return p.Signal(s) }, 128+int(s))
	}
}
