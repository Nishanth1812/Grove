package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

func TestHashObjectMatchesRealGit(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")

	files := []struct {
		name string
		data []byte
	}{
		{name: "empty.txt", data: nil},
		{name: "text.txt", data: []byte("hello grove\nsecond line\n")},
		{name: "no-newline.txt", data: []byte("no trailing newline")},
		{name: "binary.bin", data: []byte{0x00, 0x01, 0x02, 0xff, 0xfe, '\r', '\n', 0x00, 0x80}},
	}

	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			env.WriteFile(f.name, f.data)

			gitID := strings.TrimSpace(env.MustRunGit("hash-object", f.name).Stdout)
			groveID := strings.TrimSpace(env.MustRunGrove("hash-object", f.name).Stdout)
			if groveID != gitID {
				t.Fatalf("hash-object %s = %q, git = %q", f.name, groveID, gitID)
			}

			// Without -w, the object must not be written to .grove/objects.
			objPath := filepath.Join(env.Dir, ".grove", "objects", groveID[:2], groveID[2:])
			if _, err := os.Stat(objPath); !os.IsNotExist(err) {
				t.Fatalf("expected no object file without -w, stat err = %v", err)
			}

			// With -w, the object must be written and return the same ID.
			writtenID := strings.TrimSpace(env.MustRunGrove("hash-object", "-w", f.name).Stdout)
			if writtenID != gitID {
				t.Fatalf("hash-object -w %s = %q, git = %q", f.name, writtenID, gitID)
			}
			if _, err := os.Stat(objPath); err != nil {
				t.Fatalf("expected stored object at %s: %v", objPath, err)
			}
		})
	}
}

func TestHashObjectErrors(t *testing.T) {
	t.Run("missing file argument", func(t *testing.T) {
		code, stdout, _ := runCLI(t, "hash-object")
		if code == 0 || stdout != "" {
			t.Fatalf("expected failure with empty stdout, got code=%d stdout=%q", code, stdout)
		}
	})

	t.Run("write outside repository fails", func(t *testing.T) {
		env := testutil.New(t)
		env.WriteFile("a.txt", []byte("hi\n"))

		res := env.RunGrove("hash-object", "-w", "a.txt")
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "not a Grove repository") {
			t.Fatalf("expected not-a-repo error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
		}
	})
}
