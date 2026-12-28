package main

import (
	"fmt"
	"strings"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

const logDateLayout = "Mon Jan 2 15:04:05 2006 -0700"

func runLog(c *cli, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: grove log [<rev>]")
	}
	rev := "HEAD"
	if len(args) == 1 {
		rev = args[0]
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	current, err := refs.Resolve(r, rev)
	if err != nil {
		return err
	}

	visited := make(map[string]bool)
	first := true

	for current != "" {
		if visited[current] {
			return fmt.Errorf("cycle detected in commit history at %s", current)
		}
		visited[current] = true

		commit, err := readCommit(r, current)
		if err != nil {
			return err
		}

		if !first {
			fmt.Fprintln(c.stdout)
		}
		first = false

		fmt.Fprintf(c.stdout, "commit %s\n", current)
		fmt.Fprintf(c.stdout, "Author: %s <%s>\n", commit.Author.Name, commit.Author.Email)
		fmt.Fprintf(c.stdout, "Date:   %s\n\n", commit.Author.When.Format(logDateLayout))

		msg := strings.TrimSuffix(commit.Message, "\n")
		for _, line := range strings.Split(msg, "\n") {
			if line == "" {
				fmt.Fprintln(c.stdout)
			} else {
				fmt.Fprintf(c.stdout, "    %s\n", line)
			}
		}

		if len(commit.Parents) == 0 {
			break
		}
		current = commit.Parents[0]
	}

	return nil
}

// readCommit loads and parses the commit stored under a full or short ID.
func readCommit(r *repo.Repo, id string) (object.Commit, error) {
	obj, err := object.Read(r.Path("objects"), id)
	if err != nil {
		return object.Commit{}, err
	}
	if obj.Type != object.TypeCommit {
		return object.Commit{}, fmt.Errorf("object %s is a %s, not a commit", obj.ID, obj.Type)
	}
	commit, err := object.DecodeCommit(obj.Data)
	if err != nil {
		return object.Commit{}, fmt.Errorf("decode commit %s: %w", obj.ID, err)
	}
	return commit, nil
}
