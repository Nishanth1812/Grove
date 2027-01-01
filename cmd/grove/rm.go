package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

// runRm takes files off the staging list. It never touches the files, so
// --cached is required until Grove can delete them recoverably.
func runRm(c *cli, args []string) error {
	const usage = "usage: grove rm --cached <path>..."
	if len(args) == 2 && args[0] == "--cached" && isHelpFlag(args[1]) {
		return flag.ErrHelp
	}
	if len(args) < 2 || args[0] != "--cached" {
		return errors.New(usage)
	}
	paths, ok := pathArgs(args[1:])
	if !ok {
		return errors.New(usage)
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	unlock, err := lockForChange(r)
	if err != nil {
		return err
	}
	defer unlock()
	finish, err := c.startRecord(r, "rm", args)
	if err != nil {
		return err
	}
	defer finish()

	entries, err := loadIndex(r)
	if err != nil {
		return err
	}
	listed := make(map[string]bool, len(entries))
	folded := make(map[string][]string, len(entries))
	for _, e := range entries {
		listed[e.Path] = true
		lower := strings.ToLower(e.Path)
		folded[lower] = append(folded[lower], e.Path)
	}
	foldCase := worktree.FoldsCase(r.GroveDir)
	loc := worktree.NewLocator(r.WorkTree)

	remove := make(map[string]bool)
	for _, arg := range paths {
		full := c.resolvePath(arg)
		rel, err := worktree.Rel(r.WorkTree, full)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !listed[rel] {
			// It may be typed in a different letter case from the file.
			if spelled, info, err := loc.Locate(full); err == nil && info != nil && listed[spelled] {
				rel = spelled
			} else if foldCase {
				if matches := folded[strings.ToLower(rel)]; len(matches) == 1 {
					rel = matches[0]
				}
			}
		}
		if !listed[rel] {
			return fmt.Errorf("%s is not a file in the staging list; grove ls-files --stage lists them", arg)
		}
		remove[rel] = true
	}

	entries = slices.DeleteFunc(entries, func(e index.Entry) bool { return remove[e.Path] })
	if err := index.Write(r.Path(index.FileName), entries); err != nil {
		return err
	}
	return resolve(r, func(path string, fold func(string) string) bool {
		for removed := range remove {
			if fold(removed) == fold(path) {
				return true
			}
		}
		return false
	})
}
