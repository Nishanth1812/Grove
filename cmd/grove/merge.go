package main

import (
	"errors"
	"fmt"

	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

const mergeBaseUsage = "usage: grove merge-base <commit> <commit>"

// runMergeBase only reads, so it takes no lock.
func runMergeBase(c *cli, args []string) error {
	if len(args) != 2 {
		return errors.New(mergeBaseUsage)
	}
	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	var ids [2]string
	for i, rev := range args {
		if ids[i], err = refs.Resolve(r, rev); err != nil {
			return err
		}
	}
	bases, err := bases(r, ids[0], ids[1])
	if err != nil {
		return err
	}
	if len(bases) == 0 {
		return errors.New("no common ancestor")
	}
	fmt.Fprintln(c.stdout, bases[0])
	return nil
}

func bases(r *repo.Repo, a, b string) ([]string, error) {
	return merge.Bases(func(id string) (object.Commit, error) { return readCommit(r, id) }, a, b)
}
