package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/testutil"
)

func setCommitIdentity(env *testutil.Env, date string) {
	env.SetEnv("GROVE_AUTHOR_DATE", date)
	env.SetEnv("GROVE_COMMITTER_DATE", date)
	env.SetEnv("GIT_AUTHOR_NAME", repo.DefaultUserName)
	env.SetEnv("GIT_AUTHOR_EMAIL", repo.DefaultUserEmail)
	env.SetEnv("GIT_AUTHOR_DATE", date)
	env.SetEnv("GIT_COMMITTER_NAME", repo.DefaultUserName)
	env.SetEnv("GIT_COMMITTER_EMAIL", repo.DefaultUserEmail)
	env.SetEnv("GIT_COMMITTER_DATE", date)
}

func TestCommitTreeMatchesRealGit(t *testing.T) {
	groveEnv := testutil.New(t)
	gitEnv := testutil.New(t)

	groveEnv.MustRunGrove("init")
	gitEnv.MustRunGit("init")

	// Commit 1: root commit with half-hour timezone (+0530).
	groveEnv.WriteFile("hello.txt", []byte("v1\n"))
	gitEnv.WriteFile("hello.txt", []byte("v1\n"))

	groveEnv.MustRunGrove("add", ".")
	groveTree1 := strings.TrimSpace(groveEnv.MustRunGrove("write-tree").Stdout)
	gitEnv.MustRunGit("add", "-A")
	gitTree1 := strings.TrimSpace(gitEnv.MustRunGit("write-tree").Stdout)
	if groveTree1 != gitTree1 {
		t.Fatalf("tree1 mismatch: grove=%s git=%s", groveTree1, gitTree1)
	}

	setCommitIdentity(groveEnv, "1700000000 +0530")
	setCommitIdentity(gitEnv, "1700000000 +0530")

	groveC1 := strings.TrimSpace(groveEnv.MustRunGrove("commit-tree", groveTree1, "-m", "Initial commit").Stdout)
	gitC1 := strings.TrimSpace(gitEnv.MustRunGit("commit-tree", gitTree1, "-m", "Initial commit").Stdout)
	if groveC1 != gitC1 {
		t.Fatalf("root commit ID mismatch:\ngrove: %s\ngit:   %s", groveC1, gitC1)
	}

	// Commit 2: child commit with single parent (using short parent ID) and negative offset.
	groveEnv.WriteFile("hello.txt", []byte("v2\n"))
	gitEnv.WriteFile("hello.txt", []byte("v2\n"))

	groveEnv.MustRunGrove("add", ".")
	groveTree2 := strings.TrimSpace(groveEnv.MustRunGrove("write-tree").Stdout)
	gitEnv.MustRunGit("add", "-A")
	gitTree2 := strings.TrimSpace(gitEnv.MustRunGit("write-tree").Stdout)

	setCommitIdentity(groveEnv, "1700003600 -0500")
	setCommitIdentity(gitEnv, "1700003600 -0500")

	groveC2 := strings.TrimSpace(groveEnv.MustRunGrove("commit-tree", groveTree2, "-p", groveC1[:7], "-m", "Second commit\n\nWith body details").Stdout)
	gitC2 := strings.TrimSpace(gitEnv.MustRunGit("commit-tree", gitTree2, "-p", gitC1, "-m", "Second commit\n\nWith body details").Stdout)
	if groveC2 != gitC2 {
		t.Fatalf("child commit ID mismatch:\ngrove: %s\ngit:   %s", groveC2, gitC2)
	}

	// Commit 3: merge-style commit with two parents.
	setCommitIdentity(groveEnv, "1700007200 +0000")
	setCommitIdentity(gitEnv, "1700007200 +0000")

	groveC3 := strings.TrimSpace(groveEnv.MustRunGrove("commit-tree", groveTree2, "-p", groveC2, "-p", groveC1, "-m", "Merge commit").Stdout)
	gitC3 := strings.TrimSpace(gitEnv.MustRunGit("commit-tree", gitTree2, "-p", gitC2, "-p", gitC1, "-m", "Merge commit").Stdout)
	if groveC3 != gitC3 {
		t.Fatalf("two-parent commit ID mismatch:\ngrove: %s\ngit:   %s", groveC3, gitC3)
	}
}

func TestCommitTreeErrors(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a.txt", []byte("hi\n"))
	env.MustRunGrove("add", "a.txt")
	blobID := strings.TrimSpace(env.MustRunGrove("hash-object", "-w", "a.txt").Stdout)
	treeID := strings.TrimSpace(env.MustRunGrove("write-tree").Stdout)

	t.Run("missing message fails", func(t *testing.T) {
		res := env.RunGrove("commit-tree", treeID)
		if res.ExitCode == 0 || res.Stdout != "" {
			t.Fatalf("expected failure, got exit=%d stdout=%q", res.ExitCode, res.Stdout)
		}
	})

	t.Run("blob passed as tree fails", func(t *testing.T) {
		res := env.RunGrove("commit-tree", blobID, "-m", "bad tree")
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "not a tree") {
			t.Fatalf("expected not-a-tree error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
		}
	})

	t.Run("non-commit parent fails", func(t *testing.T) {
		res := env.RunGrove("commit-tree", treeID, "-p", treeID, "-m", "bad parent")
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "not a commit") {
			t.Fatalf("expected not-a-commit error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
		}
	})

	t.Run("missing parent fails", func(t *testing.T) {
		res := env.RunGrove("commit-tree", treeID, "-p", "1234567890abcdef1234567890abcdef12345678", "-m", "missing parent")
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "not found") {
			t.Fatalf("expected not-found error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
		}
	})
}

func TestLogPrintsChainNewestFirst(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")

	env.WriteFile("file.txt", []byte("one\n"))
	env.MustRunGrove("add", ".")
	t1 := strings.TrimSpace(env.MustRunGrove("write-tree").Stdout)
	setCommitIdentity(env, "1700000000 +0530")
	c1 := strings.TrimSpace(env.MustRunGrove("commit-tree", t1, "-m", "First commit").Stdout)

	env.WriteFile("file.txt", []byte("two\n"))
	env.MustRunGrove("add", ".")
	t2 := strings.TrimSpace(env.MustRunGrove("write-tree").Stdout)
	setCommitIdentity(env, "1700003600 +0530")
	c2 := strings.TrimSpace(env.MustRunGrove("commit-tree", t2, "-p", c1, "-m", "Second commit\n\nMore details").Stdout)

	env.WriteFile("file.txt", []byte("three\n"))
	env.MustRunGrove("add", ".")
	t3 := strings.TrimSpace(env.MustRunGrove("write-tree").Stdout)
	setCommitIdentity(env, "1700007200 +0530")
	c3 := strings.TrimSpace(env.MustRunGrove("commit-tree", t3, "-p", c2, "-m", "Third commit").Stdout)

	// Start from short ID of the newest commit.
	out := env.MustRunGrove("log", c3[:7]).Stdout

	idx3 := strings.Index(out, "commit "+c3)
	idx2 := strings.Index(out, "commit "+c2)
	idx1 := strings.Index(out, "commit "+c1)
	if idx3 < 0 || idx2 < 0 || idx1 < 0 {
		t.Fatalf("expected all three commits in log output:\n%s", out)
	}
	if !(idx3 < idx2 && idx2 < idx1) {
		t.Fatalf("expected newest-first order (c3 < c2 < c1), got indices %d, %d, %d:\n%s", idx3, idx2, idx1, out)
	}
	if !strings.Contains(out, "+0530") {
		t.Fatalf("expected stored timezone +0530 in Date output:\n%s", out)
	}
	if !strings.Contains(out, "    Second commit\n    \n    More details\n") {
		t.Fatalf("expected indented multi-line message in log output:\n%s", out)
	}
}

func TestLogErrors(t *testing.T) {
	t.Run("outside a repository fails", func(t *testing.T) {
		code, stdout, _ := runCLI(t, "log")
		if code == 0 || stdout != "" {
			t.Fatalf("expected failure with empty stdout, got code=%d stdout=%q", code, stdout)
		}
	})

	t.Run("non-commit object fails", func(t *testing.T) {
		env := testutil.New(t)
		env.MustRunGrove("init")
		treeID := strings.TrimSpace(env.MustRunGrove("write-tree").Stdout)

		res := env.RunGrove("log", treeID)
		if res.ExitCode == 0 || !strings.Contains(res.Stderr, "not a commit") {
			t.Fatalf("expected not-a-commit error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
		}
	})
}

func commitFile(env *testutil.Env, content, message string) string {
	env.T.Helper()
	env.WriteFile("file.txt", []byte(content))
	env.MustRunGrove("add", "file.txt")
	return strings.TrimSpace(env.MustRunGrove("commit", "-m", message).Stdout)
}

func TestCommitMovesBranch(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")

	res := env.RunGrove("log")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "no commits yet") {
		t.Fatalf("log on empty repository: exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	res = env.RunGrove("commit", "-m", "empty")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "nothing to commit") {
		t.Fatalf("commit of empty project: exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}

	c1 := commitFile(env, "one\n", "first")
	c2 := commitFile(env, "two\n", "second")
	c3 := commitFile(env, "three\n", "third")

	if got := string(env.ReadFile(".grove/refs/heads/main")); got != c3+"\n" {
		t.Fatalf("main = %q, want %s", got, c3)
	}
	for child, parent := range map[string]string{c2: c1, c3: c2} {
		body := env.MustRunGrove("cat-file", "-p", child).Stdout
		if !strings.Contains(body, "\nparent "+parent+"\n") {
			t.Fatalf("commit %s should have parent %s:\n%s", child, parent, body)
		}
	}
	out := env.MustRunGrove("log").Stdout
	i3, i2, i1 := strings.Index(out, "commit "+c3), strings.Index(out, "commit "+c2), strings.Index(out, "commit "+c1)
	if i3 < 0 || i2 < i3 || i1 < i2 {
		t.Fatalf("expected newest first:\n%s", out)
	}

	res = env.RunGrove("commit", "-m", "again")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "nothing to commit") {
		t.Fatalf("unchanged commit: exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	if got := string(env.ReadFile(".grove/refs/heads/main")); got != c3+"\n" {
		t.Fatalf("refused commit moved main to %q", got)
	}
}

func TestCommitAndTheLock(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	c1 := commitFile(env, "one\n", "first")
	assertNoLock(t, env)

	for _, args := range [][]string{{"commit"}, {"commit", "-m", "  "}, {"commit", "-x"}, {"commit", "-m", "unchanged"}} {
		if res := env.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Fatalf("grove %v: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
		assertNoLock(t, env)
	}

	env.WriteFile(".grove/lock", nil)
	env.WriteFile("file.txt", []byte("two\n"))
	res := env.RunGrove("commit", "-m", "locked out")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "locked") {
		t.Fatalf("expected a lock error, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	if got := string(env.ReadFile(".grove/refs/heads/main")); got != c1+"\n" {
		t.Fatalf("locked commit moved main to %q", got)
	}
	env.ReadFile(".grove/lock") // someone else's lock is left in place
}

func assertNoLock(t *testing.T, env *testutil.Env) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(env.Dir, ".grove", "lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock left behind: %v", err)
	}
}

func TestCommitTakesOnlyWhatWasAdded(t *testing.T) {
	p := newPair(t)
	setCommitIdentity(p.grove, "1700000000 +0530")
	setCommitIdentity(p.git, "1700000000 +0530")
	p.write("added.txt", "v1\n")
	p.write("dir/other.txt", "v1\n")
	p.add(".")
	p.grove.MustRunGrove("commit", "-m", "first")
	p.git.MustRunGit("commit", "-q", "-m", "first")

	p.write("added.txt", "v2\n")
	p.write("dir/other.txt", "v2\n")
	p.write("new.txt", "never added\n")
	p.add("added.txt")
	p.write("added.txt", "v3, edited after add\n")

	gitTree := p.git.MustRunGit("write-tree").Stdout
	if got := p.grove.MustRunGrove("write-tree").Stdout; got != gitTree {
		t.Fatalf("write-tree: grove=%s git=%s", got, gitTree)
	}
	second := strings.TrimSpace(p.grove.MustRunGrove("commit", "-m", "second").Stdout)
	p.git.MustRunGit("commit", "-q", "-m", "second")
	if want := p.git.MustRunGit("rev-parse", "HEAD").Stdout; second+"\n" != want {
		t.Fatalf("commit: grove=%s git=%s", second, want)
	}

	body := p.grove.MustRunGrove("cat-file", "-p", second).Stdout
	tree := strings.Fields(body)[1]
	blobs := p.grove.MustRunGrove("ls-tree", "-r", tree).Stdout
	if got := strings.Join(stagedPaths(blobs), " "); got != "added.txt dir/other.txt" {
		t.Fatalf("committed %q", got)
	}
	want := map[string]string{"added.txt": "v2\n", "dir/other.txt": "v1\n"}
	for _, line := range strings.Split(strings.TrimSpace(blobs), "\n") {
		info, path, _ := strings.Cut(line, "\t")
		if got := p.grove.MustRunGrove("cat-file", "-p", strings.Fields(info)[2]).Stdout; got != want[path] {
			t.Errorf("%s committed as %q, want %q", path, got, want[path])
		}
	}
	if got := string(p.grove.ReadFile("dir/other.txt")); got != "v2\n" {
		t.Fatalf("working file changed to %q", got)
	}
}

func TestCommitWithoutAListDropsNothing(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	first := commitFile(env, "one\n", "first")
	if err := os.Remove(filepath.Join(env.Dir, ".grove", "grove-index")); err != nil {
		t.Fatal(err)
	}

	res := env.RunGrove("commit", "-m", "nothing added")
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "nothing to commit") {
		t.Fatalf("exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
	if got := string(env.ReadFile(".grove/refs/heads/main")); got != first+"\n" {
		t.Fatalf("main moved to %q", got)
	}
}

func TestCommitRefusesAListedBlobThatIsMissing(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a.txt", []byte("a\n"))
	env.MustRunGrove("add", "a.txt")
	env.WriteFile(".grove/grove-index", []byte("grove-index 1\n100644 1234567890123456789012345678901234567890 2 0 \"a.txt\"\n"))

	for _, args := range [][]string{{"write-tree"}, {"commit", "-m", "broken"}} {
		res := env.RunGrove(args...)
		if res.ExitCode == 0 || res.Stdout != "" || !strings.Contains(res.Stderr, "a.txt") {
			t.Errorf("grove %v: exit=%d stderr=%q", args, res.ExitCode, res.Stderr)
		}
		assertNoLock(t, env)
	}
}

func TestCommitRefusesListedObjectsThatAreNotIntactBlobs(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	first := commitFile(env, "one\n", "first")
	tree := strings.TrimSpace(env.MustRunGrove("write-tree").Stdout)
	corrupt := strings.Repeat("a", 40)
	env.WriteFile(".grove/objects/aa/"+corrupt[2:], []byte("not zlib"))

	for name, id := range map[string]string{"commit": first, "tree": tree, "corrupt": corrupt} {
		env.WriteFile(".grove/grove-index", []byte("grove-index 1\n100644 "+id+" 0 0 \"bad.txt\"\n"))
		for _, args := range [][]string{{"write-tree"}, {"commit", "-m", "broken"}} {
			res := env.RunGrove(args...)
			if res.ExitCode == 0 || res.Stdout != "" || !strings.Contains(res.Stderr, "bad.txt") {
				t.Errorf("%s as a file, grove %v: exit=%d stderr=%q", name, args, res.ExitCode, res.Stderr)
			}
		}
	}
	if got := string(env.ReadFile(".grove/refs/heads/main")); got != first+"\n" {
		t.Fatalf("main moved to %q", got)
	}
}

func TestCommitMessagesAndParentsMatchGit(t *testing.T) {
	p := newPair(t)
	for _, e := range []*testutil.Env{p.grove, p.git} {
		for _, k := range []string{"AUTHOR", "COMMITTER"} {
			e.SetEnv("GIT_"+k+"_DATE", "1000000000 +0000")
			e.SetEnv("GIT_"+k+"_NAME", "Grove User")
			e.SetEnv("GIT_"+k+"_EMAIL", "user@example.com")
			e.SetEnv("GROVE_"+k+"_DATE", "1000000000 +0000")
		}
	}
	tree := output(p.grove, "write-tree")
	p.git.MustRunGit("write-tree")
	for _, m := range [][]string{{"-m", "", "-m", "hi"}, {"-m", "a", "-m", ""}, {"-m", "a\n", "-m", "b"}, {"-m", "a  ", "-m", "b"}} {
		args := append([]string{"commit-tree", tree}, m...)
		if g, w := output(p.grove, args...), strings.TrimSpace(p.git.MustRunGit(args...).Stdout); g != w {
			t.Errorf("commit-tree %q: %s, git %s", m, g, w)
		}
	}
	p.write("f", "1")
	p.add("f")
	p.grove.MustRunGrove("commit", "-m", "\n\n  lead\ntrail   \n\n\n\nend\v\n\f\nlast\f", "-m", "")
	p.git.MustRunGit("commit", "-q", "-m", "\n\n  lead\ntrail   \n\n\n\nend\v\n\f\nlast\f", "-m", "")
	if g, w := output(p.grove, "rev-parse", "HEAD"), strings.TrimSpace(p.git.MustRunGit("rev-parse", "HEAD").Stdout); g != w {
		t.Errorf("commit: %s, git %s", g, w)
	}
	// Duplicate parents are recorded once.
	head := output(p.grove, "rev-parse", "HEAD")
	args := []string{"commit-tree", tree, "-p", head, "-p", head, "-m", "d"}
	if g, w := output(p.grove, args...), strings.TrimSpace(p.git.MustRunGit(args...).Stdout); g != w {
		t.Errorf("duplicate parents: %s, git %s", g, w)
	}
}

func TestLogFollowsEveryParentAsGit(t *testing.T) {
	p := newPair(t)
	tree := output(p.grove, "write-tree")
	p.git.MustRunGit("write-tree")
	commit := func(date string, args ...string) string {
		for _, e := range []*testutil.Env{p.grove, p.git} {
			e.SetEnv("GROVE_AUTHOR_DATE", date+" +0000")
			e.SetEnv("GROVE_COMMITTER_DATE", date+" +0000")
			e.SetEnv("GIT_AUTHOR_DATE", date+" +0000")
			e.SetEnv("GIT_COMMITTER_DATE", date+" +0000")
			e.SetEnv("GIT_AUTHOR_NAME", "Grove User")
			e.SetEnv("GIT_AUTHOR_EMAIL", "user@example.com")
			e.SetEnv("GIT_COMMITTER_NAME", "Grove User")
			e.SetEnv("GIT_COMMITTER_EMAIL", "user@example.com")
		}
		args = append([]string{"commit-tree", tree}, args...)
		id := output(p.grove, args...)
		if got := strings.TrimSpace(p.git.MustRunGit(args...).Stdout); got != id {
			t.Fatalf("commit ids differ: %s %s", id, got)
		}
		return id
	}
	c1 := commit("1000000000", "-m", "c1")
	c2 := commit("1000000200", "-p", c1, "-m", "c2")
	c3 := commit("1000000100", "-p", c1, "-m", "c3")
	c4 := commit("1000000300", "-p", c3, "-p", c2, "-m", "merge")
	g := p.grove.MustRunGrove("log", c4).Stdout
	if w := p.git.MustRunGit("log", c4).Stdout; g != w {
		t.Fatalf("grove:\n%s\ngit:\n%s", g, w)
	}
}

func TestCommitTreeRefusesAMalformedTree(t *testing.T) {
	e := initEnv(t)
	id, err := object.Write(filepath.Join(e.Dir, ".grove", "objects"), object.TypeTree, []byte("not a tree"))
	if err != nil {
		t.Fatal(err)
	}
	if res := e.RunGrove("commit-tree", id, "-m", "m"); res.ExitCode == 0 {
		t.Fatalf("committed %s", res.Stdout)
	}
}

// HEAD's files are only looked for, so both a lost one and a damaged new one
// still have to stop a commit.
func TestCommitChecksWhatItBuildsOn(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	first := commitFile(env, "one\n", "first")
	env.WriteFile("new.txt", []byte("new\n"))
	env.MustRunGrove("add", "new.txt")

	refused := func(content, path string) {
		t.Helper()
		id, err := object.Hash(object.TypeBlob, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(env.Dir, ".grove", "objects", id[:2], id[2:])
		stored := env.ReadFile(".grove/objects/" + id[:2] + "/" + id[2:])
		if err := os.Chmod(file, 0o644); err != nil {
			t.Fatal(err)
		}
		// The held blob goes missing; the new one is damaged.
		if content == "one\n" {
			err = os.Remove(file)
		} else {
			err = os.WriteFile(file, []byte("not zlib"), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
		res := env.RunGrove("commit", "-m", "broken")
		if res.ExitCode == 0 || res.Stdout != "" || !strings.Contains(res.Stderr, path) {
			t.Errorf("exit=%d stderr=%q, want %s refused", res.ExitCode, res.Stderr, path)
		}
		env.WriteFile(".grove/objects/"+id[:2]+"/"+id[2:], stored)
	}
	refused("one\n", "staged file file.txt:")
	refused("new\n", "staged file new.txt:")
	if got := string(env.ReadFile(".grove/refs/heads/main")); got != first+"\n" {
		t.Fatalf("main moved to %q", got)
	}
	env.MustRunGrove("commit", "-m", "second")
}

func TestCommitRepairsDamagedExistingTree(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("dir/a.txt", []byte("a\n"))
	env.WriteFile("b.txt", []byte("b\n"))
	env.MustRunGrove("add", ".")
	env.MustRunGrove("commit", "-m", "first")

	// Find the subtree ID for "dir" and corrupt its stored tree object on disk.
	headBody := env.MustRunGrove("cat-file", "-p", "HEAD").Stdout
	rootTree := strings.Fields(headBody)[1]
	lsOut := env.MustRunGrove("ls-tree", rootTree).Stdout
	var dirTreeID string
	for _, line := range strings.Split(strings.TrimSpace(lsOut), "\n") {
		info, name, _ := strings.Cut(line, "\t")
		if name == "dir" {
			dirTreeID = strings.Fields(info)[2]
		}
	}
	if dirTreeID == "" {
		t.Fatalf("could not find dir tree in:\n%s", lsOut)
	}
	treePath := filepath.Join(env.Dir, ".grove", "objects", dirTreeID[:2], dirTreeID[2:])
	if err := os.WriteFile(treePath, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Modify b.txt and commit; dir's tree object should be repaired so status succeeds.
	env.WriteFile("b.txt", []byte("b2\n"))
	env.MustRunGrove("add", "b.txt")
	env.MustRunGrove("commit", "-m", "second")
	env.MustRunGrove("status")
}

func TestAuthorDateDoesNotOverrideCommitterDate(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")
	env.WriteFile("a.txt", []byte("one\n"))
	env.MustRunGrove("add", "a.txt")
	env.SetEnv("GROVE_AUTHOR_DATE", "1500000000 +0000")
	id := strings.TrimSpace(env.MustRunGrove("commit", "-m", "one", "-m", "two").Stdout)
	body := env.MustRunGrove("cat-file", "-p", id).Stdout
	if !strings.Contains(body, "author Grove User <user@example.com> 1500000000 +0000\n") {
		t.Fatalf("unexpected author line:\n%s", body)
	}
	if strings.Contains(body, "committer Grove User <user@example.com> 1500000000 +0000\n") {
		t.Fatalf("committer date inherited author date:\n%s", body)
	}
}
