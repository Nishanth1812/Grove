package repo_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/testutil"
)

// Windows refuses to replace a file while it is open, so a reader that lets go
// soon must not make a write fail.
func TestWriteWaitsForAReaderToLetGo(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a", []byte("a"))
	env.MustRunGrove("add", "a")
	f, err := os.Open(filepath.Join(env.Dir, ".grove", "grove-index"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(700*time.Millisecond, func() { f.Close() })
	env.WriteFile("b", []byte("b"))
	env.MustRunGrove("add", "b")
}

func TestRenameGivesUpOnAFileThatStaysOpen(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	for _, p := range []string{from, to} {
		if err := os.WriteFile(p, []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	err = repo.Rename(from, to)
	if runtime.GOOS == "windows" && err == nil {
		t.Fatal("replaced a file that is open")
	}
	if runtime.GOOS != "windows" && err != nil {
		t.Fatal(err)
	}
}
