package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

func runAdd(c *cli, args []string) error {
	const usage = "usage: grove add <path>..."
	if len(args) == 0 {
		return errors.New(usage)
	}
	for _, arg := range args {
		// Start a file name with ./ if it begins with a dash.
		if arg == "" || strings.HasPrefix(arg, "-") {
			return errors.New(usage)
		}
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	unlock, err := r.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	entries, err := loadIndex(r)
	if err != nil {
		return err
	}
	for _, arg := range args {
		rel, info, err := worktree.Locate(r.WorkTree, c.resolvePath(arg))
		if err != nil {
			return err
		}
		var files []string
		switch {
		case info == nil:
			if !slices.ContainsFunc(entries, func(e index.Entry) bool { return under(e.Path, rel) }) {
				return fmt.Errorf("%s did not match any files", arg)
			}
		case info.IsDir():
			if files, err = worktree.Files(r.WorkTree, rel, c.stderr); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			files = []string{rel}
		default:
			return fmt.Errorf("%s is not a regular file or folder", arg)
		}
		if entries, err = stage(r, entries, rel, files, info != nil); err != nil {
			return err
		}
	}
	return index.Write(r.Path(index.FileName), entries)
}

// stage replaces whatever was listed at or under rel with files, storing their
// blobs. If something is on disk at rel, listed files that are now its parent
// folders go too.
func stage(r *repo.Repo, entries []index.Entry, rel string, files []string, onDisk bool) ([]index.Entry, error) {
	old := make(map[string]index.Entry, len(entries))
	var kept []index.Entry
	for _, e := range entries {
		old[e.Path] = e
		if !under(e.Path, rel) && !(onDisk && strings.HasPrefix(rel, e.Path+"/")) {
			kept = append(kept, e)
		}
	}

	added := make(map[string]string, len(files)) // lower-case path to path
	for _, f := range files {
		full := filepath.Join(r.WorkTree, filepath.FromSlash(f))
		// Stat before reading, so a change made meanwhile shows up later.
		info, err := os.Lstat(full)
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return nil, err
		}
		id, err := object.Write(r.Path("objects"), object.TypeBlob, data)
		if err != nil {
			return nil, fmt.Errorf("store %s: %w", f, err)
		}
		mode := worktree.FileMode(info.Mode())
		// Windows cannot tell whether a file is executable.
		if prev, ok := old[f]; ok && runtime.GOOS == "windows" {
			mode = prev.Mode
		}
		added[strings.ToLower(f)] = f
		kept = append(kept, index.Entry{Mode: mode, ID: id, Size: int64(len(data)), MTime: info.ModTime().UnixNano(), Path: f})
	}

	// Drop the old spelling of a file whose name only changed letter case.
	return slices.DeleteFunc(kept, func(e index.Entry) bool {
		f, ok := added[strings.ToLower(e.Path)]
		if !ok || f == e.Path {
			return false
		}
		spelled, info, err := worktree.Locate(r.WorkTree, filepath.Join(r.WorkTree, filepath.FromSlash(e.Path)))
		return err == nil && info != nil && spelled == f
	}), nil
}

// under reports whether path is rel or lies inside it. "" holds everything.
func under(path, rel string) bool {
	return rel == "" || path == rel || strings.HasPrefix(path, rel+"/")
}

// loadIndex reads the staging list. A repository that has none yet gets the
// files of its current commit, so that the next commit drops nothing.
func loadIndex(r *repo.Repo) ([]index.Entry, error) {
	entries, err := index.Read(r.Path(index.FileName))
	if !errors.Is(err, os.ErrNotExist) {
		return entries, err
	}
	head, err := refs.ReadHead(r)
	if err != nil || head.ID == "" {
		return nil, err
	}
	commit, err := readCommit(r, head.ID)
	if err != nil {
		return nil, err
	}
	return index.ReadTree(r.Path("objects"), commit.Tree)
}
