package main

import (
	"fmt"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/repo"
)

func runWriteTree(c *cli, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("usage: grove write-tree")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}

	entries, err := loadIndex(r)
	if err != nil {
		return err
	}
	id, err := index.WriteTree(r.Path("objects"), entries, "")
	if err != nil {
		return err
	}

	fmt.Fprintln(c.stdout, id)
	return nil
}
