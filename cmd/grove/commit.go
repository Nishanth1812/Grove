package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

var errNothingToCommit = errors.New("nothing to commit (stage changes with 'grove add')")

func runCommit(c *cli, args []string) error {
	const usage = "usage: grove commit -m <message>"
	var messages []string
	for i := 0; i < len(args); i += 2 {
		if args[i] != "-m" || i+1 >= len(args) {
			return errors.New(usage)
		}
		messages = append(messages, args[i+1])
	}
	message := cleanMessage(strings.Join(messages, "\n\n"))
	if message == "" && len(messages) > 0 {
		return errors.New(usage)
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	unlock, err := lockForChange(r)
	if err != nil {
		return err
	}
	defer unlock()
	finish, err := c.startRecord(r, "commit", args)
	if err != nil {
		return err
	}
	defer finish()

	s, err := readState(r)
	if err != nil {
		return err
	}
	head := s.head
	if s.merging {
		conflicts, err := refs.ReadConflicts(r)
		if err != nil {
			return err
		}
		if len(conflicts) > 0 {
			return fmt.Errorf("cannot commit: %s is still in conflict (fix it, then grove add)", quotePath(conflicts[0].Path, false))
		}
		if message == "" {
			message = s.merge.Message
		}
		id, err := commitMerge(c, r, head, s.merge, message)
		if err != nil {
			return err
		}
		fmt.Fprintln(c.stdout, id)
		return nil
	}
	if message == "" {
		return errors.New(usage)
	}
	entries, err := loadIndex(r)
	if err != nil {
		return err
	}
	if head.ID == "" && len(entries) == 0 {
		return errNothingToCommit
	}
	var parent object.Commit
	var parents []string
	if head.ID != "" {
		if parent, err = readCommit(r, head.ID); err != nil {
			return err
		}
		parents = []string{head.ID}
	}
	tree, err := index.WriteTree(r.Path("objects"), entries, parent.Tree)
	if err != nil {
		return err
	}
	if head.ID != "" && parent.Tree == tree {
		return errNothingToCommit
	}

	id, err := storeCommit(r, tree, parents, message)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	if err := refs.UpdateHead(r, head, id); err != nil {
		return err
	}

	fmt.Fprintln(c.stdout, id)
	return nil
}

// cleanMessage tidies a message as git commit does: no trailing space on a line,
// no blank lines at either end, and one blank line between paragraphs.
func cleanMessage(message string) string {
	var out []string
	blank := false
	for _, line := range strings.Split(message, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" {
			blank = len(out) > 0
			continue
		}
		if blank {
			out = append(out, "")
			blank = false
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
