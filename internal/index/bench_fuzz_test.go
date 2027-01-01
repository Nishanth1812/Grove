package index_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
)

func BenchmarkWriteTreeAndDiffTrees1K(b *testing.B) {
	objects := b.TempDir()
	blob1, err := object.Write(objects, object.TypeBlob, []byte("v1\n"))
	if err != nil {
		b.Fatal(err)
	}
	blob2, err := object.Write(objects, object.TypeBlob, []byte("v2\n"))
	if err != nil {
		b.Fatal(err)
	}
	entries := make([]index.Entry, 1000)
	for i := range 1000 {
		entries[i] = index.Entry{
			Mode: object.ModeFile,
			ID:   blob1,
			Path: fmt.Sprintf("dir%02d/file%04d.txt", i/50, i),
		}
	}
	baseTree, err := index.WriteTree(objects, entries, "")
	if err != nil {
		b.Fatal(err)
	}
	modified := slices.Clone(entries)
	modified[0].ID = blob2
	nextTree, err := index.WriteTree(objects, modified, baseTree)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("WriteTree", func(b *testing.B) {
		for b.Loop() {
			if _, err := index.WriteTree(objects, modified, baseTree); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("DiffTrees", func(b *testing.B) {
		for b.Loop() {
			diffs, err := index.DiffTrees(objects, baseTree, nextTree)
			if err != nil || len(diffs) != 1 {
				b.Fatalf("DiffTrees: len=%d err=%v", len(diffs), err)
			}
		}
	})
}

func FuzzIndexDecode(f *testing.F) {
	f.Add([]byte("grove-index 1\n100644 ce013625030ba8dba906f756967f9e9ca394464a 6 0 \"a.txt\"\n"))
	f.Add([]byte("grove-index 2\nend 0 8868702d8a67576a6a5e4a8f49d2730e04a7d0a1\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		entries, err := index.Decode(data)
		if err == nil {
			encoded := index.Encode(entries)
			back, err := index.Decode(encoded)
			if err != nil {
				t.Fatalf("re-decode failed: %v", err)
			}
			if len(back) != len(entries) {
				t.Fatalf("length mismatch: %d vs %d", len(back), len(entries))
			}
		}
	})
}
