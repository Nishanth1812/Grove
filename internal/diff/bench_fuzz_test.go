package diff_test

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/Nishanth1812/grove/internal/diff"
)

func BenchmarkDiffLines1K(b *testing.B) {
	var oldBuf, newBuf bytes.Buffer
	for i := range 1000 {
		fmt.Fprintf(&oldBuf, "line %04d: the quick brown fox jumps over the lazy dog\n", i)
		if i%100 == 50 {
			fmt.Fprintf(&newBuf, "line %04d: modified content here\n", i)
		} else {
			fmt.Fprintf(&newBuf, "line %04d: the quick brown fox jumps over the lazy dog\n", i)
		}
	}
	oldBytes, newBytes := oldBuf.Bytes(), newBuf.Bytes()
	b.ResetTimer()
	for b.Loop() {
		lines := diff.Lines(oldBytes, newBytes)
		if err := diff.Hunks(io.Discard, lines); err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzDiffLinesRoundTrip(f *testing.F) {
	f.Add([]byte("a\nb\nc\n"), []byte("a\nB\nc\nd\n"))
	f.Add([]byte(""), []byte("only new"))
	f.Add([]byte("no newline"), []byte("no newline 2"))
	f.Fuzz(func(t *testing.T, old, new []byte) {
		lines := diff.Lines(old, new)
		var gotOld, gotNew bytes.Buffer
		for _, l := range lines {
			switch l.Op {
			case ' ':
				gotOld.WriteString(l.Text)
				gotNew.WriteString(l.Text)
			case '-':
				gotOld.WriteString(l.Text)
			case '+':
				gotNew.WriteString(l.Text)
			default:
				t.Fatalf("unexpected diff op %q", l.Op)
			}
		}
		if !bytes.Equal(gotOld.Bytes(), old) {
			t.Fatalf("reconstructed old differs: got %q, want %q", gotOld.Bytes(), old)
		}
		if !bytes.Equal(gotNew.Bytes(), new) {
			t.Fatalf("reconstructed new differs: got %q, want %q", gotNew.Bytes(), new)
		}
	})
}
