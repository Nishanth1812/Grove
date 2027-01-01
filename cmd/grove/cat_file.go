package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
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

	objects := r.Path("objects")
	id, err := refs.Resolve(r, fs.Arg(0))
	if err != nil {
		return err
	}
	// -t and -s need no contents, so do not hold them in memory.
	if !*pretty {
		typ, size, err := object.Stat(objects, id)
		if err != nil {
			return err
		}
		if *showType {
			_, err = fmt.Fprintln(c.stdout, typ)
		} else {
			_, err = fmt.Fprintln(c.stdout, size)
		}
		return ignoreBrokenPipe(err)
	}
	obj, err := object.Read(objects, id)
	if err != nil {
		return err
	}
	if obj.Type == object.TypeTree {
		out := bufio.NewWriter(c.stdout)
		err = printTreeData(objects, obj.Data, "", false, out)
		return ignoreBrokenPipe(errors.Join(err, out.Flush()))
	}
	_, err = c.stdout.Write(obj.Data)
	return ignoreBrokenPipe(err)
}
