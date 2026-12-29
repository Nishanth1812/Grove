package main

import (
	"fmt"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

// runStatus only reads, so it takes no lock.
func runStatus(c *cli, args []string) error {
	short := len(args) == 1 && args[0] == "--short"
	if len(args) > 0 && !short {
		return fmt.Errorf("usage: grove status [--short]")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	head, err := refs.ReadHead(r)
	if err != nil {
		return err
	}
	var committed []index.Entry
	if head.ID != "" {
		commit, err := readCommit(r, head.ID)
		if err != nil {
			return err
		}
		if committed, err = index.ReadTree(r.Path("objects"), commit.Tree); err != nil {
			return err
		}
	}
	entries, err := loadIndex(r)
	if err != nil {
		return err
	}
	ignore, err := worktree.ReadIgnore(r.WorkTree, c.stderr)
	if err != nil {
		return err
	}
	st, err := worktree.Compare(r.WorkTree, committed, entries, ignore, c.stderr)
	if err != nil {
		return err
	}

	pending, err := refs.PendingSwitch(r)
	if err != nil {
		return err
	}
	if pending != "" && pending != head.ID {
		// Kept out of --short output, which scripts read.
		out := c.stdout
		if short {
			out = c.stderr
		}
		fmt.Fprintf(out, "A switch to %s is unfinished: %s.\n", pending[:7], howToFinish(head))
	}

	if short {
		printShortStatus(c, st)
	} else {
		printStatus(c, head, st)
	}
	return nil
}

// printShortStatus writes the layout of "git status --porcelain".
func printShortStatus(c *cli, st worktree.Status) {
	for _, change := range st.Changes {
		fmt.Fprintf(c.stdout, "%c%c %s\n", change.Staged, change.Unstaged, quotePath(change.Path, true))
	}
	for _, path := range st.Untracked {
		fmt.Fprintf(c.stdout, "?? %s\n", quotePath(path, true))
	}
}

func printStatus(c *cli, head refs.Head, st worktree.Status) {
	if head.Branch == "" {
		fmt.Fprintf(c.stdout, "HEAD detached at %s\n", head.ID[:7])
	} else {
		fmt.Fprintf(c.stdout, "On branch %s\n", head.Branch)
	}
	if head.ID == "" {
		fmt.Fprint(c.stdout, "\nNo commits yet\n")
	}

	group := func(title string, side func(worktree.Change) byte) {
		words := map[byte]string{'A': "new:", 'M': "modified:", 'D': "deleted:", 'T': "typechange: "}
		for _, change := range st.Changes {
			if word, ok := words[side(change)]; ok {
				if title != "" {
					fmt.Fprintf(c.stdout, "\n%s:\n", title)
					title = ""
				}
				fmt.Fprintf(c.stdout, "\t%-10s%s\n", word, quotePath(change.Path, false))
			}
		}
	}
	group("Changes to be committed", func(change worktree.Change) byte { return change.Staged })
	group("Changes not staged for commit", func(change worktree.Change) byte { return change.Unstaged })
	if len(st.Untracked) > 0 {
		fmt.Fprint(c.stdout, "\nUntracked files:\n")
		for _, path := range st.Untracked {
			fmt.Fprintf(c.stdout, "\t%s\n", quotePath(path, false))
		}
	}

	if len(st.Changes) == 0 && len(st.Untracked) == 0 {
		fmt.Fprint(c.stdout, "\nnothing to commit, working tree clean\n")
	}
}

// quotePath writes a path as Git does with core.quotepath off, so that each line
// holds one file. The porcelain layout also quotes names with spaces.
func quotePath(path string, quoteSpaces bool) string {
	awkward := func(r rune) bool {
		return r < ' ' || r == 0x7f || r == '"' || r == '\\' || (quoteSpaces && r == ' ')
	}
	if !strings.ContainsFunc(path, awkward) {
		return path
	}
	const named = "\a\b\t\n\v\f\r" // the control characters with letter escapes
	out := []byte{'"'}
	for i := range len(path) {
		switch b := path[i]; {
		case b == '"' || b == '\\':
			out = append(out, '\\', b)
		case strings.IndexByte(named, b) >= 0:
			out = append(out, '\\', "abtnvfr"[strings.IndexByte(named, b)])
		case b < ' ' || b == 0x7f:
			out = fmt.Appendf(out, "\\%03o", b)
		default:
			out = append(out, b)
		}
	}
	return string(append(out, '"'))
}
