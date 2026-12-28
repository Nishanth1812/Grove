package worktree_test

import (
	"bytes"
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

	got, err := worktree.Files(dir, "", io.Discard)
	if err != nil || !slices.Equal(got, []string{"a.txt", "sub/b.txt"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	got, err = worktree.Files(dir, "sub", io.Discard)
	if err != nil || !slices.Equal(got, []string{"sub/b.txt"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := worktree.Files(dir, "missing", io.Discard); err == nil {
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
	got, err := worktree.Files(dir, "", &warn)
	if err != nil || !slices.Equal(got, []string{"real.txt"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if !strings.Contains(warn.String(), "link.txt") {
		t.Fatalf("expected symlink warning mentioning link.txt, got %q", warn.String())
	}
}
