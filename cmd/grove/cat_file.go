package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
)

func runCatFile(c *cli, args []string) error {
	fs := flag.NewFlagSet("cat-file", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pretty := fs.Bool("p", false, "print object contents")
	showType := fs.Bool("t", false, "print object type")
	showSize := fs.Bool("s", false, "print object size")

	if err := fs.Parse(args); err != nil {
		return err
	}

	modes := 0
	if *pretty {
		modes++
	}
	if *showType {
		modes++
	}
	if *showSize {
		modes++
	}
	if modes != 1 || fs.NArg() != 1 {
		return fmt.Errorf("usage: grove cat-file (-p | -t | -s) <object-id>")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}

	obj, err := object.Read(r.Path("objects"), fs.Arg(0))
	if err != nil {
		return err
	}

	switch {
	case *pretty:
		_, err = c.stdout.Write(obj.Data)
		return err
	case *showType:
		_, err = fmt.Fprintln(c.stdout, obj.Type)
		return err
	default:
		_, err = fmt.Fprintln(c.stdout, len(obj.Data))
		return err
	}
}
