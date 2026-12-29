package main

import (
	"errors"
	"fmt"
	"runtime/debug"
)

// runVersion prints the version that Go records in the program: the tag it was
// installed or built from, so that there is no number to keep up to date here.
func runVersion(c *cli, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: grove version")
	}
	version := "(devel)"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		version = info.Main.Version
	}
	fmt.Fprintln(c.stdout, "grove version", version)
	return nil
}
