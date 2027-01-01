package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
	"github.com/Nishanth1812/grove/internal/worktree"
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
	t.Parallel()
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
	t.Parallel()
	e := initEnv(t)
	for _, args := range [][]string{{"merge-base"}, {"merge-base", "a"}, {"merge-base", "HEAD", "HEAD"}, {"merge-base", "no", "such"}} {
		if res := e.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %q: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}
}

// sides makes two branches from one commit: each file of base, then what main
// and side each write over it. A content of "-" deletes the file.
func sides(t *testing.T, base, main, side map[string]string) pair {
	p := both(t)
	p.git.MustRunGit("config", "merge.conflictStyle", "diff3")
	// Deletions go first: a file must be gone before its folder is written.
	write := func(files map[string]string) {
		for path, data := range files {
			if data == "-" {
				p.remove(path)
			}
		}
		for path, data := range files {
			if data != "-" {
				p.write(path, data)
			}
		}
	}
	write(base)
	p.commitAt("01", "base")
	p.run("branch", "side")
	p.run("checkout", "side")
	write(side)
	p.commitAt("02", "on side")
	p.run("checkout", "main")
	write(main)
	if len(main) > 0 {
		p.commitAt("03", "on main")
	}
	for _, env := range []*testutil.Env{p.grove, p.git} {
		setCommitIdentity(env, "1700000009 +0530")
	}
	return p
}

// same checks that both projects hold the same files, staging list, status and
// current commit.
func (p pair) same(what string) {
	p.grove.T.Helper()
	t := p.grove.T
	if got, want := snapshot(t, p.grove.Dir), snapshot(t, p.git.Dir); !maps.Equal(got, want) {
		t.Errorf("%s: folders differ\ngrove %v\ngit   %v", what, got, want)
	}
	for _, args := range [][]string{{"status", "--short"}, {"rev-parse", "HEAD"}} {
		git := args
		if args[0] == "status" {
			git = []string{"status", "--porcelain", "--no-renames"}
		}
		if got, want := p.grove.MustRunGrove(args...).Stdout, p.git.MustRunGit(git...).Stdout; got != want {
			t.Errorf("%s: %s differs\ngrove %q\ngit   %q", what, args[0], got, want)
		}
	}
}

const poem = "one\ntwo\nthree\nfour\nfive\nsix\nseven\n"

// cleanMerges are merges that Git settles by itself. main is nil where the
// merge is a fast-forward.
var cleanMerges = func() map[string]struct{ base, main, side map[string]string } {
	first := strings.Replace(poem, "one", "ONE", 1)
	last := strings.Replace(poem, "seven", "SEVEN", 1)
	return map[string]struct{ base, main, side map[string]string }{
		"fast-forward":      {map[string]string{"f": poem, "gone": "g"}, nil, map[string]string{"f": first, "gone": "-", "d/new": "n"}},
		"different files":   {map[string]string{"a": "a", "b": "b", "gone": "g"}, map[string]string{"a": "A"}, map[string]string{"b": "B", "gone": "-", "d/new": "n"}},
		"different lines":   {map[string]string{"f": poem}, map[string]string{"f": first}, map[string]string{"f": last}},
		"file to folder":    {map[string]string{"x": "x", "a": "a"}, map[string]string{"a": "A"}, map[string]string{"x": "-", "x/inside": "i"}},
		"both the same way": {map[string]string{"f": poem, "a": "a"}, map[string]string{"f": first, "a": "A"}, map[string]string{"f": first}},
	}
}()

func TestMergeMatchesGit(t *testing.T) {
	t.Parallel()
	for name, c := range cleanMerges {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := sides(t, c.base, c.main, c.side)
			p.run("merge", "side")
			p.same("after the merge")
			assertNoMerge(t, p.grove)
		})
	}
}

func assertNoMerge(t *testing.T, e *testutil.Env) {
	t.Helper()
	for _, name := range []string{"MERGE_HEAD", "MERGE_CONFLICTS", "CHECKOUT"} {
		if exists(e, ".grove/"+name) {
			t.Errorf("%s is left", name)
		}
	}
	assertNoLock(t, e)
}

// Every kind of conflict, with one change that combines.
var (
	conflictBase = map[string]string{"same line": poem, "we delete": "d\n", "they delete": "e\n", "clean": poem, "bin": "a\x00"}
	conflictMain = map[string]string{"same line": "mine\n" + poem, "we delete": "-", "they delete": "mine\n", "clean": "ONE\n" + poem, "added": "m\n", "bin": "b\x00"}
	conflictSide = map[string]string{"same line": "theirs\n" + poem, "we delete": "theirs\n", "they delete": "-", "clean": poem + "eight\n", "added": "s\n", "bin": "c\x00"}
)

// conflicted is a merge that stops on every kind of conflict, with one change
// that combines.
func conflicted(t *testing.T) pair {
	p := sides(t, conflictBase, conflictMain, conflictSide)
	if res := p.grove.RunGrove("merge", "side"); res.ExitCode == 0 || !strings.Contains(res.Stdout, "CONFLICT") {
		t.Fatalf("expected conflicts: %d %q %q", res.ExitCode, res.Stdout, res.Stderr)
	}
	if res := p.git.RunGit("merge", "side"); res.ExitCode == 0 {
		t.Fatal("Git merged it cleanly")
	}
	return p
}

func TestMergeConflictsMatchGit(t *testing.T) {
	t.Parallel()
	p := conflicted(t)
	p.same("in conflict")

	// Nothing else may start or finish while there are conflicts.
	for _, args := range [][]string{{"commit", "-m", "no"}, {"commit"}, {"merge", "side"}, {"checkout", "side"}, {"checkout", "-b", "new"}} {
		if res := p.grove.RunGrove(args...); res.ExitCode == 0 {
			t.Errorf("grove %q worked during the merge", args)
		}
	}
	long := output(p.grove, "status")
	for _, want := range []string{"have conflicts", "both modified:   same line", "both added:      added", "deleted by us:   we delete", "deleted by them: they delete"} {
		if !strings.Contains(long, want) {
			t.Errorf("status lacks %q:\n%s", want, long)
		}
	}

	resolved := map[string]string{"same line": "both\n" + poem, "added": "both\n", "bin": "d\x00", "we delete": "-", "they delete": "kept\n"}
	for path, data := range resolved {
		if data == "-" {
			p.remove(path)
		} else {
			p.write(path, data)
		}
	}
	p.run("add", ".")
	if got := output(p.grove, "status"); !strings.Contains(got, "All conflicts are fixed") {
		t.Errorf("status:\n%s", got)
	}
}

func TestMergeCommitMatchesGit(t *testing.T) {
	t.Parallel()
	p := conflicted(t)
	for _, path := range []string{"same line", "added", "bin", "we delete"} {
		p.write(path, "resolved\n")
		p.run("add", path)
	}
	p.run("rm", "--cached", "they delete")
	p.remove("they delete")
	p.grove.MustRunGrove("commit")
	// --no-edit would add a comment listing the conflicts.
	p.git.MustRunGit("commit", "-q", "-m", "Merge branch 'side'")
	p.same("after the commit")
	assertNoMerge(t, p.grove)
	if got := output(p.grove, "cat-file", "-p", "HEAD"); strings.Count(got, "\nparent ") != 2 {
		t.Errorf("commit:\n%s", got)
	}
	// A history with a merge in it has a common ancestor as Git sees it.
	for _, pair := range [][2]string{{"main", "side"}, {"side", "main"}} {
		if got, want := output(p.grove, "merge-base", pair[0], pair[1]), strings.TrimSpace(p.git.MustRunGit("merge-base", pair[0], pair[1]).Stdout); got != want {
			t.Errorf("merge-base %v: got %s, git %s", pair, got, want)
		}
	}
	p.run("merge", "side") // already up to date
	p.same("merging again")
}

func TestMergeAbort(t *testing.T) {
	t.Parallel()
	p := conflicted(t)
	p.git.MustRunGit("merge", "--abort")
	before := snapshot(t, p.git.Dir)

	// Work done while resolving is kept, and said where.
	p.grove.WriteFile("same line", []byte("my half fix\n"))
	p.grove.WriteFile("bin", []byte("my pick\x00"))
	p.grove.MustRunGrove("add", "bin")
	p.grove.WriteFile("mine", []byte("untracked\n"))
	got := output(p.grove, "merge", "--abort")
	for _, data := range []string{"my half fix\n", "my pick\x00"} {
		p.grove.WriteFile("probe", []byte(data))
		if id := output(p.grove, "hash-object", "probe"); !strings.Contains(got, id) || output(p.grove, "cat-file", "-t", id) != "blob" {
			t.Errorf("%q was not kept: %s", data, got)
		}
	}
	for _, name := range []string{"probe", "mine"} {
		if err := os.Remove(filepath.Join(p.grove.Dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if now := snapshot(t, p.grove.Dir); !maps.Equal(now, before) {
		t.Errorf("after abort:\ngrove %v\ngit   %v", now, before)
	}
	p.same("after abort")
	assertNoMerge(t, p.grove)
	if res := p.grove.RunGrove("merge", "--abort"); res.ExitCode == 0 {
		t.Error("abort without a merge worked")
	}
}

// A merge cut short while writing files can be finished or undone.
func TestMergeCutShort(t *testing.T) {
	t.Parallel()
	cut := func(t *testing.T) pair {
		p := conflicted(t)
		// As if it stopped partway: one file written, one not yet, and the
		// switch still on record.
		theirs := output(p.grove, "rev-parse", "side")
		p.grove.WriteFile(".grove/CHECKOUT", []byte(theirs+"\n"))
		p.grove.WriteFile("same line", []byte("mine\n"+poem))
		if err := os.Remove(filepath.Join(p.grove.Dir, "added")); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("finish", func(t *testing.T) {
		t.Parallel()
		p := cut(t)
		for _, args := range [][]string{{"commit", "-m", "x"}, {"add", "."}, {"checkout", "main"}, {"merge", "main"}} {
			if res := p.grove.RunGrove(args...); res.ExitCode == 0 {
				t.Errorf("grove %q worked", args)
			}
		}
		if got := output(p.grove, "status"); !strings.Contains(got, "cut short") {
			t.Errorf("status:\n%s", got)
		}
		p.grove.RunGrove("merge", "side")
		p.same("finished")
	})
	t.Run("undo", func(t *testing.T) {
		t.Parallel()
		p := cut(t)
		p.grove.MustRunGrove("merge", "--abort")
		p.git.MustRunGit("merge", "--abort")
		p.same("undone")
		assertNoMerge(t, p.grove)
	})
	// Left behind after HEAD had moved, the records mean nothing.
	t.Run("stale", func(t *testing.T) {
		t.Parallel()
		p := sides(t, map[string]string{"f": "1"}, nil, map[string]string{"f": "2"})
		old := output(p.grove, "rev-parse", "HEAD")
		p.run("merge", "side")
		head := output(p.grove, "rev-parse", "HEAD")
		p.grove.WriteFile(".grove/MERGE_HEAD", []byte(head+"\n"+old+"\nside\nm\n"))
		p.grove.WriteFile(".grove/CHECKOUT", []byte(head+"\n"))
		p.grove.MustRunGrove("add", ".")
		assertNoMerge(t, p.grove)
	})
}

func TestMergeRefuses(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T, p pair, name, why string) {
		t.Helper()
		before := snapshot(t, p.grove.Dir)
		res := p.grove.RunGrove("merge", name)
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, why) {
			t.Errorf("merge %s: exit=%d stderr=%q, want %q", name, res.ExitCode, res.Stderr, why)
		}
		if now := snapshot(t, p.grove.Dir); !maps.Equal(now, before) {
			t.Errorf("a refused merge changed the folder: %v", now)
		}
		assertNoMerge(t, p.grove)
	}
	start := func() pair {
		return sides(t, map[string]string{"f": "1"}, map[string]string{"m": "m"}, map[string]string{"f": "2", "new": "n"})
	}
	t.Run("uncommitted change", func(t *testing.T) {
		t.Parallel()
		p := start()
		p.grove.WriteFile("m", []byte("edited"))
		refused(t, p, "side", "not committed")
	})
	t.Run("staged change", func(t *testing.T) {
		t.Parallel()
		p := start()
		p.grove.WriteFile("staged", []byte("s"))
		p.grove.MustRunGrove("add", "staged")
		refused(t, p, "side", "not committed")
	})
	t.Run("untracked file in the way", func(t *testing.T) {
		t.Parallel()
		p := start()
		p.grove.WriteFile("new", []byte("mine"))
		refused(t, p, "side", "untracked")
	})
	t.Run("file against folder", func(t *testing.T) {
		t.Parallel()
		p := sides(t, map[string]string{"f": "1"}, map[string]string{"d": "file"}, map[string]string{"d/inside": "x"})
		refused(t, p, "side", "folder on the other")
	})
	t.Run("unrelated history", func(t *testing.T) {
		t.Parallel()
		p := start()
		tree := output(p.grove, "write-tree")
		id := output(p.grove, "commit-tree", tree, "-m", "alone")
		p.grove.WriteFile(".grove/refs/heads/alone", []byte(id+"\n"))
		refused(t, p, "alone", "no history")
		if res := p.grove.RunGrove("merge-base", "main", "alone"); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("merge-base of unrelated: %d %q", res.ExitCode, res.Stdout)
		}
	})
	t.Run("mistakes", func(t *testing.T) {
		t.Parallel()
		p := start()
		refused(t, p, "nope", "unknown revision")
		refused(t, p, "--hard", "usage")
		refused(t, p, output(p.grove, "hash-object", "f"), "")
		e := initEnv(t)
		if res := e.RunGrove("merge", "main"); res.ExitCode == 0 {
			t.Error("merge before the first commit worked")
		}
	})
}

// The merge commit is worded as Git words it, so it gets the same ID.
func TestMergeMessagesMatchGit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		onto  []string // run before merging
		named func(pair) string
	}{
		"into a branch":   {[]string{"checkout", "-b", "topic"}, func(pair) string { return "side" }},
		"a commit":        {nil, func(p pair) string { return output(p.grove, "rev-parse", "side") }},
		"a detached HEAD": {[]string{"checkout", "HEAD_ID"}, func(pair) string { return "side" }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := sides(t, map[string]string{"a": "a"}, map[string]string{"a": "A"}, map[string]string{"b": "b"})
			if len(c.onto) > 0 {
				args := slices.Clone(c.onto)
				if args[len(args)-1] == "HEAD_ID" {
					args[len(args)-1] = output(p.grove, "rev-parse", "HEAD")
				}
				p.run(args...)
			}
			p.run("merge", c.named(p))
			p.same("after the merge")
		})
	}
}

// A fast-forward cut short after its files were written is finished by running
// it again, even if the branch has since moved: the commit's ID still names it.
func TestFastForwardCutShort(t *testing.T) {
	t.Parallel()
	p := sides(t, map[string]string{"f": "1"}, nil, map[string]string{"f": "2", "n": "n"})
	old, theirs := output(p.grove, "rev-parse", "main"), output(p.grove, "rev-parse", "side")
	p.grove.WriteFile(".grove/MERGE_HEAD", []byte(theirs+"\n"+old+"\nside\nMerge branch 'side'\n"))
	p.grove.WriteFile(".grove/CHECKOUT", []byte(theirs+"\n"))
	p.grove.WriteFile("f", []byte("2"))
	p.grove.WriteFile(".grove/refs/heads/side", []byte(old+"\n"))

	res := p.grove.RunGrove("merge", "side")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "grove merge "+theirs[:7]) {
		t.Fatalf("moved branch: exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	p.grove.MustRunGrove("merge", theirs[:7])
	if got := output(p.grove, "rev-parse", "main"); got != theirs {
		t.Errorf("main is %s, want %s", got, theirs)
	}
	if got := output(p.grove, "status", "--short"); got != "" {
		t.Errorf("status: %q", got)
	}
	assertNoMerge(t, p.grove)
}

// A merge record that names a commit which is not there must not be committed,
// and abort must still get the user out.
func TestMergeRecordWithAMissingCommit(t *testing.T) {
	t.Parallel()
	p := conflicted(t)
	head, missing := output(p.grove, "rev-parse", "HEAD"), strings.Repeat("1", 40)
	p.grove.WriteFile(".grove/MERGE_HEAD", []byte(missing+"\n"+head+"\nside\nm\n"))
	p.grove.WriteFile(".grove/MERGE_CONFLICTS", []byte("\n"))
	p.grove.WriteFile("same line", []byte("my half fix\n"))
	if res := p.grove.RunGrove("commit"); res.ExitCode == 0 || output(p.grove, "rev-parse", "HEAD") != head {
		t.Fatalf("committed a missing parent: %d %q", res.ExitCode, res.Stdout)
	}
	got := output(p.grove, "merge", "--abort")
	if !strings.Contains(got, "your version of same line is kept") {
		t.Errorf("abort: %s", got)
	}
	p.git.MustRunGit("merge", "--abort")
	p.same("after abort")
	assertNoMerge(t, p.grove)

	p.grove.WriteFile(".grove/MERGE_HEAD", []byte("junk\n"))
	if res := p.grove.RunGrove("merge", "--abort"); !strings.Contains(res.Stderr, "delete it") {
		t.Errorf("damaged record: %q", res.Stderr)
	}
}

func TestMergeResolvingAPathThatChanged(t *testing.T) {
	t.Parallel()
	t.Run("renamed by letter case", func(t *testing.T) {
		t.Parallel()
		p := conflicted(t)
		if !worktree.FoldsCase(filepath.Join(p.grove.Dir, ".grove")) {
			t.Skip("this disk tells letter cases apart")
		}
		if err := os.Rename(filepath.Join(p.grove.Dir, "same line"), filepath.Join(p.grove.Dir, "SAME LINE")); err != nil {
			t.Fatal(err)
		}
		p.grove.MustRunGrove("add", "SAME LINE")
		if got := output(p.grove, "status", "--short"); strings.Contains(got, "UU \"same line\"") {
			t.Errorf("still in conflict:\n%s", got)
		}
	})
	t.Run("replaced by a link", func(t *testing.T) {
		t.Parallel()
		p := conflicted(t)
		if err := os.Remove(filepath.Join(p.grove.Dir, "same line")); err != nil {
			t.Fatal(err)
		}
		linkFolder(t, t.TempDir(), filepath.Join(p.grove.Dir, "same line"))
		p.grove.MustRunGrove("add", ".")
		if got := output(p.grove, "status", "--short"); !strings.Contains(got, "UU \"same line\"") {
			t.Errorf("the conflict was dropped:\n%s", got)
		}
	})
}

// If something else moves HEAD, the user is told before anything is committed.
func TestMergeHeadMovedElsewhere(t *testing.T) {
	t.Parallel()
	p := conflicted(t)
	base := strings.TrimSpace(p.git.MustRunGit("merge-base", "main", "side").Stdout)
	p.grove.WriteFile(".grove/refs/heads/main", []byte(base+"\n"))
	res := p.grove.RunGrove("add", ".")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "HEAD has moved") {
		t.Fatalf("exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	assertNoMerge(t, p.grove)
	p.grove.MustRunGrove("add", ".") // said once, and then the user decides
}

func TestMergeAbortNamesWhatWasStaged(t *testing.T) {
	t.Parallel()
	p := conflicted(t)
	p.grove.WriteFile("same line", []byte("staged answer\n"))
	id := output(p.grove, "hash-object", "same line")
	p.grove.MustRunGrove("add", "same line")
	p.grove.WriteFile("same line", []byte("edited again\n"))
	if got := output(p.grove, "merge", "--abort"); !strings.Contains(got, id) {
		t.Errorf("the staged version is not named:\n%s", got)
	}
}

// crissCross leaves two branches that have each merged the other, so that they
// have two equally good common ancestors. resolve is written where those merges
// conflict.
func crissCross(t *testing.T, base, main, side map[string]string, onMain, onSide map[string]string) pair {
	p := sides(t, base, main, side)
	p.run("branch", "main-before")
	merge := func(branch, date string, resolve map[string]string) {
		for _, env := range []*testutil.Env{p.grove, p.git} {
			setCommitIdentity(env, "17000000"+date+" +0530")
		}
		res := p.grove.RunGrove("merge", branch)
		p.git.RunGit("merge", "-q", "--no-edit", branch)
		if res.ExitCode == 0 {
			return
		}
		for path, data := range resolve {
			p.write(path, data)
			p.run("add", path)
		}
		p.grove.MustRunGrove("commit")
		message := "Merge branch '" + branch + "'"
		if branch != "side" {
			message += " into side"
		}
		p.git.MustRunGit("commit", "-q", "-m", message)
	}
	merge("side", "10", onMain)
	p.run("checkout", "side")
	merge("main-before", "11", onSide)
	p.run("checkout", "main")
	p.same("after both merged each other")
	return p
}

func TestMergeWithTwoCommonAncestorsMatchesGit(t *testing.T) {
	t.Parallel()
	feature := strings.Replace(poem, "one\n", "one\nFEATURE\n", 1)
	other := strings.Replace(poem, "six\n", "six\nOTHER\n", 1)

	// Starting from one ancestor alone would bring the reverted line back.
	t.Run("a revert stays reverted", func(t *testing.T) {
		t.Parallel()
		p := crissCross(t, map[string]string{"f": poem}, map[string]string{"f": feature}, map[string]string{"f": other}, nil, nil)
		// The line the older of the two ancestors added.
		p.write("f", feature)
		p.commitAt("20", "take the other line out")
		p.run("merge", "side")
		p.same("after the merge")
		if got := p.grove.ReadFile("f"); strings.Contains(string(got), "OTHER") {
			t.Errorf("the reverted line is back:\n%s", got)
		}
	})

	// The two settled one conflict differently, so it is a conflict again, with
	// the merged ancestors shown between.
	t.Run("settled differently", func(t *testing.T) {
		t.Parallel()
		p := crissCross(t, map[string]string{"f": poem},
			map[string]string{"f": strings.Replace(poem, "four", "main", 1)},
			map[string]string{"f": strings.Replace(poem, "four", "side", 1)},
			map[string]string{"f": strings.Replace(poem, "four", "as main chose", 1)},
			map[string]string{"f": strings.Replace(poem, "four", "as side chose", 1)})
		if res := p.grove.RunGrove("merge", "side"); res.ExitCode == 0 {
			t.Fatalf("expected a conflict: %s", res.Stdout)
		}
		p.git.RunGit("merge", "side")
		p.same("in conflict")
		p.grove.MustRunGrove("merge", "--abort")
		p.git.MustRunGit("merge", "--abort")
		p.same("after abort")
	})

	t.Run("one ancestor deleted what the other changed", func(t *testing.T) {
		t.Parallel()
		p := crissCross(t, map[string]string{"f": poem, "g": "g\n", "bin": "0\x00"},
			map[string]string{"f": "-", "bin": "1\x00"},
			map[string]string{"f": feature, "bin": "2\x00"},
			map[string]string{"f": feature, "bin": "1\x00"},
			map[string]string{"f": feature, "bin": "1\x00"})
		p.write("g", "changed\n")
		p.commitAt("20", "later work")
		p.run("merge", "side")
		p.same("after the merge")
	})
}

// Grove merges a JSON file by its keys, so it parts from Git here.
func TestMergeJSONByKey(t *testing.T) {
	t.Parallel()
	const base = "{\n  \"a\": 1\n}\n"
	p := sides(t,
		map[string]string{"f.json": base},
		map[string]string{"f.json": "{\n  \"a\": 1,\n  \"b\": 2\n}\n"},
		map[string]string{"f.json": "{\n  \"a\": 1,\n  \"c\": 3\n}\n"})
	if res := p.git.RunGit("merge", "side"); res.ExitCode == 0 {
		t.Fatal("Git merged it cleanly")
	}
	if got := output(p.grove, "merge", "--preview", "side"); !strings.Contains(got, "modified:  f.json") {
		t.Errorf("preview:\n%s", got)
	}
	p.grove.MustRunGrove("merge", "side")
	const want = "{\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3\n}\n"
	if got := contents(t, p.grove, "f.json"); got != want {
		t.Errorf("merged: %q", got)
	}
	assertNoMerge(t, p.grove)
}

// Lines that merge can still hold one key changed two ways: our file stays, the
// key is named, and resolving, aborting and finishing work as for any conflict.
func TestMergeJSONKeyClash(t *testing.T) {
	t.Parallel()
	const ours = "{\"list\": [\n0,\n2,\n3\n]}\n"
	p := sides(t,
		map[string]string{"f.json": "{\"list\": [\n1,\n2,\n3\n]}\n"},
		map[string]string{"f.json": ours},
		map[string]string{"f.json": "{\"list\": [\n1,\n2,\n4\n]}\n"})
	res := p.grove.RunGrove("merge", "side")
	if res.ExitCode == 0 || !strings.Contains(res.Stdout, `CONFLICT (content): f.json: both sides changed "list" differently; ours is kept`) {
		t.Fatalf("expected a conflict: %d %q %q", res.ExitCode, res.Stdout, res.Stderr)
	}
	if got := contents(t, p.grove, "f.json"); got != ours {
		t.Errorf("our file changed: %q", got)
	}
	if got := output(p.grove, "status", "--short"); !strings.Contains(got, "UU f.json") {
		t.Errorf("status: %q", got)
	}
	p.grove.MustRunGrove("merge", "--abort")
	assertNoMerge(t, p.grove)
	p.grove.RunGrove("merge", "side")
	p.grove.MustRunGrove("add", "f.json")
	p.grove.MustRunGrove("commit")
	assertNoMerge(t, p.grove)
}

func contents(t *testing.T, env *testutil.Env, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(env.Dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMergeAbortRepairsDamagedBackupBlob(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	e.WriteFile("a", []byte("start\n"))
	commitAll(e, "base")
	e.MustRunGrove("checkout", "-b", "topic")
	e.WriteFile("a", []byte("theirs\n"))
	commitAll(e, "topic")
	e.MustRunGrove("checkout", "main")
	e.WriteFile("a", []byte("ours\n"))
	commitAll(e, "mine")

	if res := e.RunGrove("merge", "topic"); res.ExitCode == 0 {
		t.Fatal("expected conflict")
	}
	e.WriteFile("a", []byte("my resolution\n"))
	e.MustRunGrove("add", "a")
	oid := output(e, "hash-object", "a")

	// Simulate disk corruption of the stored resolution blob before aborting.
	objPath := filepath.Join(e.Dir, ".grove", "objects", oid[:2], oid[2:])
	raw, err := os.ReadFile(objPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(objPath, raw[:6], 0o644); err != nil {
		t.Fatal(err)
	}

	e.MustRunGrove("merge", "--abort")
	if got := contents(t, e, "a"); got != "ours\n" {
		t.Fatalf("after abort, a = %q", got)
	}
	// Both cat-file and undo must recover the user's resolution intact.
	if got := e.MustRunGrove("cat-file", "-p", oid).Stdout; got != "my resolution\n" {
		t.Fatalf("cat-file recovered %q", got)
	}
	e.MustRunGrove("undo")
	if got := contents(t, e, "a"); got != "my resolution\n" {
		t.Fatalf("after undo, a = %q", got)
	}
}

func TestMergeAbortRefusesCorruptStagedOnlyBackup(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	e.WriteFile("a", []byte("start\n"))
	commitAll(e, "base")
	e.MustRunGrove("checkout", "-b", "topic")
	e.WriteFile("a", []byte("theirs\n"))
	commitAll(e, "topic")
	e.MustRunGrove("checkout", "main")
	e.WriteFile("a", []byte("ours\n"))
	commitAll(e, "mine")

	if res := e.RunGrove("merge", "topic"); res.ExitCode == 0 {
		t.Fatal("expected conflict")
	}
	e.WriteFile("a", []byte("staged only resolution\n"))
	e.MustRunGrove("add", "a")
	oid := output(e, "hash-object", "a")
	// Restore working tree to ours so s.Keep is not called for a, making oid staged-only.
	e.WriteFile("a", []byte("ours\n"))
	objPath := filepath.Join(e.Dir, ".grove", "objects", oid[:2], oid[2:])
	if err := os.WriteFile(objPath, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := e.RunGrove("merge", "--abort")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "cannot keep") {
		t.Fatalf("expected refusal on corrupt staged-only object, got exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
}

func TestInterruptedMergeAbortReportsAbortRecovery(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	e.WriteFile("a", []byte("start\n"))
	commitAll(e, "base")
	e.MustRunGrove("checkout", "-b", "side")
	e.WriteFile("a", []byte("theirs\n"))
	commitAll(e, "side")
	e.MustRunGrove("checkout", "main")
	e.WriteFile("a", []byte("ours\n"))
	commitAll(e, "mine")

	if res := e.RunGrove("merge", "side"); res.ExitCode == 0 {
		t.Fatal("expected conflict")
	}
	// Simulate interruption during merge --abort.
	e.WriteFile(".grove/CHECKOUT", []byte("abort\n"))

	st := e.MustRunGrove("status").Stdout
	if !strings.Contains(st, "merge abort was cut short") || !strings.Contains(st, "grove merge --abort") {
		t.Fatalf("status did not report interrupted abort:\n%s", st)
	}
	if res := e.RunGrove("merge", "side"); res.ExitCode == 0 || !strings.Contains(res.Stderr, "merge abort was cut short") {
		t.Fatalf("merge side should point to --abort: exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	e.MustRunGrove("merge", "--abort")
	if exists(e, ".grove/CHECKOUT") || exists(e, ".grove/MERGE_HEAD") {
		t.Fatal("abort state not cleaned up")
	}
}

func TestCrissCrossMergeWithHistoricalFileVsFolderSucceeds(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	e.WriteFile("base", []byte("base\n"))
	commitAll(e, "base")
	e.MustRunGrove("branch", "side")

	// Main creates file "d", side creates folder "d/x".
	e.WriteFile("d", []byte("file\n"))
	m1 := commitAll(e, "M1")
	e.MustRunGrove("checkout", "side")
	e.WriteFile("d/x", []byte("child\n"))
	s1 := commitAll(e, "S1")
	if err := os.RemoveAll(filepath.Join(e.Dir, "d")); err != nil {
		t.Fatal(err)
	}
	commitAll(e, "S2")
	e.MustRunGrove("merge", m1)
	if err := os.Remove(filepath.Join(e.Dir, "d")); err != nil {
		t.Fatal(err)
	}
	commitAll(e, "S3")

	e.MustRunGrove("checkout", "main")
	if err := os.Remove(filepath.Join(e.Dir, "d")); err != nil {
		t.Fatal(err)
	}
	commitAll(e, "M2")
	e.MustRunGrove("merge", s1)
	if err := os.RemoveAll(filepath.Join(e.Dir, "d")); err != nil {
		t.Fatal(err)
	}
	commitAll(e, "M3")

	// Both tips are identical; merge preview and merge must succeed.
	e.MustRunGrove("merge", "--preview", "side")
	e.MustRunGrove("merge", "side")
	assertNoMerge(t, e)
}

func TestRefusedMergeWritesNoStrayObjects(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	e.WriteFile("base", []byte("base\n"))
	e.WriteFile("d", []byte("a\nb\nc\n"))
	commitAll(e, "base")
	e.MustRunGrove("checkout", "-b", "side")
	e.WriteFile("d", []byte("a\nb\nother\n"))
	commitAll(e, "side")
	e.MustRunGrove("checkout", "main")
	e.WriteFile("d", []byte("mine\nb\nc\n"))
	commitAll(e, "main")

	// Dirty working tree must refuse merge without creating merged blob objects.
	e.WriteFile("base", []byte("dirty\n"))
	before, _ := filepath.Glob(filepath.Join(e.Dir, ".grove", "objects", "??", "*"))
	if res := e.RunGrove("merge", "side"); res.ExitCode == 0 {
		t.Fatal("expected dirty merge refusal")
	}
	after, _ := filepath.Glob(filepath.Join(e.Dir, ".grove", "objects", "??", "*"))
	if len(after) != len(before) {
		t.Fatalf("refused merge wrote %d stray objects", len(after)-len(before))
	}
}
