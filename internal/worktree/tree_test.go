package worktree_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/worktree"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestFilesSkipsRepositoryAndEmptyFolders(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"a.txt", ".git/HEAD", ".grove/HEAD", "sub/.git", "sub/b.txt", "nested/.Grove/HEAD"} {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(p)))
	}
	if err := os.MkdirAll(filepath.Join(dir, "empty", "deeper"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	got, err := walk(dir, "", io.Discard)
	if err != nil || !slices.Equal(got, []string{"a.txt", "sub/b.txt"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	got, err = walk(dir, "sub", io.Discard)
	if err != nil || !slices.Equal(got, []string{"sub/b.txt"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := walk(dir, "missing", io.Discard); err == nil {
		t.Fatal("listed a missing folder")
	}
}

func TestFilesSkipsSymlinksWithWarning(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "real.txt"))
	if err := os.Symlink(filepath.Join(dir, "real.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Skipf("symlinks not permitted in this environment: %v", err)
	}

	var warn bytes.Buffer
	got, err := walk(dir, "", &warn)
	if err != nil || !slices.Equal(got, []string{"real.txt"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if !strings.Contains(warn.String(), "link.txt") {
		t.Fatalf("expected symlink warning mentioning link.txt, got %q", warn.String())
	}
}

// walk lists the paths under rel with nothing ignored or staged.
func walk(top, rel string, warn io.Writer) ([]string, error) {
	files, err := worktree.Files(top, rel, worktree.Ignore{}, worktree.Listed{}, warn)
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return paths, err
}

func TestFilesLeavesOutIgnoredButNotListedFiles(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"a.log", "keep.log", "b.txt", "out/x", "out/listed", "out/deep/y", "skip/z"} {
		writeFile(t, filepath.Join(dir, filepath.FromSlash(p)))
	}
	ig := readIgnore(t, "*.log\nout/\nskip/\n", io.Discard)
	listed := worktree.NewListed([]string{"keep.log", "out/listed", "gone"})

	files, err := worktree.Files(dir, "", ig, listed, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Path+"="+f.Listed)
	}
	for _, f := range files {
		// Only listed files are looked at any further.
		if (f.Info != nil) != (f.Listed != "") {
			t.Errorf("%s: info %v", f.Path, f.Info)
		}
	}
	want := []string{"b.txt=", "keep.log=keep.log", "out/listed=out/listed"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// Starting inside an ignored folder is no way round it.
	files, err = worktree.Files(dir, "out/deep", ig, listed, io.Discard)
	if err != nil || len(files) != 0 {
		t.Fatalf("got %v, %v", files, err)
	}
}

// Folders are listed several at a time, but what is found and warned about
// comes in the order of names, each folder before what follows it.
func TestFilesKeepsTheOrderOfNames(t *testing.T) {
	dir := t.TempDir()
	var want, warned []string
	for i := range 40 {
		top := fmt.Sprintf("d%02d", i)
		// "git~1" can name a .git folder on Windows, so it is warned about.
		for _, p := range []string{top + "/a", top + "/git~1", top + "/z/b", top + "/z/git~1"} {
			writeFile(t, filepath.Join(dir, filepath.FromSlash(p)))
			if strings.HasSuffix(p, "git~1") {
				warned = append(warned, fmt.Sprintf("warning: skipping unsafe name %q\n", p))
			} else {
				want = append(want, p)
			}
		}
	}
	var warn bytes.Buffer
	got, err := walk(dir, "", &warn)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v", got, err)
	}
	if warn.String() != strings.Join(warned, "") {
		t.Fatalf("warnings out of order:\n%s", warn.String())
	}
}
