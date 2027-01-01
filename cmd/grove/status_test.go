package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/testutil"
)

// sameStatus checks that "status --short" prints what Git does and returns it.
func (p pair) sameStatus() string {
	p.grove.T.Helper()
	grove := p.grove.MustRunGrove("status", "--short").Stdout
	if git := p.git.MustRunGit("status", "--porcelain", "--no-renames").Stdout; grove != git {
		p.grove.T.Fatalf("status differs\ngrove:\n%s\ngit:\n%s", grove, git)
	}
	return grove
}

func (p pair) commit(message string) {
	p.grove.T.Helper()
	p.grove.MustRunGrove("commit", "-m", message)
	p.git.MustRunGit("commit", "-q", "-m", message)
}

// ignore gives both projects the same patterns and the same .groveignore file.
func (p pair) ignore(patterns string) {
	p.grove.T.Helper()
	p.write(".groveignore", patterns)
	p.git.WriteFile(".git/info/exclude", []byte(patterns))
}

func TestStatusMatchesRealGit(t *testing.T) {
	p := newPair(t)
	setCommitIdentity(p.grove, "1700000000 +0530")
	setCommitIdentity(p.git, "1700000000 +0530")
	p.ignore("*.log\nbuild/\n")

	// Before the first commit everything listed is new.
	p.write("a.txt", "a\n")
	p.write("dir/b.txt", "b\n")
	p.write("loose.txt", "loose\n")
	p.add("a.txt", "dir", ".groveignore")
	p.sameStatus()

	for _, name := range []string{"staged.txt", "unstaged.txt", "both.txt", "gone.txt", "unlisted.txt", "staged-gone.txt", "tracked.log", "deep/er/c.txt"} {
		p.write(name, "v1 of "+name+"\n")
	}
	p.add("staged.txt", "unstaged.txt", "both.txt", "gone.txt", "unlisted.txt", "staged-gone.txt", "deep")
	// Git needs -f to add an ignored file; Grove gets it from the list itself.
	p.git.MustRunGit("add", "-f", "tracked.log")
	p.grove.WriteFile(".groveignore", []byte("build/\n"))
	p.grove.MustRunGrove("add", "tracked.log")
	p.grove.WriteFile(".groveignore", []byte("*.log\nbuild/\n"))
	p.commit("first")
	if got := p.sameStatus(); got != "?? loose.txt\n" {
		t.Fatalf("after commit:\n%s", got)
	}

	p.write("staged.txt", "v2\n")
	p.add("staged.txt")
	p.write("unstaged.txt", "v2\n")
	p.write("both.txt", "v2\n")
	p.add("both.txt")
	p.write("both.txt", "v3\n")
	p.write("tracked.log", "v2\n")
	p.write("added.txt", "added\n")
	p.add("added.txt")
	p.write("added-then-gone.txt", "soon gone\n")
	p.add("added-then-gone.txt")
	p.remove("added-then-gone.txt")
	p.remove("gone.txt")
	p.remove("staged-gone.txt")
	p.add("staged-gone.txt")
	p.grove.MustRunGrove("rm", "--cached", "unlisted.txt")
	p.git.MustRunGit("rm", "-q", "--cached", "unlisted.txt")
	p.remove("deep/er/c.txt")
	p.write("new/folder/x.txt", "x\n")
	p.write("new/y.txt", "y\n")
	p.write("staged name.txt", "s\n")
	p.add("staged name.txt")
	p.write("dir/extra.txt", "e\n")
	p.write("dir/sub/z.txt", "z\n")
	p.write("with space.txt", "s\n")
	p.write("café.txt", "c\n")
	p.write("noise.log", "n\n")
	p.write("build/out.bin", "o\n")
	p.write("only-ignored/n.log", "n\n")
	got := p.sameStatus()
	for _, line := range []string{"MM both.txt", " M tracked.log", "AD added-then-gone.txt", "D  unlisted.txt", "?? unlisted.txt", "?? new/", `?? "with space.txt"`, `A  "staged name.txt"`} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}

	// The same facts from a subfolder, still relative to the top.
	if out := p.grove.RunGroveIn(filepath.Join(p.grove.Dir, "dir"), "status", "--short").Stdout; out != got {
		t.Fatalf("from a subfolder:\n%s", out)
	}
	assertNoLock(t, p.grove)
}

func TestStatusQuotesAwkwardNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow these characters in names")
	}
	p := newPair(t)
	p.write("tab\there", "t\n")
	p.write("line\nbreak", "l\n")
	p.write(`say "hi"`, "q\n")
	p.write("bell\a", "b\n")
	p.add("tab\there")
	p.sameStatus()
}

func TestStatusLongFormat(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	for _, want := range []string{"On branch main", "No commits yet", "nothing to commit, working tree clean"} {
		if out := env.MustRunGrove("status").Stdout; !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}

	env.WriteFile("kept.txt", []byte("k\n"))
	env.WriteFile("gone.txt", []byte("g\n"))
	env.MustRunGrove("add", ".")
	env.MustRunGrove("commit", "-m", "first")
	want := "On branch main\n\nnothing to commit, working tree clean\n"
	if out := env.MustRunGrove("status").Stdout; out != want {
		t.Fatalf("clean project:\n%q", out)
	}

	env.WriteFile("new file.txt", []byte("n\n"))
	env.MustRunGrove("add", "new file.txt")
	env.WriteFile("kept.txt", []byte("k2\n"))
	if err := os.Remove(filepath.Join(env.Dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	env.WriteFile("other/o.txt", []byte("o\n"))
	want = "On branch main\n" +
		"\nChanges to be committed:\n\tnew:      new file.txt\n" +
		"\nChanges not staged for commit:\n\tdeleted:  gone.txt\n\tmodified: kept.txt\n" +
		"\nUntracked files:\n\tother/\n"
	if out := env.MustRunGrove("status").Stdout; out != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out, want)
	}

	// A repository made before there was a staging list reads it from the commit.
	if err := os.Remove(filepath.Join(env.Dir, ".grove", index.FileName)); err != nil {
		t.Fatal(err)
	}
	if out := env.MustRunGrove("status", "--short").Stdout; out != " D gone.txt\n M kept.txt\n?? \"new file.txt\"\n?? other/\n" {
		t.Fatalf("without a list:\n%s", out)
	}

	head := strings.TrimSpace(env.MustRunGrove("rev-parse", "HEAD").Stdout)
	env.WriteFile(".grove/HEAD", []byte(head+"\n"))
	if out := env.MustRunGrove("status").Stdout; !strings.HasPrefix(out, "HEAD detached at "+head[:7]+"\n") {
		t.Fatalf("detached:\n%s", out)
	}
}

func TestStatusCatchesAnEditInTheSameInstant(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a.txt", []byte("one\n"))
	env.MustRunGrove("add", "a.txt")

	// Change the file but not its size or time, with the list written at that
	// same instant.
	file := filepath.Join(env.Dir, "a.txt")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	instant := info.ModTime()
	env.WriteFile("a.txt", []byte("two\n"))
	chtimes(t, file, instant)
	chtimes(t, filepath.Join(env.Dir, ".grove", index.FileName), instant)

	want := "AM a.txt\n"
	if out := env.MustRunGrove("status", "--short").Stdout; out != want {
		t.Fatalf("got %q", out)
	}
	// Writing the list again must not hide it.
	env.WriteFile("b.txt", []byte("b\n"))
	env.MustRunGrove("add", "b.txt")
	if out := env.MustRunGrove("status", "--short").Stdout; out != want+"A  b.txt\n" {
		t.Fatalf("after another add: %q", out)
	}
}

func chtimes(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestStatusErrorsAndWarnings(t *testing.T) {
	env := testutil.New(t)
	if res := env.RunGrove("status"); res.ExitCode == 0 || !strings.Contains(res.Stderr, "not a Grove repository") {
		t.Fatalf("outside a repository: exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	env.MustRunGrove("init")
	for _, args := range [][]string{{"status", "x"}, {"status", "--short", "x"}, {"status", "-s"}} {
		if res := env.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %v: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}

	env.WriteFile(".groveignore", []byte("/nope\n"))
	res := env.MustRunGrove("status", "--short")
	if res.Stdout != "?? .groveignore\n" || !strings.Contains(res.Stderr, "/nope") {
		t.Fatalf("stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}
	// Status only looks, so another command's lock does not stop it.
	env.WriteFile(".grove/lock", nil)
	env.MustRunGrove("status")
}

func TestStatusReadsIgnoreSetsAndSpacesAsGit(t *testing.T) {
	p := newPair(t)
	for _, name := range []string{"a", "b", "5", "x", "keep ", "[", "[a", "]", "-", "z"} {
		if runtime.GOOS == "windows" && strings.HasSuffix(name, " ") {
			continue
		}
		p.write(name, "1")
	}
	for _, pattern := range []string{"[!a]", "[[:digit:]]", "[![:digit:]]", "keep\\ ", "a   ", "[[:]*", "[]a]", "[!]a]", "[a-z-0]", "[a[:b]c:]", "[\\]]", "[a-]", "[-a]", "[z-a]", "[]- ]"} {
		p.grove.WriteFile(".groveignore", []byte(pattern+"\n"))
		p.git.WriteFile(".gitignore", []byte(pattern+"\n"))
		g := p.grove.MustRunGrove("status", "--short")
		w := p.git.MustRunGit("status", "--porcelain").Stdout
		strip := func(s string) string {
			s = strings.ReplaceAll(s, "?? .groveignore\n", "")
			return strings.ReplaceAll(s, "?? .gitignore\n", "")
		}
		if strip(g.Stdout) != strip(w) || g.Stderr != "" {
			t.Errorf("%q: grove %q %q, git %q", pattern, g.Stdout, g.Stderr, w)
		}
	}
}

// add keeps what was staged for such a file, so it is not reported as deleted.
func TestStatusOfAFileThatBecameALink(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("a", []byte("a"))
	commitAll(e, "one")
	if err := os.Remove(filepath.Join(e.Dir, "a")); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, t.TempDir(), filepath.Join(e.Dir, "a"))
	if got := e.MustRunGrove("status", "--short").Stdout; got != " T a\n" {
		t.Errorf("short status %q", got)
	}
	if got := output(e, "status"); !strings.Contains(got, "typechange:") {
		t.Errorf("status:\n%s", got)
	}
}

func TestStatusOfADirThatBecameALink(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("sub/a", []byte("a"))
	commitAll(e, "one")
	if err := os.RemoveAll(filepath.Join(e.Dir, "sub")); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, t.TempDir(), filepath.Join(e.Dir, "sub"))
	if got := e.MustRunGrove("status", "--short").Stdout; got != " T sub/a\n" {
		t.Errorf("short status %q, want %q", got, " T sub/a\n")
	}
}

func TestStatusDoesNotSayNothingToCommitDuringMerge(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("a", []byte("base\n"))
	commitAll(e, "base")
	e.MustRunGrove("checkout", "-b", "side")
	e.WriteFile("a", []byte("side\n"))
	commitAll(e, "side")
	e.MustRunGrove("checkout", "main")
	e.WriteFile("a", []byte("main\n"))
	commitAll(e, "main")

	if res := e.RunGrove("merge", "side"); res.ExitCode == 0 {
		t.Fatal("expected conflict")
	}
	// Resolve by keeping our exact version.
	e.WriteFile("a", []byte("main\n"))
	e.MustRunGrove("add", "a")
	st := e.MustRunGrove("status").Stdout
	if !strings.Contains(st, "All conflicts are fixed") {
		t.Fatalf("missing merge reminder:\n%s", st)
	}
	if strings.Contains(st, "nothing to commit") {
		t.Fatalf("contradictory clean message during merge:\n%s", st)
	}
}
