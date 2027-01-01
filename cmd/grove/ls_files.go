package main

import (
	"bufio"
	"errors"
	"fmt"

	"github.com/Nishanth1812/grove/internal/repo"
)

func runLsFiles(c *cli, args []string) error {
	if len(args) != 1 || args[0] != "--stage" {
		return fmt.Errorf("usage: grove ls-files --stage")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	entries, err := loadIndex(r)
	if err != nil {
		return err
	}
	out := bufio.NewWriter(c.stdout)
	for _, e := range entries {
		// The 0 is Git's stage column, used only during merge conflicts.
		if _, err := fmt.Fprintf(out, "%s %s 0\t%s\n", e.Mode, e.ID, quotePath(e.Path, false)); err != nil {
			return ignoreBrokenPipe(errors.Join(err, out.Flush()))
		}
	}
	return ignoreBrokenPipe(out.Flush())
}
