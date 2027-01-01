package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

const logDateLayout = "Mon Jan 2 15:04:05 2006 -0700"

func runLog(c *cli, args []string) error {
	asJSON := len(args) > 0 && args[0] == "--json"
	if asJSON {
		args = args[1:]
	}
	if len(args) == 1 && isHelpFlag(args[0]) {
		return flag.ErrHelp
	}
	// No revision is empty or starts with a dash.
	if len(args) > 1 || len(args) == 1 && (args[0] == "" || strings.HasPrefix(args[0], "-")) {
		return fmt.Errorf("usage: grove log [--json] [<rev>]")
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

	commit, err := readCommit(r, current)
	if err != nil {
		return err
	}
	// Newest first across all parents, as Git does: print the newest commit
	// waiting, then queue its parents.
	type queued struct {
		id     string
		commit object.Commit
	}
	queue := []queued{{current, commit}}
	seen := map[string]bool{current: true}
	first := true
	var reports []commitReport // gathered for --json, which is one list
	// A write for each line is most of the time of a long log. The newest commit
	// is shown at once, and the rest before this returns, so before any error.
	out := bufio.NewWriter(c.stdout)
	var writeErr error
	recordWriteErr := func(err error) {
		if writeErr == nil && err != nil {
			writeErr = ignoreBrokenPipe(err)
		}
	}
	defer func() { _ = out.Flush() }()

	for len(queue) > 0 {
		next := 0
		for i := 1; i < len(queue); i++ {
			if queue[i].commit.Committer.When.After(queue[next].commit.Committer.When) {
				next = i
			}
		}
		current, commit := queue[next].id, queue[next].commit
		queue = slices.Delete(queue, next, next+1)

		if asJSON {
			reports = append(reports, newCommitReport(current, commit))
		} else {
			if !first {
				_, err := fmt.Fprintln(out)
				recordWriteErr(err)
			}
			recordWriteErr(printCommit(out, current, commit))
			if first {
				first = false
				recordWriteErr(out.Flush())
			}
		}

		for _, p := range commit.Parents {
			if seen[p] {
				continue
			}
			seen[p] = true
			parent, err := readCommit(r, p)
			if err != nil {
				return err
			}
			queue = append(queue, queued{p, parent})
		}
	}

	if asJSON {
		return ignoreBrokenPipe(writeJSON(c.stdout, reports))
	}
	recordWriteErr(out.Flush())
	return writeErr
}

func printCommit(w io.Writer, id string, commit object.Commit) error {
	var err error
	write := func(format string, args ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format, args...)
		}
	}
	write("commit %s\n", id)
	if len(commit.Parents) > 1 {
		write("Merge:")
		for _, p := range commit.Parents {
			write(" %s", p[:7])
		}
		write("\n")
	}
	write("Author: %s <%s>\n", commit.Author.Name, commit.Author.Email)
	write("Date:   %s\n\n", commit.Author.When.Format(logDateLayout))

	msg := strings.TrimSuffix(commit.Message, "\n")
	for _, line := range strings.Split(msg, "\n") {
		if line == "" {
			write("    \n")
		} else {
			write("    %s\n", line)
		}
	}
	return err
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
