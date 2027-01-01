package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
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

// halfDone leaves twoBranches as a switch from main to other that was cut short.
func halfDone(t *testing.T) (e *testutil.Env, main, other string) {
	e = twoBranches(t)
	main, other = output(e, "rev-parse", "main"), output(e, "rev-parse", "other")
	e.WriteFile(".grove/CHECKOUT", []byte(other+"\n"))
	e.WriteFile("changed", []byte("other"))
	if err := os.RemoveAll(filepath.Join(e.Dir, "folder")); err != nil {
		t.Fatal(err)
	}
	e.WriteFile("folder", []byte("now a file"))
	e.WriteFile("new/er/b", []byte("b"))
	return e, main, other
}

func TestCheckoutFinishesOrUndoesAHalfDoneSwitch(t *testing.T) {
	for _, c := range []struct{ arg, branch string }{{"other", "other"}, {"main", "main"}} {
		t.Run(c.branch, func(t *testing.T) {
			e, main, other := halfDone(t)
			for _, args := range [][]string{{"commit", "-m", "m"}, {"add", "."}, {"rm", "--cached", "same"}, {"branch", "x"}, {"checkout", "-b", "x"}} {
				res := e.RunGrove(args...)
				if res.ExitCode == 0 || !strings.Contains(res.Stderr, "unfinished") {
					t.Errorf("grove %q: exit=%d stderr=%q", args, res.ExitCode, res.Stderr)
				}
			}
			e.MustRunGrove("branch") // looking is fine
			if got := output(e, "status"); !strings.Contains(got, "switch to "+other[:7]+" is unfinished") {
				t.Errorf("status:\n%s", got)
			}
			if res := e.MustRunGrove("status", "--short"); strings.Contains(res.Stdout, "unfinished") || !strings.Contains(res.Stderr, "unfinished") {
				t.Errorf("short status: %q, %q", res.Stdout, res.Stderr)
			}

			e.MustRunGrove("checkout", c.arg)
			if got := string(e.ReadFile(".grove/HEAD")); got != "ref: refs/heads/"+c.branch+"\n" || exists(e, ".grove/CHECKOUT") {
				t.Fatalf("HEAD = %q", got)
			}
			matches(t, e, "")
			want := map[string]string{"main": main, "other": other}[c.branch]
			if got := output(e, "rev-parse", "HEAD"); got != want {
				t.Fatalf("at %s, want %s", got, want)
			}
		})
	}
}

func TestCheckoutKeepsAnEditMadeDuringAHalfDoneSwitch(t *testing.T) {
	e, _, other := halfDone(t)
	e.WriteFile("changed", []byte("my edit"))
	for _, name := range []string{"other", "main"} {
		if res := e.RunGrove("checkout", name); res.ExitCode == 0 {
			t.Errorf("checkout %s overwrote an edit", name)
		}
	}
	if string(e.ReadFile("changed")) != "my edit" || string(e.ReadFile(".grove/CHECKOUT")) != other+"\n" {
		t.Fatal("the edit or the record of the switch is gone")
	}
	assertNoLock(t, e)
}

func TestCheckoutRecordLeftAfterHeadMoved(t *testing.T) {
	e := twoBranches(t)
	e.WriteFile(".grove/CHECKOUT", []byte(output(e, "rev-parse", "main")+"\n"))
	if got := output(e, "status"); strings.Contains(got, "unfinished") {
		t.Errorf("status:\n%s", got)
	}
	e.WriteFile("more", []byte("m"))
	commitAll(e, "more") // HEAD moves on; the record must be gone by then
	if exists(e, ".grove/CHECKOUT") {
		t.Fatal("the record is still there")
	}
	e.MustRunGrove("checkout", "other")

	e.WriteFile(".grove/CHECKOUT", []byte("damaged\n"))
	if res := e.RunGrove("commit", "-m", "m"); res.ExitCode == 0 || !strings.Contains(res.Stderr, "CHECKOUT") {
		t.Fatalf("exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
}

// Windows will not replace a file that is open, which cuts a real switch short.
func TestCheckoutCutShortRecordsItself(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs a file that cannot be replaced")
	}
	e := twoBranches(t)
	f, err := os.Open(filepath.Join(e.Dir, "changed"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if res := e.RunGrove("checkout", "other"); res.ExitCode == 0 {
		t.Skip("the open file was replaced")
	}
	if !exists(e, ".grove/CHECKOUT") || string(e.ReadFile(".grove/HEAD")) != "ref: refs/heads/main\n" {
		t.Fatalf("HEAD = %q", e.ReadFile(".grove/HEAD"))
	}
	f.Close()
	e.MustRunGrove("checkout", "other")
	matches(t, e, "")
}

// snapshot lists the project under dir: each file with its content and whether
// it can be run, and each folder, so that one left empty shows up.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	fsys := os.DirFS(dir)
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		if d.IsDir() {
			if path == ".git" || path == ".grove" {
				return fs.SkipDir
			}
			got[path] = "folder"
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		got[path] = fmt.Sprintf("%t %q", info.Mode()&0o100 != 0, data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCheckoutLeavesTheFolderGitWould(t *testing.T) {
	e := twoBranches(t)
	other := output(e, "rev-parse", "other")
	// Real Git, given the same objects and branches.
	git := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if res := e.RunGitIn(git, args...); res.ExitCode != 0 {
			t.Fatalf("git %v: %s", args, res.Stderr)
		}
	}
	run("init", "-q", "-b", "main")
	for _, sub := range []string{"objects", "refs"} {
		if err := os.CopyFS(filepath.Join(git, ".git", sub), os.DirFS(filepath.Join(e.Dir, ".grove", sub))); err != nil {
			t.Fatal(err)
		}
	}
	run("reset", "-q", "--hard")
	e.WriteFile("mine", []byte("untracked"))
	if err := os.WriteFile(filepath.Join(git, "mine"), []byte("untracked"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, to := range []string{"other", "main", other, "main"} {
		e.MustRunGrove("checkout", to)
		run("checkout", "-q", to)
		if got, want := snapshot(t, e.Dir), snapshot(t, git); !maps.Equal(got, want) {
			t.Fatalf("after checkout %s:\ngrove %v\ngit   %v", to, got, want)
		}
	}
}

func TestCheckoutBeforeTheFirstCommit(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("a", []byte("1"))
	first := commitAll(e, "one")
	e.MustRunGrove("branch", "other")
	// HEAD names a branch with no commit, while others have one.
	e.WriteFile(".grove/HEAD", []byte("ref: refs/heads/unborn\n"))
	for _, args := range [][]string{{"checkout", "unborn"}, {"checkout", "HEAD"}, {"checkout", "-b", "other"}, {"checkout", "-b", "main/sub"}} {
		if res := e.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %q: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
		if got := string(e.ReadFile(".grove/HEAD")); got != "ref: refs/heads/unborn\n" {
			t.Fatalf("grove %q left HEAD = %q", args, got)
		}
	}
	if got := output(e, "rev-parse", "other"); got != first {
		t.Fatalf("other = %s", got)
	}
}

func TestCheckoutDoesNotNeedTheIgnoreFile(t *testing.T) {
	e := twoBranches(t)
	e.WriteFile(".groveignore", []byte{0xff, 0xfe, 0})
	e.MustRunGrove("checkout", "other")
}

func TestCheckoutStoresTheBranchsOwnSpelling(t *testing.T) {
	skipUnlessCaseIgnored(t)
	e := twoBranches(t)
	e.MustRunGrove("checkout", "OTHER")
	if got := string(e.ReadFile(".grove/HEAD")); got != "ref: refs/heads/other\n" {
		t.Fatalf("HEAD = %q", got)
	}
}

func TestCheckoutTargets(t *testing.T) {
	e := twoBranches(t)
	other := output(e, "rev-parse", "other")
	tree := strings.Fields(output(e, "cat-file", "-p", "HEAD"))[1]
	blob := output(e, "hash-object", "same")
	for _, id := range []string{tree, blob, strings.Repeat("0", 40)} {
		if res := e.RunGrove("checkout", id); res.ExitCode == 0 {
			t.Errorf("switched to %s", id)
		}
	}
	// A full 40-digit ID always resolves the object, even if a branch has the
	// same name (matching rev-parse and USAGE.md).
	e.MustRunGrove("branch", other)
	e.MustRunGrove("checkout", other)
	if got := string(e.ReadFile(".grove/HEAD")); got != other+"\n" {
		t.Fatalf("HEAD = %q, want detached %s", got, other)
	}
}

func TestCheckoutUndoesAHalfDoneSwitchFromADetachedHead(t *testing.T) {
	e, main, _ := halfDone(t)
	e.WriteFile(".grove/HEAD", []byte(main+"\n"))
	e.WriteFile(".grove/refs/heads/third", []byte(main+"\n"))
	if res := e.RunGrove("checkout", "third"); res.ExitCode != 0 {
		t.Fatalf("third is where HEAD is, so it undoes: %s", res.Stderr)
	}
	matches(t, e, "")
}

func TestCheckoutNewBranchNormalizesCaseOnDisk(t *testing.T) {
	skipUnlessCaseIgnored(t)
	e := initEnv(t)
	e.WriteFile("a", []byte("a\n"))
	commitAll(e, "one")
	e.MustRunGrove("branch", "feature/a")
	e.MustRunGrove("checkout", "-b", "Feature/b")
	if got := string(e.ReadFile(".grove/HEAD")); got != "ref: refs/heads/feature/b\n" {
		t.Fatalf("HEAD = %q, want ref: refs/heads/feature/b", got)
	}
	if out := e.MustRunGrove("branch").Stdout; !strings.Contains(out, "* feature/b\n") {
		t.Fatalf("branch list missing active marker:\n%s", out)
	}
}
