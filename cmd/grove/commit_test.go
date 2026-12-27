package main

import (
	"strings"
	"testing"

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
