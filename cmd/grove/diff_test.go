package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// sameDiff checks that "diff" prints what Git does, apart from the line of code
// Git names after the @@ signs, and returns it.
func (p pair) sameDiff(args ...string) string {
	p.grove.T.Helper()
	grove := p.grove.MustRunGrove(append([]string{"diff"}, args...)...).Stdout
	git := p.git.MustRunGit(append([]string{"diff", "--no-renames", "--no-indent-heuristic"}, args...)...).Stdout
	git = regexp.MustCompile(`(?m)^(@@[^@\n]*@@).*$`).ReplaceAllString(git, "$1")
	if grove != git {
		p.grove.T.Fatalf("diff %q differs\ngrove:\n%s\ngit:\n%s", args, grove, git)
	}
	return grove
}

// changedProject is a commit followed by every kind of change to the folder.
func changedProject(t *testing.T) pair {
	p := newPair(t)
	setCommitIdentity(p.grove, "1700000000 +0530")
	setCommitIdentity(p.git, "1700000000 +0530")
	for path, data := range map[string]string{
		"edit": "one\ntwo\nthree\n", "gone": "g\n", "sub/deep/with space": "s\n", "bin": "a\x00b",
		"same": "s\n", "swap": "a file\n", "crlf": "a\r\nb\r\n", "staged": "old\n",
	} {
		p.write(path, data)
	}
	p.add(".")
	p.commit("one")
	for path, data := range map[string]string{
		"edit": "one\n2\nthree\nfour", "sub/deep/with space": "t\n", "bin": "a\x00c", "crlf": "a\r\nc\r\n",
		"untracked": "u\n",
	} {
		p.write(path, data)
	}
	p.remove("gone")
	p.remove("swap")
	p.write("swap/inside", "now a folder\n")
	return p
}

func TestDiffOfTheFolderMatchesGit(t *testing.T) {
	p := changedProject(t)
	if p.sameDiff() == "" {
		t.Fatal("nothing shown")
	}
	// Once staged, a change is no longer in this diff.
	p.add("edit")
	if got := p.sameDiff(); strings.Contains(got, "a/edit") {
		t.Errorf("edit is staged:\n%s", got)
	}
	// Run from a folder inside, it still shows the whole project.
	res := p.grove.RunGroveIn(filepath.Join(p.grove.Dir, "sub"), "diff")
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "a/bin") {
		t.Errorf("from sub: exit=%d stdout=%q", res.ExitCode, res.Stdout)
	}
	assertNoLock(t, p.grove)
}

func TestDiffOfACleanFolderAndMistakes(t *testing.T) {
	e := initEnv(t)
	if got := output(e, "diff"); got != "" {
		t.Errorf("empty project: %q", got)
	}
	e.WriteFile("a", []byte("a\n"))
	e.MustRunGrove("add", "a")
	// A file saved again with the same content is not a change.
	e.WriteFile("a", []byte("a\n"))
	if got := output(e, "diff"); got != "" {
		t.Errorf("unchanged: %q", got)
	}
	if err := os.Remove(filepath.Join(e.Dir, "a")); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, t.TempDir(), filepath.Join(e.Dir, "a"))
	if res := e.MustRunGrove("diff"); res.Stdout != "" || strings.Count(res.Stderr, "warning:") != 1 {
		t.Errorf("link: stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}
	for _, args := range [][]string{{"diff", "x"}, {"diff", "--nope"}, {"diff", "--staged", "x"}, {"diff", "HEAD", "--staged"}, {"diff", "nope", "HEAD"}} {
		if res := e.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %q: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}
}

func TestDiffStagedMatchesGit(t *testing.T) {
	p := changedProject(t)
	if got := p.sameDiff("--staged"); got != "" {
		t.Fatalf("nothing is staged: %q", got)
	}
	p.add(".")
	p.write("edit", "changed again after staging\n")
	if got := p.sameDiff("--staged"); strings.Contains(got, "after staging") || !strings.Contains(got, "a/edit") {
		t.Fatalf("staged diff:\n%s", got)
	}
	p.sameDiff() // and only the later edit is left unstaged
}

func TestDiffStagedBeforeTheFirstCommit(t *testing.T) {
	p := newPair(t)
	p.write("a", "a\n")
	p.write("d/b", "")
	p.add(".")
	if p.sameDiff("--staged") == "" {
		t.Fatal("nothing shown")
	}
}

func TestDiffBetweenCommitsMatchesGit(t *testing.T) {
	p := changedProject(t)
	first := output(p.grove, "rev-parse", "HEAD")
	p.add(".")
	p.commit("two")
	second := output(p.grove, "rev-parse", "HEAD")
	p.write("edit", "not committed, so not shown\n")

	got := p.sameDiff(first, second)
	if !strings.Contains(got, "a/edit") || strings.Contains(got, "not committed") {
		t.Fatalf("between the commits:\n%s", got)
	}
	p.sameDiff(second, first)
	p.sameDiff(first[:7], "HEAD")
	p.sameDiff("HEAD", "HEAD")
	p.grove.MustRunGrove("branch", "b")
	p.git.MustRunGit("branch", "b")
	p.sameDiff("b", first)

	// Only commits can be compared.
	blob := output(p.grove, "hash-object", "edit")
	for _, args := range [][]string{{"diff", first, blob}, {"diff", strings.Repeat("0", 40), first}} {
		if res := p.grove.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %q: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}
}

// A blob that cannot be read stops the diff between two files, not inside one.
func TestDiffWithADamagedObject(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("a", []byte("a\n"))
	e.WriteFile("b", []byte("b\n"))
	e.MustRunGrove("add", ".")
	e.WriteFile("a", []byte("changed a\n"))
	e.WriteFile("b", []byte("changed b\n"))
	id := output(e, "hash-object", "b")
	e.MustRunGrove("add", "b")
	object := filepath.Join(e.Dir, ".grove", "objects", id[:2], id[2:])
	if err := os.Chmod(object, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(object, []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.WriteFile("b", []byte("changed again\n"))
	res := e.RunGrove("diff")
	if res.ExitCode == 0 || !strings.HasSuffix(res.Stdout, "-a\n+changed a\n") {
		t.Errorf("exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
}
