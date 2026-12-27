package main

import (
	"fmt"
	"strings"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
)

const logDateLayout = "Mon Jan 2 15:04:05 2006 -0700"

func runLog(c *cli, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: grove log <commit-id>")
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}

	objectsDir := r.Path("objects")
	current := args[0]
	visited := make(map[string]bool)
	first := true

	for current != "" {
		obj, err := object.Read(objectsDir, current)
		if err != nil {
			return err
		}
		if obj.Type != object.TypeCommit {
			return fmt.Errorf("object %s is a %s, not a commit", obj.ID, obj.Type)
		}
		if visited[obj.ID] {
			return fmt.Errorf("cycle detected in commit history at %s", obj.ID)
		}
		visited[obj.ID] = true

		commit, err := object.DecodeCommit(obj.Data)
		if err != nil {
			return fmt.Errorf("decode commit %s: %w", obj.ID, err)
		}

		if !first {
			fmt.Fprintln(c.stdout)
		}
		first = false

		fmt.Fprintf(c.stdout, "commit %s\n", obj.ID)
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
