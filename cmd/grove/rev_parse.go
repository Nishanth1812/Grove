package main

import (
	"errors"
	"fmt"

	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

func runRevParse(c *cli, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: grove rev-parse <rev>")
	}
	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	id, err := refs.Resolve(r, args[0])
	if err != nil {
		return err
	}
	fmt.Fprintln(c.stdout, id)
	return nil
}
