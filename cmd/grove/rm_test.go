package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/testutil"
)

func TestRmCachedUnlistsAndLeavesTheFile(t *testing.T) {
	p := newPair(t)
	p.write("a.txt", "a\n")
	p.write("dir/b.txt", "b\n")
	p.write("dir/c.txt", "c\n")
	p.add(".")

	// Paths are relative to the folder the command runs in.
	if res := p.grove.RunGroveIn(filepath.Join(p.grove.Dir, "dir"), "rm", "--cached", "b.txt", "../a.txt"); res.ExitCode != 0 {
		t.Fatal(res.Stderr)
	}
	if res := p.git.RunGitIn(filepath.Join(p.git.Dir, "dir"), "rm", "--cached", "b.txt", "../a.txt"); res.ExitCode != 0 {
		t.Fatal(res.Stderr)
	}
	if got := p.sameList(); strings.Join(got, " ") != "dir/c.txt" {
		t.Fatalf("listed %v", got)
	}
	for _, path := range []string{"a.txt", "dir/b.txt"} {
		p.grove.ReadFile(path)
	}
	assertNoLock(t, p.grove)
}

func TestRmCachedRefusesAndChangesNothing(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a.txt", []byte("a\n"))
	env.WriteFile("dir/b.txt", []byte("b\n"))
	env.WriteFile("loose.txt", []byte("l\n"))
	env.MustRunGrove("add", "a.txt", "dir")
	before := string(env.ReadFile(".grove/" + index.FileName))

	for _, args := range [][]string{
		{"rm"}, {"rm", "a.txt"}, {"rm", "--cached"}, {"rm", "--cached", "-r"}, {"rm", "--cached", ""},
		{"rm", "--cached", "a.txt", "loose.txt"}, {"rm", "--cached", "dir"}, {"rm", "--cached", "."},
		{"rm", "--cached", ".."},
	} {
		res := env.RunGrove(args...)
		if res.ExitCode == 0 || res.Stdout != "" || res.Stderr == "" {
			t.Errorf("grove %q: exit=%d stderr=%q", args, res.ExitCode, res.Stderr)
		}
		assertNoLock(t, env)
	}
	env.ReadFile("a.txt")
	if got := string(env.ReadFile(".grove/" + index.FileName)); got != before {
		t.Fatalf("list changed:\n%s", got)
	}

	env.WriteFile(".grove/lock", nil)
	res := env.RunGrove("rm", "--cached", "a.txt")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "locked") {
		t.Fatalf("expected a lock error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
}

func TestRmCachedThenCommit(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("gone.txt", []byte("g\n"))
	commitFile(env, "one\n", "first")
	env.MustRunGrove("add", "gone.txt")
	env.MustRunGrove("commit", "-m", "second")

	// The file is already deleted from disk; its line can still be removed.
	if err := os.Remove(filepath.Join(env.Dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	env.MustRunGrove("rm", "--cached", "gone.txt")
	env.MustRunGrove("commit", "-m", "third")
	if got := staged(env); got != "file.txt" {
		t.Fatalf("listed %q", got)
	}

	// Committing the removal of the last file is allowed.
	env.MustRunGrove("rm", "--cached", "file.txt")
	env.MustRunGrove("commit", "-m", "empty")
	if got := staged(env); got != "" {
		t.Fatalf("listed %q", got)
	}
}

func TestRmCachedAfterCaseOnlyRename(t *testing.T) {
	skipUnlessCaseIgnored(t)
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a", []byte("one\n"))
	env.MustRunGrove("add", "a")
	if err := os.Rename(filepath.Join(env.Dir, "a"), filepath.Join(env.Dir, "A")); err != nil {
		t.Fatal(err)
	}
	env.MustRunGrove("rm", "--cached", "A")
	if got := staged(env); got != "" {
		t.Fatalf("expected empty staging list, got %q", got)
	}
}
