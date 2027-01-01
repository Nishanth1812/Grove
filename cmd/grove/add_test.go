package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/testutil"
)

// pair is a Grove project and a Git one that are given the same files.
type pair struct{ grove, git *testutil.Env }

func newPair(t *testing.T) pair {
	p := pair{testutil.New(t), testutil.New(t)}
	p.grove.MustRunGrove("init")
	p.git.MustRunGit("init")
	p.git.MustRunGit("config", "core.quotepath", "false")
	return p
}

func (p pair) write(path, content string) {
	p.grove.T.Helper()
	p.grove.WriteFile(path, []byte(content))
	p.git.WriteFile(path, []byte(content))
}

func (p pair) remove(path string) {
	p.grove.T.Helper()
	for _, env := range []*testutil.Env{p.grove, p.git} {
		if err := os.RemoveAll(filepath.Join(env.Dir, filepath.FromSlash(path))); err != nil {
			env.T.Fatal(err)
		}
	}
}

func (p pair) add(paths ...string) {
	p.grove.T.Helper()
	p.grove.MustRunGrove(append([]string{"add"}, paths...)...)
	p.git.MustRunGit(append([]string{"add"}, paths...)...)
}

// sameList checks that both staging lists match and returns the listed paths.
func (p pair) sameList() []string {
	p.grove.T.Helper()
	grove := p.grove.MustRunGrove("ls-files", "--stage").Stdout
	if git := p.git.MustRunGit("ls-files", "--stage").Stdout; grove != git {
		p.grove.T.Fatalf("staging lists differ\ngrove:\n%s\ngit:\n%s", grove, git)
	}
	return stagedPaths(grove)
}

func stagedPaths(out string) []string {
	var paths []string
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if _, path, ok := strings.Cut(line, "\t"); ok {
			paths = append(paths, path)
		}
	}
	return paths
}

func staged(env *testutil.Env) string {
	env.T.Helper()
	return strings.Join(stagedPaths(env.MustRunGrove("ls-files", "--stage").Stdout), " ")
}

func TestAddMatchesRealGit(t *testing.T) {
	p := newPair(t)
	p.write("foo.txt", "file\n")
	p.write("foo/bar.txt", "bar\n")
	p.write("foo/sub/deep.txt", "deep\n")
	p.write("hello world.txt", "spaces\n")
	p.write("café.txt", "unicode\n")
	p.write("crlf.txt", "a\r\nb\r\n")
	p.write("left.txt", "not added\n")

	p.add("hello world.txt", "café.txt", "crlf.txt", "foo.txt")
	if got := p.sameList(); len(got) != 4 {
		t.Fatalf("listed %v", got)
	}
	p.add("foo")
	p.sameList()

	// Adding again replaces the line.
	p.write("foo.txt", "file v2\n")
	p.add("foo.txt", "foo.txt")
	p.sameList()

	p.add(".")
	if got := p.sameList(); len(got) != 7 {
		t.Fatalf("listed %v", got)
	}
	assertNoLock(t, p.grove)
}

func TestAddExecutableFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no executable bit")
	}
	p := newPair(t)
	p.write("run.sh", "#!/bin/sh\n")
	for _, env := range []*testutil.Env{p.grove, p.git} {
		if err := os.Chmod(filepath.Join(env.Dir, "run.sh"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p.write("others.sh", "#!/bin/sh\n")
	for _, env := range []*testutil.Env{p.grove, p.git} {
		if err := os.Chmod(filepath.Join(env.Dir, "others.sh"), 0o654); err != nil {
			t.Fatal(err)
		}
	}
	p.add("run.sh", "others.sh")
	p.sameList()
}

func TestAddKeepsTheListedModeOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("elsewhere the mode comes from the file")
	}
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("run.sh", []byte("v1\n"))
	env.MustRunGrove("add", "run.sh")

	file := filepath.Join(env.Dir, ".grove", index.FileName)
	entries, err := index.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	entries[0].Mode = "100755"
	if err := index.Write(file, entries); err != nil {
		t.Fatal(err)
	}

	env.WriteFile("run.sh", []byte("v2\n"))
	env.MustRunGrove("add", "run.sh")
	if out := env.MustRunGrove("ls-files", "--stage").Stdout; !strings.HasPrefix(out, "100755 ") {
		t.Fatalf("mode lost: %s", out)
	}

	// A new letter case is still the same file.
	if err := os.Rename(filepath.Join(env.Dir, "run.sh"), filepath.Join(env.Dir, "Run.sh")); err != nil {
		t.Fatal(err)
	}
	env.MustRunGrove("add", "Run.sh")
	if out := env.MustRunGrove("ls-files", "--stage").Stdout; !strings.HasPrefix(out, "100755 ") || !strings.HasSuffix(out, "\tRun.sh\n") {
		t.Fatalf("mode lost on rename: %s", out)
	}
}

func TestAddTakesDeletedFilesOffTheList(t *testing.T) {
	p := newPair(t)
	p.write("a.txt", "a\n")
	p.write("b.txt", "b\n")
	p.write("dir/c.txt", "c\n")
	p.write("dir/d.txt", "d\n")
	p.add(".")

	p.remove("a.txt")
	p.add("a.txt")
	p.sameList()

	p.remove("dir/c.txt")
	p.add("dir")
	p.sameList()

	p.remove("b.txt")
	p.remove("dir")
	p.add(".")
	if got := p.sameList(); len(got) != 0 {
		t.Fatalf("listed %v", got)
	}
}

func TestAddWhenFilesAndFoldersSwap(t *testing.T) {
	for _, target := range []string{".", "x/y"} {
		t.Run("file to folder, add "+target, func(t *testing.T) {
			p := newPair(t)
			p.write("x", "file\n")
			p.add("x")
			p.remove("x")
			p.write("x/y", "inside\n")
			p.add(target)
			if got := p.sameList(); strings.Join(got, " ") != "x/y" {
				t.Fatalf("listed %v", got)
			}
		})
	}
	for _, target := range []string{".", "x"} {
		t.Run("folder to file, add "+target, func(t *testing.T) {
			p := newPair(t)
			p.write("x/y/z", "inside\n")
			p.add(".")
			p.remove("x")
			p.write("x", "file\n")
			p.add(target)
			if got := p.sameList(); strings.Join(got, " ") != "x" {
				t.Fatalf("listed %v", got)
			}
		})
	}
}

func TestAddFromSubfolderAndOnlyProjectFiles(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("top.txt", []byte("t\n"))
	env.WriteFile("a/one.txt", []byte("1\n"))
	env.WriteFile("a/b/two.txt", []byte("2\n"))
	env.WriteFile("a/.git/config", []byte("x\n"))
	env.WriteFile("a/b/c/.Grove/HEAD", []byte("x\n"))
	sub := filepath.Join(env.Dir, "a", "b")

	res := env.RunGroveIn(sub, "add", "two.txt", "../one.txt")
	if res.ExitCode != 0 {
		t.Fatal(res.Stderr)
	}
	if got := staged(env); got != "a/b/two.txt a/one.txt" {
		t.Fatalf("listed %q", got)
	}
	env.MustRunGrove("add", filepath.Join(env.Dir, "a"), filepath.Join(env.Dir, "top.txt"))
	if got := staged(env); got != "a/b/two.txt a/one.txt top.txt" {
		t.Fatalf("listed %q", got)
	}
}

func TestAddRefusesAndStagesNothing(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a.txt", []byte("a\n"))
	env.WriteFile("new.txt", []byte("n\n"))
	env.WriteFile("plain", []byte("p\n"))
	env.MustRunGrove("add", "a.txt")
	before := string(env.ReadFile(".grove/" + index.FileName))

	outside := filepath.Join(t.TempDir(), "out.txt")
	if err := os.WriteFile(outside, []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"missing.txt", "missing/deeper.txt", "plain/child", "", "-A",
		outside, "..", ".grove", ".grove/HEAD", ".GROVE/config",
		// Other spellings Windows accepts for the same folders.
		"GROVE~1/HEAD", "sub/GIT~1/config", ".grove./HEAD", ".grove /HEAD",
	} {
		res := env.RunGrove("add", "new.txt", bad)
		if res.ExitCode == 0 || res.Stdout != "" || res.Stderr == "" {
			t.Errorf("add %q: exit=%d stderr=%q", bad, res.ExitCode, res.Stderr)
		}
		assertNoLock(t, env)
	}
	if res := env.RunGrove("add"); res.ExitCode == 0 {
		t.Error("add with no paths succeeded")
	}
	if got := string(env.ReadFile(".grove/" + index.FileName)); got != before {
		t.Fatalf("list changed:\n%s", got)
	}

	env.WriteFile(".grove/lock", nil)
	res := env.RunGrove("add", "new.txt")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "locked") {
		t.Fatalf("expected a lock error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
}

func TestAddDoesNotFollowLinkedFolders(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, outside, filepath.Join(env.Dir, "link"))
	env.WriteFile("real.txt", []byte("r\n"))

	for _, bad := range []string{"link", "link/secret.txt", "link/missing"} {
		if res := env.RunGrove("add", bad); res.ExitCode == 0 {
			t.Errorf("add %q succeeded", bad)
		}
	}
	res := env.MustRunGrove("add", ".")
	if !strings.Contains(res.Stderr, "link") {
		t.Errorf("expected a warning about the link, got %q", res.Stderr)
	}
	if got := staged(env); got != "real.txt" {
		t.Fatalf("listed %q", got)
	}
}

func linkFolder(t *testing.T, target, link string) {
	t.Helper()
	var err error
	if runtime.GOOS == "windows" {
		err = exec.Command("cmd", "/c", "mklink", "/J", link, target).Run()
	} else {
		err = os.Symlink(target, link)
	}
	if err != nil {
		t.Fatalf("link %s: %v", link, err)
	}
}

func TestAddSpellsPathsAsTheyAreOnDisk(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("Dir/ReadMe.md", []byte("v1\n"))
	if _, err := os.Stat(filepath.Join(env.Dir, "dir", "readme.md")); err != nil {
		t.Skip("this file system tells letter cases apart")
	}

	env.MustRunGrove("add", "dir/readme.MD")
	if got := staged(env); got != "Dir/ReadMe.md" {
		t.Fatalf("listed %q", got)
	}

	// A rename that only changes letter case replaces the line.
	old, renamed := filepath.Join(env.Dir, "Dir", "ReadMe.md"), filepath.Join(env.Dir, "Dir", "README.md")
	if err := os.Rename(old, renamed); err != nil {
		t.Fatal(err)
	}
	env.MustRunGrove("add", "Dir/README.md")
	if got := staged(env); got != "Dir/README.md" {
		t.Fatalf("listed %q", got)
	}
}

func TestMissingListStartsFromTheCurrentCommit(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("kept.txt", []byte("k\n"))
	env.WriteFile("dir/also.txt", []byte("a\n"))
	env.MustRunGrove("add", ".")
	env.MustRunGrove("commit", "-m", "first")
	want := env.MustRunGrove("ls-files", "--stage").Stdout

	if err := os.Remove(filepath.Join(env.Dir, ".grove", index.FileName)); err != nil {
		t.Fatal(err)
	}
	if got := env.MustRunGrove("ls-files", "--stage").Stdout; got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	env.WriteFile("new.txt", []byte("n\n"))
	env.MustRunGrove("add", "new.txt")
	if got := staged(env); got != "dir/also.txt kept.txt new.txt" {
		t.Fatalf("listed %q", got)
	}
}

func TestLsFilesErrors(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	if out := env.MustRunGrove("ls-files", "--stage").Stdout; out != "" {
		t.Fatalf("empty list printed %q", out)
	}
	for _, args := range [][]string{{"ls-files"}, {"ls-files", "-x"}, {"ls-files", "--stage", "a"}} {
		if res := env.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %v: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}
	env.WriteFile(".grove/"+index.FileName, []byte("grove-index 9\n"))
	for _, args := range [][]string{{"ls-files", "--stage"}, {"add", "."}} {
		res := env.RunGrove(args...)
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "version") {
			t.Errorf("grove %v: exit=%d stderr=%q", args, res.ExitCode, res.Stderr)
		}
	}
}

// A link above the project, like /var on macOS, still leads to its files.
func TestPathsThatReachTheProjectThroughALink(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("dir/a.txt", []byte("a\n"))
	env.WriteFile("b.txt", []byte("b\n"))
	alias := filepath.Join(t.TempDir(), "alias")
	linkFolder(t, env.Dir, alias)

	env.MustRunGrove("add", filepath.Join(alias, "dir", "a.txt"))
	if got := staged(env); got != "dir/a.txt" {
		t.Fatalf("listed %q", got)
	}
	env.MustRunGrove("rm", "--cached", filepath.Join(alias, "dir", "a.txt"))
	env.MustRunGrove("add", alias)
	if got := staged(env); got != "b.txt dir/a.txt" {
		t.Fatalf("listed %q", got)
	}
}

func TestAddFromInsideALinkToTheProject(t *testing.T) {
	for _, from := range [][]string{{".", "."}, {"dir", ".."}} {
		env := testutil.New(t)
		env.MustRunGrove("init")
		env.WriteFile("dir/a.txt", []byte("a\n"))
		env.WriteFile("b.txt", []byte("b\n"))
		alias := filepath.Join(t.TempDir(), "alias")
		linkFolder(t, env.Dir, alias)
		// A shell sets PWD to the path it came by.
		cwd := filepath.Join(alias, from[0])
		env.SetEnv("PWD", cwd)

		if res := env.RunGroveIn(cwd, "add", from[1]); res.ExitCode != 0 {
			t.Fatalf("add %s in %s: %s", from[1], from[0], res.Stderr)
		}
		if got := staged(env); got != "b.txt dir/a.txt" {
			t.Fatalf("listed %q", got)
		}
	}
}

func TestAddAcceptsRepeatedDeletedPaths(t *testing.T) {
	for _, args := range [][]string{{"a.txt", "a.txt"}, {"dir", "dir/b.txt"}, {".", "a.txt"}} {
		p := newPair(t)
		p.write("a.txt", "a\n")
		p.write("dir/b.txt", "b\n")
		p.write("c.txt", "c\n")
		p.add(".")
		p.remove("a.txt")
		p.remove("dir")
		p.add(args...)
		p.sameList()
	}
}

func TestAddAfterAFolderChangedLetterCase(t *testing.T) {
	setup := func() *testutil.Env {
		env := testutil.New(t)
		env.MustRunGrove("init")
		env.WriteFile("dir/a.txt", []byte("a\n"))
		env.WriteFile("dir/b.txt", []byte("b\n"))
		env.MustRunGrove("add", ".")
		if _, err := os.Stat(filepath.Join(env.Dir, "DIR")); err != nil {
			t.Skip("this file system tells letter cases apart")
		}
		if err := os.Rename(filepath.Join(env.Dir, "dir"), filepath.Join(env.Dir, "Dir")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(env.Dir, "Dir", "a.txt")); err != nil {
			t.Fatal(err)
		}
		return env
	}

	env := setup()
	env.MustRunGrove("add", "dir/a.txt")
	if got := staged(env); got != "dir/b.txt" {
		t.Fatalf("add dir/a.txt listed %q", got)
	}

	// Unlike Git, adding the folder under its new spelling takes the deleted
	// file off: a commit with both dir and Dir cannot be checked out where
	// letter case is ignored.
	env = setup()
	env.MustRunGrove("add", "Dir")
	if got := staged(env); got != "Dir/b.txt" {
		t.Fatalf("add Dir listed %q", got)
	}
}

// A commit made on Linux can hold two files that differ only in letter case.
func TestAddKeepsOtherFilesThatDifferOnlyInCase(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("A.txt", []byte("v1\n"))
	env.WriteFile("Dir/x.txt", []byte("x\n"))
	env.MustRunGrove("add", ".")
	file := filepath.Join(env.Dir, ".grove", index.FileName)
	entries, err := index.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		e.Path = strings.ToLower(e.Path)
		entries = append(entries, e)
	}
	if err := index.Write(file, entries); err != nil {
		t.Fatal(err)
	}

	env.WriteFile("A.txt", []byte("v2\n"))
	env.MustRunGrove("add", "A.txt")
	if got := staged(env); got != "A.txt Dir/x.txt a.txt dir/x.txt" {
		t.Fatalf("add A.txt listed %q", got)
	}
	if err := os.Remove(filepath.Join(env.Dir, "Dir", "x.txt")); err != nil {
		t.Fatal(err)
	}
	env.MustRunGrove("add", "Dir/x.txt")
	if got := staged(env); got != "A.txt a.txt dir/x.txt" {
		t.Fatalf("add Dir/x.txt listed %q", got)
	}
}

func TestStageRefusesALink(t *testing.T) {
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(r.WorkTree, "swapped")); err != nil {
		t.Skipf("symlinks not permitted: %v", err)
	}
	// As if the file turned into a link after the folder was listed.
	if got, err := stage(r, nil, []target{{"swapped", true, false}}, []string{"swapped"}, io.Discard); err == nil {
		t.Fatalf("staged %+v", got)
	}
}

func TestAddRefusesALinkedFile(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("real.txt", []byte("r\n"))
	if err := os.Symlink(filepath.Join(env.Dir, "real.txt"), filepath.Join(env.Dir, "link.txt")); err != nil {
		t.Skipf("symlinks not permitted: %v", err)
	}
	if res := env.RunGrove("add", "link.txt"); res.ExitCode == 0 {
		t.Fatal("added a symbolic link")
	}
	if got := staged(env); got != "" {
		t.Fatalf("listed %q", got)
	}
}

func TestAddLeavesOutIgnoredFiles(t *testing.T) {
	p := newPair(t)
	p.write("tracked.log", "v1\n")
	p.write("out/tracked.txt", "v1\n")
	p.add(".")

	p.grove.WriteFile(".groveignore", []byte("*.log\nout/\n.env\n"))
	p.git.WriteFile(".groveignore", []byte("*.log\nout/\n.env\n"))
	p.git.WriteFile(".git/info/exclude", []byte("*.log\nout/\n.env\n"))
	p.write(".env", "secret\n")
	p.write("new.log", "x\n")
	p.write("out/new.txt", "x\n")
	p.write("sub/.env", "secret\n")
	p.write("sub/ok.txt", "x\n")
	// Ignoring only hides untracked files.
	p.write("tracked.log", "v2\n")
	p.write("out/tracked.txt", "v2\n")

	p.add(".")
	want := ".groveignore out/tracked.txt sub/ok.txt tracked.log"
	if got := strings.Join(p.sameList(), " "); got != want {
		t.Fatalf("listed %q", got)
	}
	p.grove.MustRunGrove("add", "out", "tracked.log", "sub")
	if got := staged(p.grove); got != want {
		t.Fatalf("listed %q", got)
	}
}

func TestAddRefusesAnIgnoredPathByName(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile(".groveignore", []byte(".env\nout/\n"))
	env.WriteFile(".env", []byte("secret\n"))
	env.WriteFile("out/a.txt", []byte("a\n"))
	env.WriteFile("ok.txt", []byte("ok\n"))

	for _, path := range []string{".env", "out", "out/a.txt"} {
		res := env.RunGrove("add", "ok.txt", path)
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "ignored") {
			t.Errorf("add %q: exit=%d stderr=%q", path, res.ExitCode, res.Stderr)
		}
	}
	if got := staged(env); got != "" {
		t.Fatalf("listed %q", got)
	}

	env.WriteFile(".groveignore", []byte("!nothing\n"))
	res := env.MustRunGrove("add", ".env")
	if !strings.Contains(res.Stderr, "!nothing") {
		t.Fatalf("no warning: %q", res.Stderr)
	}
}

// A listed folder does not make an ignored file of the same name listed.
func TestAddRefusesAnIgnoredFileThatReplacedAListedFolder(t *testing.T) {
	p := newPair(t)
	p.write("foo/bar", "v\n")
	p.add(".")
	p.ignore("foo\n")
	p.remove("foo")
	p.write("foo", "secret\n")

	if res := p.git.RunGit("add", "foo"); res.ExitCode == 0 {
		t.Fatal("expected Git to refuse")
	}
	res := p.grove.RunGrove("add", "foo")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "ignored") {
		t.Fatalf("exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	// Git still unlists foo/bar here; in Grove a failed add changes nothing.
	if got := staged(p.grove); got != "foo/bar" {
		t.Fatalf("listed %q", got)
	}
}

func TestAddByNameAfterAnIgnoredListedPathChangedLetterCase(t *testing.T) {
	for _, path := range []string{"Tracked.log", "Out", "Out/tracked.txt"} {
		env := testutil.New(t)
		env.MustRunGrove("init")
		env.WriteFile("tracked.log", []byte("v1\n"))
		env.WriteFile("out/tracked.txt", []byte("v1\n"))
		env.MustRunGrove("add", ".")
		if _, err := os.Stat(filepath.Join(env.Dir, "OUT")); err != nil {
			t.Skip("this file system tells letter cases apart")
		}
		env.WriteFile(".groveignore", []byte("*.log\nout/\n"))
		for old, renamed := range map[string]string{"tracked.log": "Tracked.log", "out": "Out"} {
			if err := os.Rename(filepath.Join(env.Dir, old), filepath.Join(env.Dir, renamed)); err != nil {
				t.Fatal(err)
			}
		}

		env.WriteFile("Out/untracked.txt", []byte("x\n"))
		if res := env.RunGrove("add", path); res.ExitCode != 0 {
			t.Errorf("add %s: %s", path, res.Stderr)
		}
		// The renamed path takes its new spelling, and nothing new slips in.
		want := "Out/tracked.txt tracked.log"
		if path == "Tracked.log" {
			want = "Tracked.log out/tracked.txt"
		}
		if got := staged(env); got != want {
			t.Errorf("add %s listed %q, want %q", path, got, want)
		}
	}
}

func TestAddHandlesAFileAndFolderSwapThatChangesCase(t *testing.T) {
	skipUnlessCaseIgnored(t)
	for _, tc := range []struct{ name, first, second, arg, want string }{
		{"file to folder", "foo", "Foo/bar.txt", "Foo/bar.txt", "Foo/bar.txt"},
		{"file to folder, folder arg", "foo", "Foo/bar.txt", "Foo", "Foo/bar.txt"},
		{"folder to file", "foo/bar.txt", "Foo", "Foo", "Foo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPair(t)
			p.write(tc.first, "1")
			p.add(tc.first)
			p.remove(strings.Split(tc.first, "/")[0])
			p.write(tc.second, "2")
			p.grove.MustRunGrove("add", tc.arg)
			if got := strings.Join(stagedPaths(output(p.grove, "ls-files", "--stage")), " "); got != tc.want {
				t.Fatalf("staged %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAddAllKeepsBothListedCaseSpellings(t *testing.T) {
	skipUnlessCaseIgnored(t)
	e := initEnv(t)
	e.WriteFile("A.txt", []byte("x"))
	id := output(e, "hash-object", "-w", "A.txt")
	e.WriteFile(".grove/grove-index", []byte("grove-index 1\n100644 "+id+" 1 0 \"A.txt\"\n100644 "+id+" 1 0 \"a.txt\"\n"))
	e.MustRunGrove("add", ".")
	if got := strings.Join(stagedPaths(output(e, "ls-files", "--stage")), " "); got != "A.txt a.txt" {
		t.Fatalf("staged %q", got)
	}
	// Once the file is really gone, both go.
	os.Remove(filepath.Join(e.Dir, "A.txt"))
	e.MustRunGrove("add", ".")
	if got := output(e, "ls-files", "--stage"); got != "" {
		t.Fatalf("staged %q", got)
	}
}

func TestAddAllKeepsAListedFileThatBecameALink(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("a.txt", []byte("a"))
	e.WriteFile("t.txt", []byte("t"))
	e.MustRunGrove("add", ".")
	os.Remove(filepath.Join(e.Dir, "a.txt"))
	if err := os.Symlink("t.txt", filepath.Join(e.Dir, "a.txt")); err != nil {
		t.Skip(err)
	}
	e.MustRunGrove("add", ".")
	if got := strings.Join(stagedPaths(output(e, "ls-files", "--stage")), " "); got != "a.txt t.txt" {
		t.Fatalf("staged %q", got)
	}
}

func TestFailedAddStoresNothing(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("good", []byte("g"))
	if res := e.RunGrove("add", "good", "missing"); res.ExitCode == 0 {
		t.Fatal("expected failure")
	}
	if res := e.RunGrove("commit", "-m", "x"); res.ExitCode == 0 {
		t.Fatal("expected failure")
	}
	files, _ := filepath.Glob(filepath.Join(e.Dir, ".grove", "objects", "*", "*"))
	if len(files) != 0 {
		t.Fatalf("objects left: %v", files)
	}
}

func TestAddWithManyArgumentsMatchesGit(t *testing.T) {
	p := newPair(t)
	p.write("d/x", "x")
	p.write("d/y", "y")
	p.write("f", "f")
	p.add("d", "d/x", "f", "f", ".")
	p.sameList()
	p.remove("d")
	p.write("d", "now a file")
	p.remove("f")
	p.write("f/g", "now a folder")
	p.add("f/g", "d")
	p.sameList()
}

func TestAddDoesNotTrustATimeNewerThanItsStart(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("f", []byte("x"))
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(e.Dir, "f"), later, later)
	e.MustRunGrove("add", "f")
	fields := strings.Fields(strings.Split(string(e.ReadFile(".grove/grove-index")), "\n")[1])
	if fields[3] != "0" {
		t.Fatalf("recorded time %s for a file newer than the add", fields[3])
	}
}

func TestAddAllListsEachCaseSpellingOnce(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("A.txt", []byte("upper"))
	e.WriteFile("a.txt", []byte("lower"))
	if string(e.ReadFile("A.txt")) != "upper" {
		t.Skip("needs a file system that tells letter case apart")
	}
	e.MustRunGrove("add", ".")
	if err := os.Remove(filepath.Join(e.Dir, "A.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.txt", filepath.Join(e.Dir, "A.txt")); err != nil {
		t.Skipf("symlinks not permitted: %v", err)
	}
	e.MustRunGrove("add", ".")
	if got := strings.Join(stagedPaths(output(e, "ls-files", "--stage")), " "); got != "A.txt a.txt" {
		t.Fatalf("staged %q", got)
	}
}

func TestAddRefusesARootedPathOutsideTheProject(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows paths")
	}
	e := initEnv(t)
	e.WriteFile("Windows/x", []byte("x"))
	if res := e.RunGrove("add", `\Windows\x`); res.ExitCode == 0 {
		t.Fatalf("staged %s", output(e, "ls-files", "--stage"))
	}
	// A drive-relative path on this drive still means the current folder.
	e.MustRunGrove("add", filepath.VolumeName(e.Dir)+"Windows/x")
}

func TestAddAllSkipsAnUnsafeName(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("ok", []byte("ok"))
	e.WriteFile("git~1", []byte("x"))
	res := e.MustRunGrove("add", ".")
	if !strings.Contains(res.Stderr, "git~1") {
		t.Errorf("no warning: %q", res.Stderr)
	}
}

func TestAddAllIgnoresALeftoverInitFolder(t *testing.T) {
	e := initEnv(t)
	e.WriteFile(".grove-init-123/config", []byte("x"))
	e.WriteFile("a", []byte("a"))
	e.MustRunGrove("add", ".")
	if got := strings.Join(stagedPaths(output(e, "ls-files", "--stage")), " "); got != "a" {
		t.Fatalf("staged %q", got)
	}
}

func skipUnlessCaseIgnored(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "probe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "PROBE")); err != nil {
		t.Skip("needs a file system that ignores case")
	}
}

func TestAddAllKeepsFilesUnderAFolderThatBecameALink(t *testing.T) {
	e := initEnv(t)
	e.WriteFile("sub/a.txt", []byte("a"))
	e.WriteFile("sub/deep/b.txt", []byte("b"))
	e.MustRunGrove("add", ".")
	if err := os.RemoveAll(filepath.Join(e.Dir, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(e.Dir, "sub")); err != nil {
		t.Skipf("symlinks not permitted: %v", err)
	}
	e.MustRunGrove("add", ".")
	if got := strings.Join(stagedPaths(output(e, "ls-files", "--stage")), " "); got != "sub/a.txt sub/deep/b.txt" {
		t.Fatalf("staged %q", got)
	}
}

func TestAddAllKeepsListedFilesInAFolderNamedLikeALeftover(t *testing.T) {
	e := initEnv(t)
	e.WriteFile(".grove-init-1/a", []byte("a"))
	e.WriteFile("sub/.grove-init-2/b", []byte("b"))
	e.MustRunGrove("add", ".grove-init-1/a", "sub/.grove-init-2/b")
	e.MustRunGrove("add", ".")
	if got := strings.Join(stagedPaths(output(e, "ls-files", "--stage")), " "); got != ".grove-init-1/a sub/.grove-init-2/b" {
		t.Fatalf("staged %q", got)
	}
}

func TestAddOfAnEmptyFolderDropsTheFileItReplaced(t *testing.T) {
	skipUnlessCaseIgnored(t)
	e := initEnv(t)
	e.WriteFile("foo", []byte("f"))
	e.MustRunGrove("add", "foo")
	if err := os.Remove(filepath.Join(e.Dir, "foo")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(e.Dir, "Foo"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.MustRunGrove("add", "Foo")
	if got := output(e, "ls-files", "--stage"); got != "" {
		t.Fatalf("staged %q", got)
	}
}

func TestRmShowsHelp(t *testing.T) {
	e := initEnv(t)
	for _, args := range [][]string{{"rm", "-h"}, {"rm", "--cached", "-h"}, {"rm", "--cached", "--help"}} {
		if res := e.RunGrove(args...); res.ExitCode != 0 || !strings.HasPrefix(res.Stdout, "usage: grove rm") {
			t.Errorf("grove %q: exit=%d stdout=%q stderr=%q", args, res.ExitCode, res.Stdout, res.Stderr)
		}
	}
}

func TestAddAllKeepsTheOtherSpellingWhenBothWereListed(t *testing.T) {
	skipUnlessCaseIgnored(t)
	e := initEnv(t)
	e.WriteFile("A.txt", []byte("x"))
	id := output(e, "hash-object", "-w", "A.txt")
	e.WriteFile(".grove/grove-index", []byte("grove-index 1\n100644 "+id+" 1 0 \"A.txt\"\n100644 "+id+" 1 0 \"a.txt\"\n"))
	// The one file on disk now has a third spelling.
	if err := os.Rename(filepath.Join(e.Dir, "A.txt"), filepath.Join(e.Dir, "a.TXT")); err != nil {
		t.Fatal(err)
	}
	e.MustRunGrove("add", ".")
	if got := strings.Join(stagedPaths(output(e, "ls-files", "--stage")), " "); got != "A.txt a.txt" {
		t.Fatalf("staged %q", got)
	}
}

func TestAddOfAFolderThatChangedCaseDropsWhatLeftIt(t *testing.T) {
	skipUnlessCaseIgnored(t)
	e := initEnv(t)
	e.WriteFile("foo/bar.txt", []byte("b"))
	e.WriteFile("foo/stays.txt", []byte("s"))
	e.MustRunGrove("add", ".")
	if err := os.RemoveAll(filepath.Join(e.Dir, "foo")); err != nil {
		t.Fatal(err)
	}
	e.WriteFile("Foo/other.txt", []byte("o"))
	e.WriteFile("Foo/stays.txt", []byte("s"))
	e.MustRunGrove("add", "Foo")
	if got := strings.Join(stagedPaths(output(e, "ls-files", "--stage")), " "); got != "Foo/other.txt Foo/stays.txt" {
		t.Fatalf("staged %q", got)
	}
}

// Directory walks go by size and time, as status does, so an unchanged file is
// not read again. Explicitly named files and untrusted times are always read.
func TestAddReadsOnlyWhatMayHaveChanged(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	file := filepath.Join(env.Dir, "a.txt")
	then := time.Now().Add(-time.Hour)
	write := func(content string, at time.Time) {
		t.Helper()
		env.WriteFile("a.txt", []byte(content))
		if err := os.Chtimes(file, at, at); err != nil {
			t.Fatal(err)
		}
	}
	checkStaged := func(args []string, want, when string) {
		t.Helper()
		env.MustRunGrove(args...)
		id, err := object.Hash(object.TypeBlob, []byte(want))
		if err != nil {
			t.Fatal(err)
		}
		if got := output(env, "ls-files", "--stage"); !strings.Contains(got, id) {
			t.Errorf("%s: staged %q, want the blob of %q", when, got, want)
		}
	}
	write("alpha\n", then)
	checkStaged([]string{"add", "a.txt"}, "alpha\n", "first add")

	// Changing content but neither size nor time is skipped by a directory walk,
	// while explicitly naming the file always reads and stages its current content.
	write("ALPHA\n", then)
	checkStaged([]string{"add", "."}, "alpha\n", "dir walk same size and time")
	checkStaged([]string{"add", "a.txt"}, "ALPHA\n", "explicit file same size and time")

	write("Alpha\n", then.Add(time.Second))
	checkStaged([]string{"add", "."}, "Alpha\n", "same size, another time")
	write("alphabet\n", then.Add(time.Second))
	checkStaged([]string{"add", "."}, "alphabet\n", "another size, same time")

	// A blob that is gone is stored again.
	id, err := object.Hash(object.TypeBlob, []byte("alphabet\n"))
	if err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(env.Dir, ".grove", "objects", id[:2], id[2:])
	if err := os.Remove(blob); err != nil {
		t.Fatal(err)
	}
	checkStaged([]string{"add", "."}, "alphabet\n", "blob gone")
	if _, err := os.Stat(blob); err != nil {
		t.Errorf("blob not stored again: %v", err)
	}

	// Without a time to trust, the file is read.
	list := filepath.Join(env.Dir, ".grove", index.FileName)
	entries, err := index.Read(list)
	if err != nil {
		t.Fatal(err)
	}
	entries[0].MTime = 0
	if err := index.Write(list, entries); err != nil {
		t.Fatal(err)
	}
	write("ALPHABET\n", then.Add(time.Second))
	checkStaged([]string{"add", "."}, "ALPHABET\n", "no trusted time")
}

func TestAddRefusesPartialCaseRenameOfFolder(t *testing.T) {
	skipUnlessCaseIgnored(t)
	e := initEnv(t)
	e.WriteFile("Dir/a", []byte("a\n"))
	e.WriteFile("Dir/b", []byte("b\n"))
	commitAll(e, "base")

	if err := os.Rename(filepath.Join(e.Dir, "Dir"), filepath.Join(e.Dir, "dir")); err != nil {
		t.Fatal(err)
	}
	// Staging only one file under the renamed folder would mix Dir/b and dir/a,
	// creating a commit that cannot be checked out on this disk.
	res := e.RunGrove("add", "dir/a")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "letter case") {
		t.Fatalf("expected case-collision refusal, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	// Staging the whole folder succeeds and produces a checkout-safe commit.
	e.MustRunGrove("add", "dir")
	c2 := output(e, "commit", "-m", "renamed folder")
	e.MustRunGrove("checkout", "HEAD")
	e.MustRunGrove("checkout", c2)
}

func TestAddStagesDeletedFileUnderAlternateCase(t *testing.T) {
	skipUnlessCaseIgnored(t)
	e := initEnv(t)
	e.WriteFile("a", []byte("one\n"))
	commitAll(e, "base")
	if err := os.Rename(filepath.Join(e.Dir, "a"), filepath.Join(e.Dir, "A")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.Dir, "A")); err != nil {
		t.Fatal(err)
	}
	e.MustRunGrove("add", "A")
	if got := output(e, "ls-files", "--stage"); got != "" {
		t.Fatalf("expected deletion staged, got %q", got)
	}
}

func TestAddWarnsWhenStagingUntouchedConflictMarkers(t *testing.T) {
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
	res := e.MustRunGrove("add", ".")
	if !strings.Contains(res.Stderr, "conflict markers") {
		t.Fatalf("expected warning about conflict markers, got stderr=%q", res.Stderr)
	}
}

func TestAddReportsHelpfulErrorForWildcardsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows wildcard test")
	}
	e := initEnv(t)
	e.WriteFile("a.go", []byte("package a\n"))
	res := e.RunGrove("add", "*.go")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "wildcard") {
		t.Fatalf("expected wildcard hint, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
}
