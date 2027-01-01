package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/diff"
	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

const diffUsage = "usage: grove diff [--staged | <commit> <commit>]"

// runDiff only reads, so it takes no lock.
func runDiff(c *cli, args []string) error {
	staged := len(args) == 1 && args[0] == "--staged"
	between := len(args) == 2 && !strings.HasPrefix(args[0], "-") && !strings.HasPrefix(args[1], "-")
	if len(args) != 0 && !staged && !between {
		return errors.New(diffUsage)
	}
	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	out := bufio.NewWriter(c.stdout)
	switch {
	case staged:
		err = diffStaged(out, r)
	case between:
		err = diffCommits(out, r, args[0], args[1])
	default:
		err = diffFolder(out, c.stderr, r)
	}
	// Flushed even on failure, so that what is printed ends between two files.
	return errors.Join(err, out.Flush())
}

// diffFolder shows what changed in the folder since it was staged.
func diffFolder(out, warn io.Writer, r *repo.Repo) error {
	staged, err := loadIndex(r)
	if err != nil {
		return err
	}
	// The list stands for the commit too, and nothing untracked is wanted.
	st, err := worktree.Compare(r.WorkTree, staged, staged, worktree.IgnoreAll(), warn)
	if err != nil {
		return err
	}
	listed := make(map[string]index.Entry, len(staged))
	for _, e := range staged {
		listed[e.Path] = e
	}
	for _, change := range st.Changes {
		var now diff.Side
		switch change.Unstaged {
		case 'T':
			// Grove cannot store a link, so there is no new version to show.
			// Compare has warned about it.
			continue
		case 'M':
			if now, err = fileSide(r, listed[change.Path]); err != nil {
				return err
			}
		}
		was, err := blobSide(r, listed[change.Path])
		if err != nil {
			return err
		}
		if err := writeDiff(out, change.Path, was, now); err != nil {
			return err
		}
	}
	return nil
}

// diffStaged shows what the next commit would change.
func diffStaged(out io.Writer, r *repo.Repo) error {
	head, err := refs.ReadHead(r)
	if err != nil {
		return err
	}
	committed, err := commitFiles(r, head.ID)
	if err != nil {
		return err
	}
	staged, err := loadIndex(r)
	if err != nil {
		return err
	}
	return diffLists(out, r, committed, staged)
}

// diffCommits shows what changed from one commit to another, each named by
// HEAD, a branch or an ID, skipping identical subtrees without reading them.
func diffCommits(out io.Writer, r *repo.Repo, from, to string) error {
	var trees [2]string
	for i, rev := range []string{from, to} {
		id, err := refs.Resolve(r, rev)
		if err != nil {
			return err
		}
		commit, err := readCommit(r, id)
		if err != nil {
			return err
		}
		trees[i] = commit.Tree
	}
	diffs, err := index.DiffTrees(r.Path("objects"), trees[0], trees[1])
	if err != nil {
		return err
	}
	for _, d := range diffs {
		var was, now diff.Side
		if d.HasOld {
			if was, err = blobSide(r, d.Old); err != nil {
				return err
			}
		}
		if d.HasNew {
			if now, err = blobSide(r, d.New); err != nil {
				return err
			}
		}
		if err := writeDiff(out, d.Path, was, now); err != nil {
			return err
		}
	}
	return nil
}

// diffLists shows how one list of stored files became another by walking both
// sorted lists side by side without allocating intermediate maps.
func diffLists(out io.Writer, r *repo.Repo, from, to []index.Entry) error {
	byPath := func(a, b index.Entry) int { return strings.Compare(a.Path, b.Path) }
	if !slices.IsSortedFunc(from, byPath) {
		from = slices.Clone(from)
		slices.SortFunc(from, byPath)
	}
	if !slices.IsSortedFunc(to, byPath) {
		to = slices.Clone(to)
		slices.SortFunc(to, byPath)
	}
	i, j := 0, 0
	for i < len(from) || j < len(to) {
		var cmp int
		switch {
		case i >= len(from):
			cmp = 1
		case j >= len(to):
			cmp = -1
		default:
			cmp = strings.Compare(from[i].Path, to[j].Path)
		}
		var path string
		var a, b index.Entry
		var had, has bool
		if cmp <= 0 {
			a, had, path = from[i], true, from[i].Path
			i++
		}
		if cmp >= 0 {
			b, has, path = to[j], true, to[j].Path
			j++
		}
		if had && has && a.ID == b.ID && a.Mode == b.Mode {
			continue
		}
		var was, now diff.Side
		var err error
		if had {
			if was, err = blobSide(r, a); err != nil {
				return err
			}
		}
		if has {
			if now, err = blobSide(r, b); err != nil {
				return err
			}
		}
		if err := writeDiff(out, path, was, now); err != nil {
			return err
		}
	}
	return nil
}

// blobSide is a stored version of a file.
func blobSide(r *repo.Repo, e index.Entry) (diff.Side, error) {
	obj, err := object.Read(r.Path("objects"), e.ID)
	if err == nil && obj.Type != object.TypeBlob {
		err = fmt.Errorf("object %s is a %s, not a blob", e.ID, obj.Type)
	}
	if err != nil {
		return diff.Side{}, fmt.Errorf("%s: %w", e.Path, err)
	}
	return diff.Side{Mode: e.Mode, ID: e.ID, Data: obj.Data}, nil
}

// fileSide is the version of a listed file that is in the folder.
func fileSide(r *repo.Repo, e index.Entry) (diff.Side, error) {
	full := filepath.Join(r.WorkTree, filepath.FromSlash(e.Path))
	info, err := os.Lstat(full)
	if err != nil {
		return diff.Side{}, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return diff.Side{}, err
	}
	id, err := object.Hash(object.TypeBlob, data)
	mode := e.Mode // Windows cannot tell whether a file is executable
	if runtime.GOOS != "windows" {
		mode = worktree.FileMode(info.Mode())
	}
	return diff.Side{Mode: mode, ID: id, Data: data}, err
}

func writeDiff(out io.Writer, path string, was, now diff.Side) error {
	return diff.File(out, quotePath("a/"+path, false), quotePath("b/"+path, false), was, now)
}
