package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Nishanth1812/grove/internal/oplog"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

type cli struct {
	cwd    string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	record       *oplog.Record // of the command now changing the repository, or nil
	indexSnapRaw []byte        // raw grove-index bytes when record started
	indexSnapID  string        // encoded index blob ID for indexSnapRaw
}

type command struct {
	name    string
	usage   string
	summary string
	run     func(c *cli, args []string) error
}

var commands = []command{
	{name: "init", usage: "grove init [<directory>]", summary: "Create an empty Grove repository", run: runInit},
	{name: "hash-object", usage: "grove hash-object [-w] <file>", summary: "Compute object ID and optionally store a blob", run: runHashObject},
	{name: "cat-file", usage: "grove cat-file (-p | -t | -s) <object-id>", summary: "Inspect a stored object", run: runCatFile},
	{name: "write-tree", usage: "grove write-tree", summary: "Create a tree object from the staging area", run: runWriteTree},
	{name: "ls-tree", usage: "grove ls-tree [-r] <tree-id>", summary: "List the contents of a tree object", run: runLsTree},
	{name: "commit-tree", usage: "grove commit-tree <tree-id> [-p <parent-id>]... -m <message>", summary: "Create a new commit object", run: runCommitTree},
	{name: "log", usage: "grove log [--json] [<rev>]", summary: "Show commit history", run: runLog},
	{name: "commit", usage: "grove commit -m <message>", summary: "Record changes to the repository", run: runCommit},
	{name: "branch", usage: "grove branch [<name>]", summary: "List or create branches", run: runBranch},
	{name: "rev-parse", usage: "grove rev-parse <rev>", summary: "Resolve a revision name to a commit ID", run: runRevParse},
	{name: "add", usage: "grove add <path>...", summary: "Stage files for the next commit", run: runAdd},
	{name: "rm", usage: "grove rm --cached <path>...", summary: "Remove files from the staging area", run: runRm},
	{name: "ls-files", usage: "grove ls-files --stage", summary: "Show staged files", run: runLsFiles},
	{name: "status", usage: "grove status [--short | --json]", summary: "Show the working tree status", run: runStatus},
	{name: "checkout", usage: "grove checkout (<branch> | <commit> | -b <new-branch>)", summary: "Switch branches or create a new branch", run: runCheckout},
	{name: "diff", usage: "grove diff [--staged | <commit> <commit>]", summary: "Show line-by-line changes", run: runDiff},
	{name: "merge-base", usage: "grove merge-base <commit> <commit>", summary: "Find the common ancestor of two commits", run: runMergeBase},
	{name: "merge", usage: "grove merge ([--preview] (<branch> | <commit>) | --abort)", summary: "Join two development histories", run: runMerge},
	{name: "undo", usage: "grove undo [--list]", summary: "Reverse the last change", run: runUndo},
	{name: "redo", usage: "grove redo", summary: "Reapply the last undone change", run: runRedo},
	{name: "version", usage: "grove version", summary: "Show which version this is", run: runVersion},
	{name: "help", usage: "grove help [<command>]", summary: "Show available commands"},
}

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "grove: %v\n", err)
		os.Exit(1)
	}

	app := &cli{
		cwd:    cwd,
		stdin:  os.Stdin,
		stdout: os.Stdout,
		stderr: os.Stderr,
	}
	os.Exit(app.run(os.Args[1:]))
}

func (c *cli) resolvePath(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	// On Windows \x is on the current drive, and D:x is on drive D. Joining
	// either to the current folder would name some other file.
	if vol := filepath.VolumeName(p); vol != "" {
		if rest := p[len(vol):]; strings.EqualFold(vol, filepath.VolumeName(c.cwd)) {
			p = rest
		} else if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	} else if p != "" && os.IsPathSeparator(p[0]) {
		return filepath.VolumeName(c.cwd) + p
	}
	return filepath.Join(c.cwd, p)
}

func (c *cli) run(args []string) int {
	if len(args) == 0 {
		printUsage(c.stdout)
		return 0
	}

	name, rest := args[0], args[1:]
	if name == "--version" {
		name = "version"
	}
	var err error

	if isHelpFlag(name) {
		if len(rest) > 0 {
			err = fmt.Errorf("unexpected arguments for %s", name)
		} else {
			printUsage(c.stdout)
		}
	} else {
		cmd, ok := findCommand(name)
		switch {
		case !ok:
			err = fmt.Errorf("unknown command %q\nRun 'grove help' to see available commands.", name)
		case len(rest) > 0 && isHelpFlag(rest[0]):
			if len(rest) > 1 {
				err = fmt.Errorf("unexpected arguments for %s", rest[0])
			} else {
				printCommandHelp(c.stdout, cmd)
			}
		case name == "help":
			err = c.runHelp(rest)
		default:
			err = cmd.run(c, rest)
			if errors.Is(err, flag.ErrHelp) {
				printCommandHelp(c.stdout, cmd)
				err = nil
			}
		}
	}

	if err != nil {
		fmt.Fprintf(c.stderr, "grove: %v\n", err)
		if next := nextStep(err); next != "" {
			fmt.Fprintln(c.stderr, next)
		}
		return 1
	}
	return 0
}

// nextStep says what to run about the errors that come from below the commands,
// which do not know them. Commands put it in their own messages.
func nextStep(err error) string {
	switch {
	case errors.Is(err, repo.ErrNotRepository):
		return "grove init makes one here"
	case errors.Is(err, refs.ErrNoCommits):
		return "make the first one with grove add, then grove commit -m <message>"
	case errors.Is(err, refs.ErrUnknownRevision):
		return "grove branch lists the branches, and grove log the commits"
	case errors.Is(err, refs.ErrBranchExists):
		return "grove branch lists the branches, and grove checkout switches to one"
	}
	return ""
}

func (c *cli) runHelp(args []string) error {
	if len(args) == 0 {
		printUsage(c.stdout)
		return nil
	}
	if len(args) > 1 {
		return fmt.Errorf("help takes at most one command name")
	}

	cmd, ok := findCommand(args[0])
	if !ok {
		return fmt.Errorf("unknown command %q", args[0])
	}

	printCommandHelp(c.stdout, cmd)
	return nil
}

func isHelpFlag(arg string) bool {
	return arg == "-h" || arg == "--help"
}

func findCommand(name string) (command, bool) {
	for _, cmd := range commands {
		if cmd.name == name {
			return cmd, true
		}
	}
	return command{}, false
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: grove <command> [<args>]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Available commands:")
	for _, cmd := range commands {
		fmt.Fprintf(w, "  %-13s %s\n", cmd.name, cmd.summary)
	}
}

func printCommandHelp(w io.Writer, cmd command) {
	usage := cmd.usage
	if usage == "" {
		usage = "grove " + cmd.name
	}
	fmt.Fprintf(w, "usage: %s\n%s\n", usage, cmd.summary)
}
