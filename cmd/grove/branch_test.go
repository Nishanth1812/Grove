package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

func TestBranch(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")

	if out := env.MustRunGrove("branch").Stdout; out != "" {
		t.Fatalf("no branches yet, got %q", out)
	}
	res := env.RunGrove("branch", "early")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "no commits yet") {
		t.Fatalf("branch before first commit: exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	assertNoLock(t, env)

	c1 := commitFile(env, "one\n", "first")
	env.MustRunGrove("branch", "feature/login")
	assertNoLock(t, env)
	if got := string(env.ReadFile(".grove/refs/heads/feature/login")); got != c1+"\n" {
		t.Fatalf("new branch = %q, want %s", got, c1)
	}

	commitFile(env, "two\n", "second")
	if got := string(env.ReadFile(".grove/refs/heads/feature/login")); got != c1+"\n" {
		t.Fatalf("committing on main moved feature/login to %q", got)
	}
	if out := env.MustRunGrove("branch").Stdout; out != "  feature/login\n* main\n" {
		t.Fatalf("branch list = %q", out)
	}
	if out := env.MustRunGrove("rev-parse", "feature/login").Stdout; out != c1+"\n" {
		t.Fatalf("rev-parse feature/login = %q", out)
	}

	for _, args := range [][]string{{"branch", "main"}, {"branch", "a..b"}, {"branch", "-d"}, {"branch", "a", "b"}, {"rev-parse"}, {"rev-parse", "nope"}} {
		if res := env.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %v: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
		assertNoLock(t, env)
	}

	env.WriteFile(".grove/lock", nil)
	res = env.RunGrove("branch", "locked-out")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "locked") {
		t.Fatalf("expected a lock error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
}

func TestRealGitReadsGroveHistory(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	setCommitIdentity(env, "1700000000 +0530")

	commitFile(env, "one\n", "first")
	env.MustRunGrove("branch", "feature/login")
	env.WriteFile("dir/nested.txt", []byte("n\n"))
	env.MustRunGrove("add", "dir")
	last := commitFile(env, "two\n", "second")

	revs := []string{"HEAD", "main", "feature/login", last[:7]}
	groveIDs := make(map[string]string)
	for _, rev := range revs {
		groveIDs[rev] = env.MustRunGrove("rev-parse", rev).Stdout
	}
	groveBranches := env.MustRunGrove("branch").Stdout

	if err := os.Rename(filepath.Join(env.Dir, ".grove"), filepath.Join(env.Dir, ".git")); err != nil {
		t.Fatalf("rename: %v", err)
	}
	for _, rev := range revs {
		if got := env.MustRunGit("rev-parse", rev).Stdout; got != groveIDs[rev] {
			t.Errorf("rev-parse %s: grove=%q git=%q", rev, groveIDs[rev], got)
		}
	}
	if got := env.MustRunGit("branch").Stdout; got != groveBranches {
		t.Errorf("branch: grove=%q git=%q", groveBranches, got)
	}
	if got := env.MustRunGit("log", "--format=%s").Stdout; got != "second\nfirst\n" {
		t.Errorf("git log = %q", got)
	}
	env.MustRunGit("fsck", "--full", "--strict")
}

func TestDamagedHeadRefusesAndUnlocks(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a.txt", []byte("a\n"))
	blob := strings.TrimSpace(env.MustRunGrove("hash-object", "-w", "a.txt").Stdout)

	for _, head := range []string{"junk", "1234567890123456789012345678901234567890", blob} {
		env.WriteFile(".grove/HEAD", []byte(head+"\n"))
		for _, args := range [][]string{{"branch", "new"}, {"commit", "-m", "x"}} {
			if res := env.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
				t.Errorf("HEAD %q, grove %v: exit=%d stdout=%q", head, args, res.ExitCode, res.Stdout)
			}
			assertNoLock(t, env)
		}
		if got := string(env.ReadFile(".grove/HEAD")); got != head+"\n" {
			t.Fatalf("HEAD changed to %q", got)
		}
	}
}

func TestLogOfAnotherBranch(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	c1 := commitFile(env, "one\n", "first")
	env.MustRunGrove("branch", "old")
	c2 := commitFile(env, "two\n", "second")

	out := env.MustRunGrove("log", "old").Stdout
	if !strings.Contains(out, "commit "+c1) || strings.Contains(out, c2) {
		t.Fatalf("log old = %q", out)
	}
}

func TestBranchListShowsADetachedHead(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("a", []byte("a"))
	e.MustRunGrove("add", "a")
	e.MustRunGrove("commit", "-m", "m")
	id := output(e, "rev-parse", "HEAD")
	e.WriteFile(".grove/HEAD", []byte(id+"\n"))
	want := "* (HEAD detached at " + id[:7] + ")\n  main\n"
	if got := e.MustRunGrove("branch").Stdout; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
