package main

import (
	"fmt"

	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

func runWriteTree(c *cli, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("usage: grove write-tree")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}

	id, err := worktree.WriteTree(r.WorkTree, r.Path("objects"), c.stderr)
	if err != nil {
		return err
	}

	fmt.Fprintln(c.stdout, id)
	return nil
}
