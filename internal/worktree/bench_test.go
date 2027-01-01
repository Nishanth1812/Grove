package worktree_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/worktree"
)

func setupBenchTree(b *testing.B, n int) (string, []index.Entry) {
	b.Helper()
	top := b.TempDir()
	entries := make([]index.Entry, n)
	for i := range n {
		rel := fmt.Sprintf("dir%02d/file%04d.txt", i%20, i)
		full := filepath.Join(top, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			b.Fatal(err)
		}
		data := []byte(fmt.Sprintf("content of file %d\n", i))
		if err := os.WriteFile(full, data, 0o644); err != nil {
			b.Fatal(err)
		}
		info, err := os.Lstat(full)
		if err != nil {
			b.Fatal(err)
		}
		id, err := object.Hash(object.TypeBlob, data)
		if err != nil {
			b.Fatal(err)
		}
		entries[i] = index.Entry{
			Mode:  object.ModeFile,
			ID:    id,
			Size:  info.Size(),
			MTime: info.ModTime().UnixNano(),
			Path:  rel,
		}
	}
	return top, entries
}

func BenchmarkCompareClean1K(b *testing.B) {
	top, entries := setupBenchTree(b, 1000)
	b.ResetTimer()
	for b.Loop() {
		if _, err := worktree.Compare(top, entries, entries, worktree.Ignore{}, io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCompareModified1K(b *testing.B) {
	top, entries := setupBenchTree(b, 1000)
	for i := 0; i < len(entries); i += 10 {
		full := filepath.Join(top, filepath.FromSlash(entries[i].Path))
		if err := os.WriteFile(full, []byte("modified content with different length\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for b.Loop() {
		if _, err := worktree.Compare(top, entries, entries, worktree.Ignore{}, io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLocatorExplicit500(b *testing.B) {
	top := b.TempDir()
	paths := make([]string, 500)
	for i := range 500 {
		p := filepath.Join(top, fmt.Sprintf("f%04d.txt", i))
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			b.Fatal(err)
		}
		paths[i] = p
	}
	b.ResetTimer()
	for b.Loop() {
		loc := worktree.NewLocator(top)
		for _, p := range paths {
			if _, _, err := loc.Locate(p); err != nil {
				b.Fatal(err)
			}
		}
	}
}
