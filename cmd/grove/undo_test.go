package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

// world is everything a command can change: the folder, HEAD, the branches,
// the staging list and any merge.
func world(t *testing.T, e *testutil.Env) map[string]string {
	t.Helper()
	got := snapshot(t, e.Dir)
	got[".grove/HEAD"] = string(e.ReadFile(".grove/HEAD"))
	heads := filepath.Join(e.Dir, ".grove", "refs", "heads")
	for name, data := range snapshot(t, heads) {
		if data != "folder" {
			got[".grove/refs/heads/"+name] = data
		}
	}
	got["staged"] = e.MustRunGrove("ls-files", "--stage").Stdout
	got["status"] = e.MustRunGrove("status", "--short").Stdout
	for _, name := range []string{"MERGE_HEAD", "MERGE_CONFLICTS", "CHECKOUT"} {
		if exists(e, ".grove/"+name) {
			got[".grove/"+name] = string(e.ReadFile(".grove/" + name))
		}
	}
	return got
}

func same(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if maps.Equal(got, want) {
		return
	}
	var lines []string
	for k := range got {
		if got[k] != want[k] {
			lines = append(lines, fmt.Sprintf("  %s: got %q, want %q", k, got[k], want[k]))
		}
	}
	for k := range want {
		if _, ok := got[k]; !ok {
			lines = append(lines, fmt.Sprintf("  %s: missing, want %q", k, want[k]))
		}
	}
	slices.Sort(lines)
	t.Errorf("%s:\n%s", what, strings.Join(lines, "\n"))
}

// setFolder makes the project folder hold what a world says it did, as a user
// taking back or typing in their edits would.
func setFolder(t *testing.T, e *testutil.Env, w map[string]string) {
	t.Helper()
	entries, err := os.ReadDir(e.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range entries {
		if d.Name() != ".grove" {
			if err := os.RemoveAll(filepath.Join(e.Dir, d.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	for path, held := range w {
		if held == "folder" || path == "staged" || path == "status" || strings.HasPrefix(path, ".grove/") {
			continue
		}
		var exec bool
		var data string
		if _, err := fmt.Sscanf(held, "%t %q", &exec, &data); err != nil {
			t.Fatal(err)
		}
		e.WriteFile(path, []byte(data))
		if exec {
			if err := os.Chmod(filepath.Join(e.Dir, filepath.FromSlash(path)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Every command that changes something can be undone and redone, one step at a
// time, all the way back to an empty repository.
func TestUndoAndRedoEveryCommand(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	write := func(path, data string) { e.WriteFile(path, []byte(data)) }
	remove := func(path string) {
		t.Helper()
		if err := os.RemoveAll(filepath.Join(e.Dir, filepath.FromSlash(path))); err != nil {
			t.Fatal(err)
		}
	}

	var names []string
	var before, after []map[string]string
	left := world(t, e) // what the last command left
	var typed []map[string]string
	run := func(args ...string) {
		t.Helper()
		names = append(names, strings.Join(args, " "))
		typed = append(typed, left)
		before = append(before, world(t, e))
		e.RunGrove(args...) // a merge with conflicts ends in an error
		left = world(t, e)
		after = append(after, left)
		if maps.Equal(before[len(before)-1], left) {
			t.Fatalf("grove %s changed nothing", names[len(names)-1])
		}
	}

	write("a", "one\n")
	write("x", "a file\n")
	write("d/b", "b\n")
	write("gone", "g\n")
	run("add", ".")
	run("commit", "-m", "first")
	run("branch", "side")
	run("checkout", "-b", "topic")
	write("a", "two\n")
	remove("gone")
	run("add", ".")
	run("rm", "--cached", "d/b")
	run("add", "d")
	write("run.sh", "#!/bin/sh\n")
	run("add", "run.sh")
	run("commit", "-m", "on topic")
	run("checkout", "side")

	write("a", "side\n")
	remove("x")
	write("x/inside", "a folder\n")
	run("add", ".")
	run("commit", "-m", "on side")
	run("checkout", "main")
	run("merge", "side") // moves forward
	run("merge", "topic")
	if !exists(e, ".grove/MERGE_HEAD") {
		t.Fatal("expected conflicts")
	}
	run("merge", "--abort")

	stop := func() {
		if t.Failed() {
			t.FailNow()
		}
	}
	for i := len(names) - 1; i >= 0; i-- {
		res := e.RunGrove("undo")
		if res.ExitCode != 0 {
			t.Fatalf("undo %s: %s", names[i], res.Stderr)
		}
		same(t, "undo "+names[i], world(t, e), before[i])
		stop()
		setFolder(t, e, typed[i])
	}
	if res := e.RunGrove("undo"); res.ExitCode == 0 || !strings.Contains(res.Stderr, "nothing to undo") {
		t.Errorf("a further undo: %d %q", res.ExitCode, res.Stderr)
	}
	for i := range names {
		setFolder(t, e, before[i])
		res := e.RunGrove("redo")
		if res.ExitCode != 0 {
			t.Fatalf("redo %s: %s", names[i], res.Stderr)
		}
		same(t, "redo "+names[i], world(t, e), after[i])
		stop()
	}
	if res := e.RunGrove("redo"); res.ExitCode == 0 || !strings.Contains(res.Stderr, "nothing to redo") {
		t.Errorf("a further redo: %d %q", res.ExitCode, res.Stderr)
	}
}

// Fixes typed into a conflict and thrown away by merge --abort come back.
func TestUndoOfMergeAbortBringsBackTheFixes(t *testing.T) {
	t.Parallel()
	p := conflicted(t)
	p.grove.WriteFile("same line", []byte("my long fix\n"))
	p.grove.WriteFile("added", []byte("another fix\n"))
	want := world(t, p.grove)
	p.grove.MustRunGrove("merge", "--abort")
	p.grove.MustRunGrove("undo")
	same(t, "undo of the abort", world(t, p.grove), want)
}

// repoWithTwo is on main after two commits.
func repoWithTwo(t *testing.T) *testutil.Env {
	e := initEnv(t)
	e.WriteFile("a", []byte("one\n"))
	commitAll(e, "one")
	e.WriteFile("a", []byte("two\n"))
	e.WriteFile("new", []byte("n\n"))
	commitAll(e, "two")
	return e
}

func refused(t *testing.T, e *testutil.Env, want string, args ...string) {
	t.Helper()
	before := world(t, e)
	res := e.RunGrove(args...)
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, want) {
		t.Errorf("grove %q: exit=%d stderr=%q, want %q", args, res.ExitCode, res.Stderr, want)
	}
	same(t, "after the refused command", world(t, e), before)
}

func TestUndoNeverOverwritesLaterWork(t *testing.T) {
	t.Parallel()
	t.Run("an edited file", func(t *testing.T) {
		t.Parallel()
		e := repoWithTwo(t)
		e.MustRunGrove("checkout", "-b", "other")
		e.WriteFile("a", []byte("three\n"))
		commitAll(e, "three")
		e.MustRunGrove("checkout", "main")
		e.WriteFile("a", []byte("my edit\n"))
		refused(t, e, "a", "undo")
	})
	t.Run("a deleted file", func(t *testing.T) {
		t.Parallel()
		e := repoWithTwo(t)
		e.MustRunGrove("checkout", "-b", "other")
		e.WriteFile("a", []byte("three\n"))
		commitAll(e, "three")
		e.MustRunGrove("checkout", "main")
		if err := os.Remove(filepath.Join(e.Dir, "a")); err != nil {
			t.Fatal(err)
		}
		refused(t, e, "a", "undo")
	})
	t.Run("a file of the same name", func(t *testing.T) {
		t.Parallel()
		e := repoWithTwo(t)
		e.MustRunGrove("checkout", "-b", "other")
		if err := os.Remove(filepath.Join(e.Dir, "new")); err != nil {
			t.Fatal(err)
		}
		e.MustRunGrove("add", ".")
		output(e, "commit", "-m", "without new")
		e.MustRunGrove("checkout", "main")
		e.MustRunGrove("checkout", "other")
		e.WriteFile("new", []byte("mine, never added\n"))
		// Undoing that checkout would write main's "new" over it.
		refused(t, e, "new", "undo")
	})
	t.Run("a branch moved since", func(t *testing.T) {
		t.Parallel()
		e := repoWithTwo(t)
		e.MustRunGrove("branch", "side")
		old := output(e, "rev-parse", "HEAD")
		e.WriteFile(".grove/refs/heads/side", []byte(strings.Repeat("a", 40)+"\n"))
		refused(t, e, "side", "undo")
		e.WriteFile(".grove/refs/heads/side", []byte(old+"\n"))
		e.MustRunGrove("undo")
	})
	t.Run("files it did not touch are left", func(t *testing.T) {
		t.Parallel()
		e := repoWithTwo(t)
		e.MustRunGrove("checkout", "-b", "other")
		e.WriteFile("a", []byte("three\n"))
		commitAll(e, "three")
		e.MustRunGrove("checkout", "main")
		e.WriteFile("new", []byte("edited\n")) // the same on both branches
		e.WriteFile("mine", []byte("untracked\n"))
		e.MustRunGrove("undo")
		if string(e.ReadFile("new")) != "edited\n" || string(e.ReadFile("mine")) != "untracked\n" || string(e.ReadFile("a")) != "three\n" {
			t.Errorf("new=%q mine=%q a=%q", e.ReadFile("new"), e.ReadFile("mine"), e.ReadFile("a"))
		}
	})
}

func TestOnlyChangesAreRecorded(t *testing.T) {
	t.Parallel()
	e := repoWithTwo(t)
	list := output(e, "undo", "--list")
	for _, args := range [][]string{
		{"add", "."}, {"add", "nope"}, {"commit", "-m", "again"}, {"branch", "main"},
		{"checkout", "main"}, {"checkout", "nope"}, {"merge", "main"}, {"status"}, {"log"},
	} {
		e.RunGrove(args...)
		if got := output(e, "undo", "--list"); got != list {
			t.Fatalf("after grove %q the list is\n%s\nit was\n%s", args, got, list)
		}
	}
}

func TestUndoList(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	if got := output(e, "undo", "--list"); got != "" {
		t.Errorf("with nothing recorded: %q", got)
	}
	e.WriteFile("a", []byte("a\n"))
	e.MustRunGrove("add", "a")
	output(e, "commit", "-m", "two\nlines")
	e.MustRunGrove("branch", "side")
	e.MustRunGrove("undo")

	lines := strings.Split(output(e, "undo", "--list"), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "branch side") || !strings.Contains(lines[0], "(undone)") ||
		!strings.Contains(lines[1], `commit -m "two\nlines"`) || !strings.Contains(lines[2], "add a") {
		t.Errorf("list:\n%s", strings.Join(lines, "\n"))
	}
}

// Once something else is done, what was undone cannot be redone.
func TestANewCommandEndsRedo(t *testing.T) {
	t.Parallel()
	e := repoWithTwo(t)
	e.MustRunGrove("branch", "gone")
	e.MustRunGrove("undo")
	e.MustRunGrove("branch", "other")
	refused(t, e, "nothing to redo", "redo")
	// The one before it can still be undone, past the one that is spent.
	e.MustRunGrove("undo")
	e.MustRunGrove("undo")
	if got := output(e, "log"); strings.Contains(got, "two") {
		t.Errorf("the commit is still there:\n%s", got)
	}
}

func TestUndoMistakes(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	refused(t, e, "nothing to undo", "undo")
	refused(t, e, "nothing to redo", "redo")
	refused(t, e, "usage:", "undo", "2")
	refused(t, e, "usage:", "redo", "--list")
	e.WriteFile(".grove/lock", nil)
	refused(t, e, "locked", "undo")
}

// An undo cut short holds up other commands until it is run again.
func TestUndoCutShort(t *testing.T) {
	t.Parallel()
	cut := func(t *testing.T) (*testutil.Env, map[string]string) {
		e := repoWithTwo(t)
		e.MustRunGrove("checkout", "-b", "other")
		e.WriteFile("a", []byte("three\n"))
		e.WriteFile("b", []byte("b\n"))
		commitAll(e, "three")
		want := world(t, e)
		e.MustRunGrove("checkout", "main")
		// The undo of that checkout had written one file of two.
		numbers := undoNumbers(t, e)
		e.WriteFile(".grove/CHECKOUT", []byte("undo "+numbers+"\n"))
		e.WriteFile("b", []byte("b\n"))
		return e, want
	}
	t.Run("finish", func(t *testing.T) {
		t.Parallel()
		e, want := cut(t)
		for _, args := range [][]string{{"add", "."}, {"commit", "-m", "x"}, {"checkout", "main"}, {"merge", "other"}, {"branch", "no"}, {"redo"}} {
			if res := e.RunGrove(args...); res.ExitCode == 0 || !strings.Contains(res.Stderr, "grove undo") {
				t.Errorf("grove %q: %d %q", args, res.ExitCode, res.Stderr)
			}
		}
		if got := output(e, "status"); !strings.Contains(got, "undo is unfinished") {
			t.Errorf("status:\n%s", got)
		}
		e.MustRunGrove("undo")
		same(t, "finished", world(t, e), want)
	})
	t.Run("an edit meanwhile is kept", func(t *testing.T) {
		t.Parallel()
		e, want := cut(t)
		e.WriteFile("b", []byte("my edit\n"))
		refused(t, e, "move", "undo")
		if res := e.RunGrove("undo"); strings.Contains(res.Stderr, "nothing was touched") {
			t.Errorf("a half done undo says %q", res.Stderr)
		}
		if err := os.Rename(filepath.Join(e.Dir, "b"), filepath.Join(e.Dir, "mine")); err != nil {
			t.Fatal(err)
		}
		e.MustRunGrove("undo")
		got := world(t, e)
		delete(got, "mine")
		got["status"] = strings.Replace(got["status"], "?? mine\n", "", 1)
		same(t, "finished", got, want)
	})
	t.Run("the failure says how to finish", func(t *testing.T) {
		t.Parallel()
		e := repoWithTwo(t)
		e.MustRunGrove("checkout", "-b", "other")
		e.WriteFile("a", []byte("three\n"))
		commitAll(e, "three")
		want := world(t, e)
		e.MustRunGrove("checkout", "main")
		e.WriteFile(".grove/checkout-tmp/in the way", nil)
		if res := e.RunGrove("undo"); res.ExitCode == 0 || !strings.Contains(res.Stderr, "run grove undo again") {
			t.Errorf("%d %q", res.ExitCode, res.Stderr)
		}
		if err := os.RemoveAll(filepath.Join(e.Dir, ".grove", "checkout-tmp")); err != nil {
			t.Fatal(err)
		}
		e.MustRunGrove("undo")
		same(t, "finished", world(t, e), want)
	})
}

// undoNumbers returns the name of the newest record.
func undoNumbers(t *testing.T, e *testutil.Env) string {
	t.Helper()
	newest := 0
	for name := range snapshot(t, filepath.Join(e.Dir, ".grove", "undo")) {
		var n int
		if _, err := fmt.Sscan(name, &n); err == nil && n > newest {
			newest = n
		}
	}
	return fmt.Sprint(newest)
}

// A command that was killed leaves an open record, which the next one closes.
func TestUndoAfterAKilledCommand(t *testing.T) {
	t.Parallel()
	e := repoWithTwo(t)
	before := world(t, e)
	e.MustRunGrove("branch", "side")
	// As if it had been killed just after making the branch.
	path := ".grove/undo/" + undoNumbers(t, e)
	text := string(e.ReadFile(path))
	open := strings.Replace(text, "status done", "status open", 1)
	lines := strings.SplitAfter(open, "\n")
	lines = slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, "after ") })
	e.WriteFile(path, []byte(strings.Join(lines, "")))

	e.MustRunGrove("undo")
	same(t, "undone", world(t, e), before)
}

// Where the disk ignores letter case, both spellings open the same file.
func TestUndoOfARenameInLetterCaseOnly(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	e.WriteFile("Case", []byte("capital\n"))
	e.WriteFile("Folder/a", []byte("a\n"))
	commitAll(e, "one")
	e.MustRunGrove("checkout", "-b", "other")
	for _, path := range []string{"Case", "Folder"} {
		if err := os.RemoveAll(filepath.Join(e.Dir, path)); err != nil {
			t.Fatal(err)
		}
	}
	e.MustRunGrove("add", ".")
	output(e, "commit", "-m", "gone")
	e.WriteFile("case", []byte("small\n"))
	e.WriteFile("folder/a", []byte("A\n"))
	commitAll(e, "two")
	two := world(t, e)
	e.MustRunGrove("checkout", "main")
	one := world(t, e)

	e.MustRunGrove("undo")
	same(t, "undo", world(t, e), two)
	e.MustRunGrove("redo")
	same(t, "redo", world(t, e), one)
}

// A file that went missing while an undo was cut short is simply written.
func TestUndoCutShortWithAMissingFile(t *testing.T) {
	t.Parallel()
	e := repoWithTwo(t)
	e.MustRunGrove("checkout", "-b", "other")
	e.WriteFile("a", []byte("three\n"))
	commitAll(e, "three")
	want := world(t, e)
	e.MustRunGrove("checkout", "main")
	e.WriteFile(".grove/CHECKOUT", []byte("undo "+undoNumbers(t, e)+"\n"))
	if err := os.Remove(filepath.Join(e.Dir, "a")); err != nil {
		t.Fatal(err)
	}
	e.MustRunGrove("undo")
	same(t, "finished", world(t, e), want)
}

// Sync tools leave files among the branches that are no branch. Commands carry
// on, and undo leaves such a file as it is.
func TestUndoWithAStrayFileAmongTheBranches(t *testing.T) {
	t.Parallel()
	e := repoWithTwo(t)
	const stray, junk = ".grove/refs/heads/desktop.ini", "[.ShellClassInfo]\n"
	e.WriteFile(stray, []byte(junk))
	e.WriteFile("a", []byte("three\n"))
	commitAll(e, "three")
	e.MustRunGrove("checkout", "-b", "x")
	e.MustRunGrove("undo")
	// Damaged since, so not to be written over.
	e.WriteFile(".grove/refs/heads/x", []byte("junk\n"))
	refused(t, e, "x", "redo")
	if err := os.Remove(filepath.Join(e.Dir, ".grove", "refs", "heads", "x")); err != nil {
		t.Fatal(err)
	}
	e.MustRunGrove("undo")
	if got := string(e.ReadFile(stray)); got != junk {
		t.Errorf("the stray file holds %q", got)
	}

	// One that reads at one end of a command and not the other is left alone.
	e.MustRunGrove("branch", "side")
	path := ".grove/undo/" + undoNumbers(t, e)
	head := output(e, "rev-parse", "HEAD")
	e.WriteFile(stray, []byte(head+"\n"))
	e.WriteFile(path, []byte(strings.Replace(string(e.ReadFile(path)), `after branch "desktop.ini" ?`, `after branch "desktop.ini" `+head, 1)))
	e.MustRunGrove("undo")
	if !exists(e, stray) {
		t.Error("undo deleted a file it could not read at first")
	}
}

// Where the disk ignores letter case, a folder keeps its old spelling while
// something else is left in it.
func TestUndoWhereAFolderChangedOnlyInLetterCase(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	e.WriteFile("dir/x", []byte("main\n"))
	commitAll(e, "one")
	e.MustRunGrove("checkout", "-b", "other")
	if err := os.RemoveAll(filepath.Join(e.Dir, "dir")); err != nil {
		t.Fatal(err)
	}
	e.MustRunGrove("add", ".")
	output(e, "commit", "-m", "gone")
	e.WriteFile("Dir/x", []byte("other\n"))
	commitAll(e, "two")
	e.WriteFile("Dir/untracked", []byte("mine\n"))
	other := world(t, e)
	e.MustRunGrove("checkout", "main")
	main := world(t, e)

	e.MustRunGrove("undo")
	same(t, "undo", world(t, e), other)
	e.MustRunGrove("redo")
	same(t, "redo", world(t, e), main)
}

func TestUndoRecordsThatCannotBeTrusted(t *testing.T) {
	t.Parallel()
	t.Run("a huge number", func(t *testing.T) {
		t.Parallel()
		e := repoWithTwo(t)
		text := string(e.ReadFile(".grove/undo/" + undoNumbers(t, e)))
		e.WriteFile(".grove/undo/900000000000", []byte(strings.Replace(text, "status done", "status spent", 1)))
		e.WriteFile("a", []byte("three\n"))
		e.MustRunGrove("add", "a")
	})
	t.Run("a damaged one says what to do", func(t *testing.T) {
		t.Parallel()
		e := repoWithTwo(t)
		e.WriteFile(".grove/undo/"+undoNumbers(t, e), []byte("grove-undo 2\n"))
		refused(t, e, "move it", "add", ".")
	})
}

// Once redo is gone, the ID is the way back to what was undone.
func TestUndoSaysWhereTheBranchWas(t *testing.T) {
	t.Parallel()
	e := repoWithTwo(t)
	two := output(e, "rev-parse", "HEAD")
	if got := e.MustRunGrove("undo").Stdout; !strings.Contains(got, "branch main was at "+two) {
		t.Errorf("undo of a commit on main:\n%s", got)
	}
	e.MustRunGrove("redo")
	e.MustRunGrove("checkout", two)
	e.WriteFile("a", []byte("three\n"))
	commitAll(e, "three")
	three := output(e, "rev-parse", "HEAD")
	if got := e.MustRunGrove("undo").Stdout; !strings.Contains(got, "HEAD was at "+three) {
		t.Errorf("undo of a detached commit:\n%s", got)
	}
}

// An argument that could drive a terminal is stored and shown quoted.
func TestCommandLineQuotes(t *testing.T) {
	t.Parallel()
	got := commandLine("add", []string{"plain", "a b", "\x1b[2J", "a\x9b"})
	if want := `add plain "a b" "\x1b[2J" "a\x9b"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestRedoRefusesCorruptTargetCommit(t *testing.T) {
	t.Parallel()
	e := repoWithTwo(t)
	second := output(e, "rev-parse", "HEAD")
	e.MustRunGrove("undo")
	before := output(e, "rev-parse", "HEAD")

	// Corrupt the commit object that redo would restore.
	objPath := filepath.Join(e.Dir, ".grove", "objects", second[:2], second[2:])
	if err := os.WriteFile(objPath, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := e.RunGrove("redo")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "target commit") {
		t.Fatalf("expected redo refusal on corrupt commit, got exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
	if got := output(e, "rev-parse", "HEAD"); got != before {
		t.Fatalf("HEAD moved to %s, want %s", got, before)
	}
	e.MustRunGrove("status")
}

func TestUndoRefusesDuringInterruptedMergeAbort(t *testing.T) {
	t.Parallel()
	e := repoWithTwo(t)
	e.WriteFile(".grove/CHECKOUT", []byte("abort\n"))
	res := e.RunGrove("undo")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "grove merge --abort") {
		t.Fatalf("expected abort guidance, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
}
