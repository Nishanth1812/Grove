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
