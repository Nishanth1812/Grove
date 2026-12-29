package main

import (
	"flag"
	"fmt"
	"io"
	"os"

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
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}

	var id string
	if *write {
		r, err := repo.Open(c.cwd)
		if err != nil {
			return err
		}
		id, err = object.Write(r.Path("objects"), object.TypeBlob, data)
		if err != nil {
			return err
		}
	} else {
		id, err = object.Hash(object.TypeBlob, data)
		if err != nil {
			return err
		}
	}

	fmt.Fprintln(c.stdout, id)
	return nil
}
