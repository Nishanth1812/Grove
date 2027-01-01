package oplog_test

import (
	"os"
	"testing"

	"github.com/Nishanth1812/grove/internal/oplog"
)

func FuzzOplogRead(f *testing.F) {
	f.Add([]byte("grove-undo 1\nstatus done\ncommand \"add a\"\ntime 1\nbefore head \"main\" -\nbefore index 1111111111111111111111111111111111111111\nafter head \"main\" -\nafter index 2222222222222222222222222222222222222222\nend\n"))
	f.Add([]byte("grove-undo 1\nend\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		r := newRepo(t)
		if err := os.MkdirAll(r.Path("undo"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.Path("undo", "1"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		rec, err := oplog.Read(r, 1)
		if err == nil {
			if err := oplog.Write(r, rec); err != nil {
				t.Fatalf("re-write failed: %v", err)
			}
			if _, err := oplog.Read(r, 1); err != nil {
				t.Fatalf("re-read failed: %v", err)
			}
		}
	})
}
