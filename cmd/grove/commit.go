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
	message := strings.Join(messages, "\n\n")
	if strings.TrimSpace(message) == "" {
		return errors.New(usage)
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	unlock, err := r.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	head, err := refs.ReadHead(r)
	if err != nil {
		return err
	}
	entries, err := loadIndex(r)
	if err != nil {
		return err
	}
	tree, err := index.WriteTree(r.Path("objects"), entries)
	if err != nil {
		return err
	}

	var parents []string
	if head.ID == "" {
		empty, err := object.Hash(object.TypeTree, nil)
		if err != nil {
			return err
		}
		if tree == empty {
			return errNothingToCommit
		}
	} else {
		parent, err := readCommit(r, head.ID)
		if err != nil {
			return err
		}
		if parent.Tree == tree {
			return errNothingToCommit
		}
		parents = []string{head.ID}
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
