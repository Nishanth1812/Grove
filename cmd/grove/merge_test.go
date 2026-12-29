package main

import (
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

// both is a pair with the same commit identity and dates, so that the same work
// gives the same commit IDs.
func both(t *testing.T) pair {
	p := newPair(t)
	for _, env := range []*testutil.Env{p.grove, p.git} {
		setCommitIdentity(env, "1700000000 +0530")
	}
	p.git.MustRunGit("config", "core.autocrlf", "false")
	p.git.MustRunGit("symbolic-ref", "HEAD", "refs/heads/main")
	return p
}

// run does the same in both projects.
func (p pair) run(args ...string) {
	p.grove.T.Helper()
	p.grove.MustRunGrove(args...)
	p.git.MustRunGit(args...)
}

// commitAt commits the files written and removed since the last commit, dated
// so that history has an order.
func (p pair) commitAt(second, message string) {
	p.grove.T.Helper()
	for _, env := range []*testutil.Env{p.grove, p.git} {
		setCommitIdentity(env, "17000000"+second+" +0530")
	}
	p.add(".")
	p.commit(message)
}

func TestMergeBaseMatchesGit(t *testing.T) {
	p := both(t)
	same := func(a, b string) {
		t.Helper()
		got := output(p.grove, "merge-base", a, b)
		if want := strings.TrimSpace(p.git.MustRunGit("merge-base", a, b).Stdout); got != want {
			t.Errorf("merge-base %s %s: got %s, git %s", a, b, got, want)
		}
	}
	p.write("f", "1\n")
	p.commitAt("01", "one")
	p.run("branch", "side")
	p.write("f", "2\n")
	p.commitAt("02", "two")
	same("main", "side")
	p.run("checkout", "side")
	p.write("g", "3\n")
	p.commitAt("03", "three")
	same("main", "side")
	same("side", "main")
	same("HEAD", "side")

}

func TestMergeBaseMistakes(t *testing.T) {
	e := initEnv(t)
	for _, args := range [][]string{{"merge-base"}, {"merge-base", "a"}, {"merge-base", "HEAD", "HEAD"}, {"merge-base", "no", "such"}} {
		if res := e.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %q: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}
}
