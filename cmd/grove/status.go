package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

// runStatus only reads, so it takes no lock.
func runStatus(c *cli, args []string) error {
	short := len(args) == 1 && args[0] == "--short"
	asJSON := len(args) == 1 && args[0] == "--json"
	if len(args) > 0 && !short && !asJSON {
		return fmt.Errorf("usage: grove status [--short | --json]")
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
	m, merging, err := refs.ReadMerge(r)
	if err != nil {
		return err
	}
	merging = merging && m.Ours == head.ID
	var conflicts []merge.Conflict
	if merging {
		if conflicts, err = refs.ReadConflicts(r); err != nil {
			return err
		}
	}
	// Kept out of --short and --json output, which scripts read.
	out := c.stdout
	if short || asJSON {
		out = c.stderr
	}
	report := statusReport{Branch: head.Branch, Head: head.ID}
	if merging {
		report.Merging = m.Name
	}
	verb, _, replaying := refs.Replay(pending)
	switch {
	case replaying:
		report.Unfinished = verb
		fmt.Fprintf(out, "%s is unfinished: run grove %s to finish it.\n", capital(aReplay(verb)), verb)
	case refs.IsAbort(pending):
		report.Unfinished = "abort"
		fmt.Fprintf(out, "A merge abort was cut short: run grove merge --abort to finish it.\n")
	case pending != "" && pending != head.ID && merging:
		report.Unfinished = "merge"
		fmt.Fprintf(out, "A merge was cut short: run grove merge %s to finish it, or grove merge --abort.\n", m.Name)
	case pending != "" && pending != head.ID:
		report.Unfinished = "switch"
		fmt.Fprintf(out, "A switch to %s is unfinished: %s.\n", pending[:7], howToFinish(head))
	case merging && len(conflicts) > 0:
		fmt.Fprintf(out, "You are merging %s and have conflicts: fix them, grove add the files, then grove commit.\n", m.Name)
	case merging:
		fmt.Fprintf(out, "All conflicts are fixed but you are still merging %s: run grove commit.\n", m.Name)
	}

	switch {
	case asJSON:
		report.add(withConflicts(st, conflicts))
		return ignoreBrokenPipe(writeJSON(c.stdout, report))
	case short:
		buf := bufio.NewWriter(c.stdout)
		err := printShortStatus(buf, withConflicts(st, conflicts))
		return ignoreBrokenPipe(errors.Join(err, buf.Flush()))
	default:
		buf := bufio.NewWriter(c.stdout)
		err := printStatus(buf, head, st, conflicts, merging)
		return ignoreBrokenPipe(errors.Join(err, buf.Flush()))
	}
}

func isBrokenPipe(err error) bool {
	if errors.Is(err, syscall.EPIPE) {
		return true
	}
	if runtime.GOOS == "windows" {
		const (
			errBrokenPipe = syscall.Errno(109)
			errNoData     = syscall.Errno(232)
		)
		return errors.Is(err, errBrokenPipe) || errors.Is(err, errNoData)
	}
	return false
}

func ignoreBrokenPipe(err error) error {
	if isBrokenPipe(err) {
		return nil
	}
	return err
}

func capital(s string) string {
	return strings.ToUpper(s[:1]) + s[1:]
}

// conflictWords says in words what each conflict code means.
var conflictWords = map[string]string{"UU": "both modified", "AA": "both added", "DU": "deleted by us", "UD": "deleted by them"}

// withConflicts shows each path in conflict under its code, as Git does.
func withConflicts(st worktree.Status, conflicts []merge.Conflict) worktree.Status {
	codes := make(map[string]string, len(conflicts))
	for _, k := range conflicts {
		codes[k.Path] = k.Code
	}
	st.Changes = slices.DeleteFunc(st.Changes, func(c worktree.Change) bool { return codes[c.Path] != "" })
	for _, k := range conflicts {
		st.Changes = append(st.Changes, worktree.Change{Path: k.Path, Staged: k.Code[0], Unstaged: k.Code[1]})
	}
	slices.SortFunc(st.Changes, func(a, b worktree.Change) int { return strings.Compare(a.Path, b.Path) })
	return st
}

// printShortStatus writes the layout of "git status --porcelain".
func printShortStatus(w io.Writer, st worktree.Status) error {
	for _, change := range st.Changes {
		if _, err := fmt.Fprintf(w, "%c%c %s\n", change.Staged, change.Unstaged, quotePath(change.Path, true)); err != nil {
			return err
		}
	}
	for _, path := range st.Untracked {
		if _, err := fmt.Fprintf(w, "?? %s\n", quotePath(path, true)); err != nil {
			return err
		}
	}
	return nil
}

func printStatus(w io.Writer, head refs.Head, st worktree.Status, conflicts []merge.Conflict, merging bool) error {
	var err error
	write := func(format string, args ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format, args...)
		}
	}
	if head.Branch == "" {
		write("HEAD detached at %s\n", head.ID[:7])
	} else {
		write("On branch %s\n", head.Branch)
	}
	if head.ID == "" {
		write("\nNo commits yet\n")
	}

	unmerged := make(map[string]bool, len(conflicts))
	if len(conflicts) > 0 {
		write("\nUnmerged paths:\n")
		for _, k := range conflicts {
			unmerged[k.Path] = true
			write("\t%-17s%s\n", conflictWords[k.Code]+":", quotePath(k.Path, false))
		}
	}
	group := func(title string, side func(worktree.Change) byte) {
		words := map[byte]string{'A': "new:", 'M': "modified:", 'D': "deleted:", 'T': "typechange: "}
		for _, change := range st.Changes {
			if word, ok := words[side(change)]; ok && !unmerged[change.Path] {
				if title != "" {
					write("\n%s:\n", title)
					title = ""
				}
				write("\t%-10s%s\n", word, quotePath(change.Path, false))
			}
		}
	}
	group("Changes to be committed", func(change worktree.Change) byte { return change.Staged })
	group("Changes not staged for commit", func(change worktree.Change) byte { return change.Unstaged })
	if len(st.Untracked) > 0 {
		write("\nUntracked files:\n")
		for _, path := range st.Untracked {
			write("\t%s\n", quotePath(path, false))
		}
	}

	if !merging && len(st.Changes) == 0 && len(st.Untracked) == 0 && len(conflicts) == 0 {
		write("\nnothing to commit, working tree clean\n")
	}
	return err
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
