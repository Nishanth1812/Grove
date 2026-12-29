package main

import (
	"os"
	"path/filepath"
	"strconv"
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

func TestCatFileAndGitInterop(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")

	cases := []struct {
		name string
		data []byte
	}{
		{name: "empty.txt", data: nil},
		{name: "hello.txt", data: []byte("hello from grove\n")},
		{name: "no-nl.txt", data: []byte("no final newline")},
		{name: "raw.bin", data: []byte{0x00, 0x05, '\r', '\n', 0xfe, 0xff, 0x00}},
	}

	ids := make(map[string]string, len(cases))
	for _, tc := range cases {
		env.WriteFile(tc.name, tc.data)
		id := strings.TrimSpace(env.MustRunGrove("hash-object", "-w", tc.name).Stdout)
		ids[tc.name] = id

		// Check -p (full and short ID), -t, and -s via Grove.
		if got := env.MustRunGrove("cat-file", "-p", id).Stdout; got != string(tc.data) {
			t.Fatalf("cat-file -p %s: got %x, want %x", tc.name, []byte(got), tc.data)
		}
		if got := env.MustRunGrove("cat-file", "-p", id[:7]).Stdout; got != string(tc.data) {
			t.Fatalf("cat-file -p short %s: got %x, want %x", tc.name, []byte(got), tc.data)
		}
		if got := env.MustRunGrove("cat-file", "-t", id).Stdout; got != "blob\n" {
			t.Fatalf("cat-file -t %s: got %q, want %q", tc.name, got, "blob\n")
		}
		wantSize := strconv.Itoa(len(tc.data)) + "\n"
		if got := env.MustRunGrove("cat-file", "-s", id).Stdout; got != wantSize {
			t.Fatalf("cat-file -s %s: got %q, want %q", tc.name, got, wantSize)
		}
	}

	// Rename .grove to .git and verify real Git reads every stored object identically.
	if err := os.Rename(filepath.Join(env.Dir, ".grove"), filepath.Join(env.Dir, ".git")); err != nil {
		t.Fatalf("rename .grove to .git: %v", err)
	}

	for _, tc := range cases {
		id := ids[tc.name]
		if got := env.MustRunGit("cat-file", "-p", id).Stdout; got != string(tc.data) {
			t.Fatalf("git cat-file -p %s: got %x, want %x", tc.name, []byte(got), tc.data)
		}
		if got := env.MustRunGit("cat-file", "-t", id).Stdout; got != "blob\n" {
			t.Fatalf("git cat-file -t %s: got %q, want %q", tc.name, got, "blob\n")
		}
		wantSize := strconv.Itoa(len(tc.data)) + "\n"
		if got := env.MustRunGit("cat-file", "-s", id).Stdout; got != wantSize {
			t.Fatalf("git cat-file -s %s: got %q, want %q", tc.name, got, wantSize)
		}
	}
}

func TestCatFileErrors(t *testing.T) {
	for _, args := range [][]string{
		{"cat-file"},
		{"cat-file", "e69de29"},
		{"cat-file", "-p"},
		{"cat-file", "-p", "-t", "e69de29"},
	} {
		code, stdout, _ := runCLI(t, args...)
		if code == 0 || stdout != "" {
			t.Errorf("grove %v: expected failure with empty stdout, got code=%d stdout=%q", args, code, stdout)
		}
	}

	t.Run("missing object fails", func(t *testing.T) {
		env := testutil.New(t)
		env.MustRunGrove("init")
		res := env.RunGrove("cat-file", "-p", "1234567890abcdef1234567890abcdef12345678")
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "not found") {
			t.Fatalf("expected not-found error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
		}
	})
}

func TestCatFileShowsTreesAndTakesNames(t *testing.T) {
	p := newPair(t)
	p.write("a.txt", "hello\n")
	p.write("d/b.txt", "b\n")
	p.add(".")
	p.grove.MustRunGrove("commit", "-m", "m")
	tree := output(p.grove, "write-tree")
	p.git.MustRunGit("write-tree")
	if g, w := p.grove.MustRunGrove("cat-file", "-p", tree).Stdout, p.git.MustRunGit("cat-file", "-p", tree).Stdout; g != w {
		t.Errorf("tree: %q, git %q", g, w)
	}
	if got := output(p.grove, "cat-file", "-t", "HEAD"); got != "commit" {
		t.Errorf("HEAD type = %q", got)
	}
	if got := output(p.grove, "cat-file", "-t", "main"); got != "commit" {
		t.Errorf("main type = %q", got)
	}
}
