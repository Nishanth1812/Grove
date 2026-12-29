package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

// commitAll stages everything, removals too, and commits it.
func commitAll(e *testutil.Env, message string) string {
	e.T.Helper()
	e.MustRunGrove("add", ".")
	return output(e, "commit", "-m", message)
}

// matches fails unless the folder holds exactly the files of HEAD's commit and
// status reports nothing else than untracked.
func matches(t *testing.T, e *testutil.Env, untracked string) {
	t.Helper()
	tree := output(e, "cat-file", "-p", "HEAD")
	tree = strings.Fields(tree)[1]
	want := map[string]string{}
	for _, line := range strings.Split(output(e, "ls-tree", "-r", tree), "\n") {
		if info, path, ok := strings.Cut(line, "\t"); ok {
			want[path] = strings.Fields(info)[2]
		}
	}
	for path, id := range want {
		if got := output(e, "hash-object", path); got != id {
			t.Errorf("%s holds %s, want %s", path, got, id)
		}
	}
	if got := output(e, "status", "--short"); got != untracked {
		t.Errorf("status after the switch:\n%s", got)
	}
}

func exists(e *testutil.Env, path string) bool {
	_, err := os.Lstat(filepath.Join(e.Dir, filepath.FromSlash(path)))
	return !errors.Is(err, os.ErrNotExist)
}

// twoBranches leaves a repository on main, with a branch other whose files
// differ in content, nesting, folder against file, letter case and more.
func twoBranches(t *testing.T) *testutil.Env {
	e := initEnv(t)
	for path, data := range map[string]string{"same": "s", "changed": "main", "file": "f", "folder/deep/a": "a", "onlymain/x": "x", "Case": "c"} {
		e.WriteFile(path, []byte(data))
	}
	commitAll(e, "main")
	e.MustRunGrove("checkout", "-b", "other")
	for _, path := range []string{"file", "folder", "onlymain", "Case"} {
		if err := os.RemoveAll(filepath.Join(e.Dir, path)); err != nil {
			t.Fatal(err)
		}
	}
	for path, data := range map[string]string{"changed": "other", "file/inside": "i", "folder": "now a file", "new/er/b": "b", "case": "c", "run.sh": "#!/bin/sh\n"} {
		e.WriteFile(path, []byte(data))
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(filepath.Join(e.Dir, "run.sh"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	commitAll(e, "other")
	e.MustRunGrove("checkout", "main")
	return e
}

func TestCheckoutMakesTheFolderMatchEachBranch(t *testing.T) {
	e := twoBranches(t)
	e.WriteFile("mine", []byte("untracked"))
	for _, c := range []struct {
		branch      string
		there, gone []string
	}{
		{"other", []string{"file/inside", "new/er/b", "run.sh"}, []string{"onlymain"}},
		{"main", []string{"folder/deep/a", "onlymain/x"}, []string{"new", "run.sh"}},
		{"other", []string{"file/inside"}, []string{"onlymain"}},
	} {
		if got := output(e, "checkout", c.branch); got != "Switched to branch '"+c.branch+"'" {
			t.Fatalf("said %q", got)
		}
		if got := string(e.ReadFile(".grove/HEAD")); got != "ref: refs/heads/"+c.branch+"\n" {
			t.Fatalf("HEAD = %q", got)
		}
		for _, p := range c.there {
			if !exists(e, p) {
				t.Errorf("%s: %s is missing", c.branch, p)
			}
		}
		for _, p := range c.gone {
			if exists(e, p) {
				t.Errorf("%s: %s is still there", c.branch, p)
			}
		}
		if got := string(e.ReadFile("mine")); got != "untracked" {
			t.Fatalf("mine = %q", got)
		}
		matches(t, e, "?? mine")
		assertNoLock(t, e)
	}
}

func TestCheckoutRefusesToLoseWork(t *testing.T) {
	for name, change := range map[string]func(e *testutil.Env){
		"edited file":      func(e *testutil.Env) { e.WriteFile("changed", []byte("edit")) },
		"edit elsewhere":   func(e *testutil.Env) { e.WriteFile("same", []byte("edit")) },
		"staged file":      func(e *testutil.Env) { e.WriteFile("added", []byte("a")); e.MustRunGrove("add", "added") },
		"deleted file":     func(e *testutil.Env) { os.Remove(filepath.Join(e.Dir, "same")) },
		"untracked in way": func(e *testutil.Env) { e.WriteFile("new/er/b", []byte("mine")) },
		"ignored in way": func(e *testutil.Env) {
			e.WriteFile(".groveignore", []byte("run.sh\n"))
			e.WriteFile("run.sh", []byte("mine"))
		},
		"untracked in folder": func(e *testutil.Env) { e.WriteFile("folder/mine", []byte("mine")) },
	} {
		t.Run(name, func(t *testing.T) {
			e := twoBranches(t)
			change(e)
			before := map[string]string{}
			for _, p := range []string{"changed", "same", "added", "new/er/b", "run.sh", "folder/mine", ".grove/grove-index"} {
				if exists(e, p) {
					before[p] = string(e.ReadFile(p))
				}
			}
			res := e.RunGrove("checkout", "other")
			if res.ExitCode == 0 || res.Stdout != "" {
				t.Fatalf("switched: %q %q", res.Stdout, res.Stderr)
			}
			for p, data := range before {
				if !exists(e, p) || string(e.ReadFile(p)) != data {
					t.Errorf("%s was changed", p)
				}
			}
			if got := string(e.ReadFile(".grove/HEAD")); got != "ref: refs/heads/main\n" || exists(e, ".grove/CHECKOUT") {
				t.Errorf("HEAD = %q", got)
			}
			assertNoLock(t, e)
		})
	}
}

func TestCheckoutNewBranchCommitAndMistakes(t *testing.T) {
	e := initEnv(t)
	// Before the first commit only the branch HEAD names can change.
	e.MustRunGrove("checkout", "-b", "trunk")
	if got := string(e.ReadFile(".grove/HEAD")); got != "ref: refs/heads/trunk\n" {
		t.Fatalf("HEAD = %q", got)
	}
	if res := e.RunGrove("checkout", "main"); res.ExitCode == 0 {
		t.Fatal("switched to a branch that does not exist")
	}

	e.WriteFile("a", []byte("1"))
	first := commitAll(e, "one")
	e.WriteFile("a", []byte("2"))
	second := commitAll(e, "two")

	// A new branch keeps what is not committed yet.
	e.WriteFile("a", []byte("edit"))
	if got := output(e, "checkout", "-b", "topic"); got != "Switched to a new branch 'topic'" {
		t.Fatalf("said %q", got)
	}
	if got := output(e, "rev-parse", "topic"); got != second || string(e.ReadFile("a")) != "edit" {
		t.Fatalf("topic = %s, a = %q", got, e.ReadFile("a"))
	}
	if got := output(e, "checkout", "topic"); got != "Already on 'topic'" {
		t.Fatalf("said %q", got)
	}
	// So does switching to a branch at the same commit.
	e.MustRunGrove("checkout", "trunk")
	if string(e.ReadFile("a")) != "edit" {
		t.Fatal("the edit is gone")
	}
	e.WriteFile("a", []byte("2"))

	if got := output(e, "checkout", first); got != "HEAD is now detached at "+first[:7] {
		t.Fatalf("said %q", got)
	}
	if string(e.ReadFile(".grove/HEAD")) != first+"\n" || string(e.ReadFile("a")) != "1" {
		t.Fatalf("HEAD = %q, a = %q", e.ReadFile(".grove/HEAD"), e.ReadFile("a"))
	}
	e.MustRunGrove("checkout", "HEAD") // stays where it is
	e.MustRunGrove("checkout", "trunk")
	if string(e.ReadFile("a")) != "2" {
		t.Fatal("trunk was not restored")
	}

	heads := output(e, "branch")
	for _, args := range [][]string{{"checkout"}, {"checkout", "nope"}, {"checkout", "-b"}, {"checkout", "-b", "topic"}, {"checkout", "-b", "a..b"}, {"checkout", "-x"}, {"checkout", "a", "b"}} {
		if res := e.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %q: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}
	if got := output(e, "branch"); got != heads || !slices.Contains(strings.Split(got, "\n"), "* trunk") {
		t.Fatalf("branches changed: %q", got)
	}
}
