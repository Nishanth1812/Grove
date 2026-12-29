package repo

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
)

// stopping is held for good once a signal is ending the process, so that no
// file moves into place after the lock is gone.
var stopping sync.RWMutex

// Rename replaces newpath with oldpath. Windows refuses while another process (a
// reader or a virus scanner) has newpath open, so wait a little and try again.
func Rename(oldpath, newpath string) error {
	stopping.RLock()
	defer stopping.RUnlock()
	for wait := time.Millisecond; ; wait *= 2 {
		err := os.Rename(oldpath, newpath)
		const sharingViolation = syscall.Errno(32)
		busy := errors.Is(err, fs.ErrPermission) || errors.Is(err, sharingViolation)
		if err == nil || runtime.GOOS != "windows" || !busy || wait > time.Second {
			return err
		}
		time.Sleep(wait)
	}
}
