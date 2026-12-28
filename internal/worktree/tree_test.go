package worktree_test

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

func TestWriteTreeEmptyProjectAndEmptySubdirs(t *testing.T) {
	dir := t.TempDir()
	r, err := repo.Init(dir)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	// Empty subfolders must be ignored so the root tree is still the empty tree.
	if err := os.MkdirAll(filepath.Join(dir, "empty", "deeper"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	treeID, err := worktree.WriteTree(r.WorkTree, r.Path("objects"), nil)
	if err != nil {
		t.Fatalf("WriteTree failed: %v", err)
	}
	const wantEmpty = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	if treeID != wantEmpty {
		t.Fatalf("treeID = %q, want empty tree %q", treeID, wantEmpty)
	}
}

func TestWriteTreeSharesUnchangedSubtrees(t *testing.T) {
	dir := t.TempDir()
	r, err := repo.Init(dir)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	writeFile(t, filepath.Join(dir, "keep", "a.txt"), []byte("unchanged\n"), 0o644)
	writeFile(t, filepath.Join(dir, "change", "deep", "b.txt"), []byte("v1\n"), 0o644)

	tree1, err := worktree.WriteTree(r.WorkTree, r.Path("objects"), nil)
	if err != nil {
		t.Fatalf("first WriteTree failed: %v", err)
	}

	// Modify only the deeply nested file under "change/deep/b.txt".
	writeFile(t, filepath.Join(dir, "change", "deep", "b.txt"), []byte("v2\n"), 0o644)

	tree2, err := worktree.WriteTree(r.WorkTree, r.Path("objects"), nil)
	if err != nil {
		t.Fatalf("second WriteTree failed: %v", err)
	}
	if tree1 == tree2 {
		t.Fatal("expected root tree ID to change after editing a file")
	}

	entries1 := readTreeMap(t, r.Path("objects"), tree1)
	entries2 := readTreeMap(t, r.Path("objects"), tree2)

	if entries1["keep"].ID != entries2["keep"].ID {
		t.Fatalf("untouched subtree 'keep' changed: %s vs %s", entries1["keep"].ID, entries2["keep"].ID)
	}
	if entries1["change"].ID == entries2["change"].ID {
		t.Fatal("modified subtree 'change' should have a new ID")
	}
}

func TestWriteTreeSkipsSymlinksWithWarning(t *testing.T) {
	dir := t.TempDir()
	r, err := repo.Init(dir)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	target := filepath.Join(dir, "real.txt")
	writeFile(t, target, []byte("real\n"), 0o644)

	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not permitted in this environment: %v", err)
	}

	var warn bytes.Buffer
	treeID, err := worktree.WriteTree(r.WorkTree, r.Path("objects"), &warn)
	if err != nil {
		t.Fatalf("WriteTree failed: %v", err)
	}
	if !strings.Contains(warn.String(), "link.txt") {
		t.Fatalf("expected symlink warning mentioning link.txt, got %q", warn.String())
	}

	entries := readTreeMap(t, r.Path("objects"), treeID)
	if _, exists := entries["link.txt"]; exists {
		t.Fatal("symlink should not be stored in tree")
	}
	if _, exists := entries["real.txt"]; !exists {
		t.Fatal("regular file real.txt should be stored in tree")
	}
}

func TestWriteTreeExecutableFileOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not support Unix executable file permissions")
	}

	dir := t.TempDir()
	r, err := repo.Init(dir)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	writeFile(t, filepath.Join(dir, "run.sh"), []byte("#!/bin/sh\necho hi\n"), 0o755)
	writeFile(t, filepath.Join(dir, "plain.txt"), []byte("hi\n"), 0o644)

	treeID, err := worktree.WriteTree(r.WorkTree, r.Path("objects"), nil)
	if err != nil {
		t.Fatalf("WriteTree failed: %v", err)
	}

	entries := readTreeMap(t, r.Path("objects"), treeID)
	if entries["run.sh"].Mode != object.ModeExec {
		t.Errorf("run.sh mode = %q, want %q", entries["run.sh"].Mode, object.ModeExec)
	}
	if entries["plain.txt"].Mode != object.ModeFile {
		t.Errorf("plain.txt mode = %q, want %q", entries["plain.txt"].Mode, object.ModeFile)
	}
}

func writeFile(t *testing.T, path string, data []byte, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, data, perm); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readTreeMap(t *testing.T, objectsDir, treeID string) map[string]object.TreeEntry {
	t.Helper()
	obj, err := object.Read(objectsDir, treeID)
	if err != nil {
		t.Fatalf("Read tree %s: %v", treeID, err)
	}
	entries, err := object.DecodeTree(obj.Data)
	if err != nil {
		t.Fatalf("DecodeTree %s: %v", treeID, err)
	}
	m := make(map[string]object.TreeEntry, len(entries))
	for _, e := range entries {
		m[e.Name] = e
	}
	return m
}

func TestWriteTreeSkipsRepositoryFolders(t *testing.T) {
	dir := t.TempDir()
	r, err := repo.Init(dir)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	writeFile(t, filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644)
	writeFile(t, filepath.Join(dir, ".git", "HEAD"), []byte("x\n"), 0o644)
	writeFile(t, filepath.Join(dir, "sub", ".git"), []byte("gitdir: elsewhere\n"), 0o644)
	writeFile(t, filepath.Join(dir, "sub", "b.txt"), []byte("b\n"), 0o644)
	writeFile(t, filepath.Join(dir, "nested", ".Grove", "HEAD"), []byte("x\n"), 0o644)

	treeID, err := worktree.WriteTree(r.WorkTree, r.Path("objects"), nil)
	if err != nil {
		t.Fatalf("WriteTree failed: %v", err)
	}

	root := readTreeMap(t, r.Path("objects"), treeID)
	if len(root) != 2 {
		t.Fatalf("root entries = %v, want only a.txt and sub", root)
	}
	if sub := readTreeMap(t, r.Path("objects"), root["sub"].ID); len(sub) != 1 {
		t.Fatalf("sub entries = %v, want only b.txt", sub)
	}
}
