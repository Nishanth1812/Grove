package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
)

func runHashObject(c *cli, args []string) error {
	fs := flag.NewFlagSet("hash-object", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	write := fs.Bool("w", false, "write the object into the object store")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: grove hash-object [-w] <file>")
	}

	filePath := c.resolvePath(fs.Arg(0))

	var id string
	var err error
	if *write {
		r, err := repo.Open(c.cwd)
		if err != nil {
			return err
		}
		id, _, err = object.WriteFile(r.Path("objects"), filePath)
		if err != nil {
			return err
		}
	} else {
		id, _, err = object.HashFile(filePath)
		if err != nil {
			return err
		}
	}

	fmt.Fprintln(c.stdout, id)
	return nil
}
