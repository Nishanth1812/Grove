package object_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Nishanth1812/grove/internal/object"
)

func BenchmarkWriteReadSmallBlob(b *testing.B) {
	dir := b.TempDir()
	data := bytes.Repeat([]byte("grove object benchmark payload\n"), 32)
	id, err := object.Write(dir, object.TypeBlob, data)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		if _, err := object.Read(dir, id); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStreamBlob4MB(b *testing.B) {
	dir := b.TempDir()
	src := filepath.Join(b.TempDir(), "blob.bin")
	if err := os.WriteFile(src, bytes.Repeat([]byte("0123456789abcdef"), 256<<10), 0o644); err != nil {
		b.Fatal(err)
	}
	id, _, err := object.WriteFile(dir, src)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		if err := object.CopyBlob(dir, id, io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzObjectUnmarshal(f *testing.F) {
	f.Add([]byte("blob 5\x00hello"))
	f.Add([]byte("tree 0\x00"))
	f.Add([]byte("bad"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		obj, err := object.Unmarshal(raw)
		if err == nil {
			remarshaled, err := object.Marshal(obj.Type, obj.Data)
			if err != nil {
				t.Fatalf("Marshal failed for unmarshaled object: %v", err)
			}
			if !bytes.Equal(remarshaled, raw) {
				t.Fatalf("round-trip mismatch: got %x, want %x", remarshaled, raw)
			}
		}
	})
}

func FuzzDecodeTreeAndCommit(f *testing.F) {
	f.Add([]byte("100644 a.txt\x00" + string(make([]byte, 20))))
	f.Add([]byte("tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a@b> 1 +0000\ncommitter A <a@b> 1 +0000\n\nhi\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if entries, err := object.DecodeTree(data); err == nil {
			if _, err := object.EncodeTree(entries); err != nil {
				t.Fatalf("EncodeTree failed after DecodeTree succeeded: %v", err)
			}
		}
		if commit, err := object.DecodeCommit(data); err == nil {
			if _, err := object.EncodeCommit(commit); err != nil {
				t.Fatalf("EncodeCommit failed after DecodeCommit succeeded: %v", err)
			}
		}
	})
}
