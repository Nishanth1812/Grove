package main

import (
	"fmt"
	"path/filepath"

	"github.com/Nishanth1812/grove/internal/repo"
)

func runInit(c *cli, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: grove init [<directory>]")
	}

	target := c.cwd
	if len(args) == 1 {
		if filepath.IsAbs(args[0]) {
			target = args[0]
		} else {
			target = filepath.Join(c.cwd, args[0])
		}
	}

	r, err := repo.Init(target)
	if err != nil {
		return err
	}

	fmt.Fprintf(c.stdout, "Initialized empty Grove repository in %s\n", r.GroveDir)
	return nil
}
