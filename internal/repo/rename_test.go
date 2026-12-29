package repo_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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
