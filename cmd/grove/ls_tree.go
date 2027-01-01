package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
)

func runLsTree(c *cli, args []string) error {
	fs := flag.NewFlagSet("ls-tree", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	recursive := fs.Bool("r", false, "recurse into subtrees")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: grove ls-tree [-r] <tree-id>")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}

	out := bufio.NewWriter(c.stdout)
	err = printTree(r.Path("objects"), fs.Arg(0), "", *recursive, out)
	return ignoreBrokenPipe(errors.Join(err, out.Flush()))
}

func printTree(objectsDir, treeID, prefix string, recursive bool, out io.Writer) error {
	obj, err := object.Read(objectsDir, treeID)
	if err != nil {
		return err
	}
	if obj.Type != object.TypeTree {
		return fmt.Errorf("object %s is a %s, not a tree", obj.ID, obj.Type)
	}
	return printTreeData(objectsDir, obj.Data, prefix, recursive, out)
}

func printTreeData(objectsDir string, data []byte, prefix string, recursive bool, out io.Writer) error {
	entries, err := object.DecodeTree(data)
	if err != nil {
		return err
	}

	for _, e := range entries {
		displayPath := e.Name
		if prefix != "" {
			displayPath = prefix + "/" + e.Name
		}

		if recursive && e.Mode == object.ModeDir {
			if err := printTree(objectsDir, e.ID, displayPath, true, out); err != nil {
				return err
			}
			continue
		}

		if _, err := fmt.Fprintf(out, "%s %s %s\t%s\n", object.DisplayMode(e.Mode), object.EntryType(e.Mode), e.ID, quotePath(displayPath, false)); err != nil {
			return err
		}
	}
	return nil
}
