package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

// previewMerge says what merging name would do, and fails if the merge would not
// go through. It writes nothing, so it takes no lock.
func previewMerge(c *cli, r *repo.Repo, name string) error {
	head, err := refs.ReadHead(r)
	if err != nil {
		return err
	}
	m, found, err := describeMerge(r, head, name)
	if err != nil {
		return err
	}
	if found[0] == m.Theirs {
		fmt.Fprintln(c.stdout, "Already up to date.")
		return nil
	}
	held := map[string][]byte{}
	ours, res, err := planMerge(r, m, found, held)
	if err != nil {
		return err
	}

	into := head.Branch
	if into == "" {
		into = "HEAD"
	}
	if found[0] == m.Ours {
		fmt.Fprintf(c.stdout, "Would fast-forward %s to %s\n", into, m.Name)
	} else {
		fmt.Fprintf(c.stdout, "Would merge %s into %s\n", m.Name, into)
	}
	printPreview(c, ours, res)

	// Then the checks the merge makes before it writes anything.
	recorded, merging, err := refs.ReadMerge(r)
	if err != nil {
		return err
	}
	pending, err := refs.PendingSwitch(r)
	if err != nil {
		return err
	}
	if merging && recorded.Ours == head.ID || pending != "" && pending != head.ID {
		return errors.New("cannot merge: a merge, switch or undo is unfinished (see grove status)")
	}
	if _, _, err := mergeSwitch(c, r, ours, res, held); err != nil {
		return err
	}
	switch n := len(res.Conflicts); n {
	case 0:
		return nil
	case 1:
		return errors.New("the merge would stop with 1 conflict to fix")
	default:
		return fmt.Errorf("the merge would stop with %d conflicts to fix", n)
	}
}

// printPreview lists the paths the merge would change or leave in conflict.
func printPreview(c *cli, ours []index.Entry, res merge.Result) {
	byPath := func(entries []index.Entry) map[string]index.Entry {
		m := make(map[string]index.Entry, len(entries))
		for _, e := range entries {
			m[e.Path] = e
		}
		return m
	}
	before, after := byPath(ours), byPath(res.Folder)
	clashed := make(map[string]string, len(res.Conflicts))
	for _, k := range res.Conflicts {
		clashed[k.Path] = k.Code
	}
	// A conflict can leave our version in place, so it is not in either list of
	// changes.
	all := maps.Clone(before)
	maps.Copy(all, after)
	for _, k := range res.Conflicts {
		all[k.Path] = index.Entry{}
	}
	listed := false
	for _, path := range slices.Sorted(maps.Keys(all)) {
		was, had := before[path]
		now, has := after[path]
		kind, why := "", ""
		switch {
		case clashed[path] != "":
			kind, why = "CONFLICT:", " ("+conflictWords[clashed[path]]+")"
		case !had:
			kind = "new:"
		case !has:
			kind = "deleted:"
		case was.ID != now.ID || was.Mode != now.Mode:
			kind = "modified:"
		default:
			continue
		}
		listed = true
		fmt.Fprintf(c.stdout, "  %-11s%s%s\n", kind, quotePath(path, false), why)
	}
	if !listed {
		fmt.Fprintln(c.stdout, "  no files would change")
	}
}
