package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

type testFile struct {
	path string
	data []byte
	exec bool
}

func writeTestFiles(t *testing.T, env *testutil.Env, files []testFile) {
	t.Helper()
	for _, f := range files {
		env.WriteFile(f.path, f.data)
		if f.exec && runtime.GOOS != "windows" {
			full := filepath.Join(env.Dir, filepath.FromSlash(f.path))
			if err := os.Chmod(full, 0o755); err != nil {
				t.Fatalf("chmod %s: %v", f.path, err)
			}
		}
	}
}

func TestWriteTreeMatchesRealGit(t *testing.T) {
	cases := []struct {
		name  string
		files []testFile
	}{
		{
			name:  "empty project",
			files: nil,
		},
		{
			name: "flat folder with spaces and unicode",
			files: []testFile{
				{path: "README.md", data: []byte("# Grove\n")},
				{path: "hello world.txt", data: []byte("spaces work\n")},
				{path: "café.txt", data: []byte("unicode works")},
			},
		},
		{
			name: "nested folders and foo.txt beside foo dir",
			files: []testFile{
				{path: "foo.txt", data: []byte("file named foo.txt\n")},
				{path: "foo/bar.txt", data: []byte("inside foo dir\n")},
				{path: "foo/sub/deep.txt", data: []byte("deep file\n")},
				{path: "alpha/one.txt", data: []byte("one\n")},
			},
		},
		{
			name: "executable file",
			files: []testFile{
				{path: "script.sh", data: []byte("#!/bin/sh\necho ok\n"), exec: true},
				{path: "notes.txt", data: []byte("plain\n")},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			groveEnv := testutil.New(t)
			gitEnv := testutil.New(t)

			groveEnv.MustRunGrove("init")
			gitEnv.MustRunGit("init")

			writeTestFiles(t, groveEnv, tc.files)
			writeTestFiles(t, gitEnv, tc.files)

			// Ensure an empty folder does not change either result.
			if err := os.MkdirAll(filepath.Join(groveEnv.Dir, "empty-dir"), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.MkdirAll(filepath.Join(gitEnv.Dir, "empty-dir"), 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}

			gitEnv.MustRunGit("add", "-A")
			groveEnv.MustRunGrove("add", ".")
			gitTree := strings.TrimSpace(gitEnv.MustRunGit("write-tree").Stdout)
			groveTree := strings.TrimSpace(groveEnv.MustRunGrove("write-tree").Stdout)

			if groveTree != gitTree {
				t.Fatalf("grove write-tree = %q, git write-tree = %q", groveTree, gitTree)
			}
		})
	}
}

func TestWriteTreeFromSubfolderAndErrors(t *testing.T) {
	t.Run("from subfolder snapshots whole repo", func(t *testing.T) {
		env := testutil.New(t)
		env.MustRunGrove("init")
		env.WriteFile("top.txt", []byte("top\n"))
		env.WriteFile("a/b/nested.txt", []byte("nested\n"))
		env.MustRunGrove("add", ".")

		rootTree := strings.TrimSpace(env.MustRunGrove("write-tree").Stdout)
		subTree := strings.TrimSpace(env.RunGroveIn(filepath.Join(env.Dir, "a", "b"), "write-tree").Stdout)
		if subTree != rootTree {
			t.Fatalf("write-tree from subfolder = %q, from root = %q", subTree, rootTree)
		}
	})

	t.Run("extra args rejected", func(t *testing.T) {
		code, stdout, _ := runCLI(t, "write-tree", "extra")
		if code == 0 || stdout != "" {
			t.Fatalf("expected failure with empty stdout, got code=%d stdout=%q", code, stdout)
		}
	})

	t.Run("outside repository fails", func(t *testing.T) {
		env := testutil.New(t)
		res := env.RunGrove("write-tree")
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "not a Grove repository") {
			t.Fatalf("expected not-a-repo error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
		}
	})
}

func TestLsTreeMatchesRealGit(t *testing.T) {
	files := []testFile{
		{path: "foo.txt", data: []byte("file\n")},
		{path: "foo/bar.txt", data: []byte("bar\n")},
		{path: "foo/sub/deep.txt", data: []byte("deep\n")},
		{path: "hello world.txt", data: []byte("spaces\n")},
		{path: "keep/untouched.txt", data: []byte("stays same\n")},
		{path: "script.sh", data: []byte("#!/bin/sh\n"), exec: true},
	}

	groveEnv := testutil.New(t)
	gitEnv := testutil.New(t)
	groveEnv.MustRunGrove("init")
	gitEnv.MustRunGit("init")

	writeTestFiles(t, groveEnv, files)
	writeTestFiles(t, gitEnv, files)

	gitEnv.MustRunGit("add", "-A")
	groveEnv.MustRunGrove("add", ".")
	gitTree := strings.TrimSpace(gitEnv.MustRunGit("write-tree").Stdout)
	groveTree := strings.TrimSpace(groveEnv.MustRunGrove("write-tree").Stdout)
	if groveTree != gitTree {
		t.Fatalf("tree ID mismatch: grove=%s git=%s", groveTree, gitTree)
	}

	// Non-recursive ls-tree must match Git line-for-line.
	gitOut := gitEnv.MustRunGit("ls-tree", gitTree).Stdout
	groveOut := groveEnv.MustRunGrove("ls-tree", groveTree).Stdout
	if groveOut != gitOut {
		t.Fatalf("ls-tree mismatch:\ngrove:\n%s\ngit:\n%s", groveOut, gitOut)
	}

	// Short tree ID prefix must produce identical output.
	if shortOut := groveEnv.MustRunGrove("ls-tree", groveTree[:7]).Stdout; shortOut != groveOut {
		t.Fatalf("ls-tree short ID mismatch:\ngot:\n%s\nwant:\n%s", shortOut, groveOut)
	}

	// Recursive ls-tree -r must match Git line-for-line.
	gitRec := gitEnv.MustRunGit("ls-tree", "-r", gitTree).Stdout
	groveRec := groveEnv.MustRunGrove("ls-tree", "-r", groveTree).Stdout
	if groveRec != gitRec {
		t.Fatalf("ls-tree -r mismatch:\ngrove:\n%s\ngit:\n%s", groveRec, gitRec)
	}

	// Edit one deeply nested file: only the "foo" subtree line changes, "keep" stays identical.
	groveEnv.WriteFile("foo/sub/deep.txt", []byte("deep v2\n"))
	groveEnv.MustRunGrove("add", ".")
	groveTree2 := strings.TrimSpace(groveEnv.MustRunGrove("write-tree").Stdout)
	groveOut2 := groveEnv.MustRunGrove("ls-tree", groveTree2).Stdout

	var keepLine1, keepLine2, fooLine1, fooLine2 string
	for _, line := range strings.Split(strings.TrimSpace(groveOut), "\n") {
		if strings.HasSuffix(line, "\tkeep") {
			keepLine1 = line
		}
		if strings.HasSuffix(line, "\tfoo") {
			fooLine1 = line
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(groveOut2), "\n") {
		if strings.HasSuffix(line, "\tkeep") {
			keepLine2 = line
		}
		if strings.HasSuffix(line, "\tfoo") {
			fooLine2 = line
		}
	}
	if keepLine1 == "" || keepLine1 != keepLine2 {
		t.Fatalf("expected untouched 'keep' tree to stay identical:\nbefore: %q\nafter:  %q", keepLine1, keepLine2)
	}
	if fooLine1 == "" || fooLine1 == fooLine2 {
		t.Fatalf("expected modified 'foo' tree to change:\nbefore: %q\nafter:  %q", fooLine1, fooLine2)
	}
}

func TestLsTreeErrors(t *testing.T) {
	for _, args := range [][]string{{"ls-tree"}, {"ls-tree", "-r"}, {"ls-tree", "a", "b"}} {
		code, stdout, _ := runCLI(t, args...)
		if code == 0 || stdout != "" {
			t.Errorf("grove %v: expected failure with empty stdout, got code=%d stdout=%q", args, code, stdout)
		}
	}

	t.Run("blob ID rejected", func(t *testing.T) {
		env := testutil.New(t)
		env.MustRunGrove("init")
		env.WriteFile("a.txt", []byte("not a tree\n"))
		blobID := strings.TrimSpace(env.MustRunGrove("hash-object", "-w", "a.txt").Stdout)

		res := env.RunGrove("ls-tree", blobID)
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "not a tree") {
			t.Fatalf("expected not-a-tree error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
		}
	})
}
