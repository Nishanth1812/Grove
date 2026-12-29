package main

import (
	"errors"
	"fmt"

	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

func runBranch(c *cli, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: grove branch [<name>]")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return listBranches(c, r)
	}

	unlock, err := lockForChange(r)
	if err != nil {
		return err
	}
	defer unlock()
	finish, err := c.startRecord(r, "branch", args)
	if err != nil {
		return err
	}
	defer finish()

	head, err := refs.ReadHead(r)
	if err != nil {
		return err
	}
	if head.ID == "" {
		return fmt.Errorf("cannot create a branch: %w", refs.ErrNoCommits)
	}
	// Never point a new branch at a missing or damaged commit.
	if _, err := readCommit(r, head.ID); err != nil {
		return err
	}
	return refs.CreateBranch(r, args[0], head.ID)
}

func listBranches(c *cli, r *repo.Repo) error {
	head, err := refs.ReadHead(r)
	if err != nil {
		return err
	}
	names, err := refs.ListBranches(r)
	if err != nil {
		return err
	}
	if head.Branch == "" {
		fmt.Fprintf(c.stdout, "* (HEAD detached at %s)\n", head.ID[:7])
	}
	for _, name := range names {
		marker := "  "
		if name == head.Branch {
			marker = "* "
		}
		fmt.Fprintf(c.stdout, "%s%s\n", marker, name)
	}
	return nil
}
