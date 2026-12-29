package main

import (
	"fmt"
	"strings"

	"github.com/Nishanth1812/grove/internal/repo"
)

func runInit(c *cli, args []string) error {
	// A flag such as --bare would otherwise become a folder of that name.
	if len(args) > 1 || (len(args) == 1 && strings.HasPrefix(args[0], "-")) {
		return fmt.Errorf("usage: grove init [<directory>]")
	}

	target := c.cwd
	if len(args) == 1 {
		target = c.resolvePath(args[0])
	}

	r, err := repo.Init(target)
	if err != nil {
		return err
	}

	fmt.Fprintf(c.stdout, "Initialized empty Grove repository in %s\n", r.GroveDir)
	return nil
}
