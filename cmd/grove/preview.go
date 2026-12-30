package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/oplog"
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
	// What would stop merge before it got to the files.
	stop, err := mergeBlocked(r, head)
	if err != nil {
		return err
	}
	if found[0] == m.Theirs {
		fmt.Fprintln(c.stdout, "Already up to date.")
		return stop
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

	if stop != nil {
		return stop
	}
	// Then the checks the merge makes before it writes anything.
	if _, _, err := mergeSwitch(c, r, m, found, ours, res, held); err != nil {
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

// mergeBlocked says why a merge would not get as far as the files: stop is nil
// if nothing is in its way. It reads what merge reads and tidies nothing away.
func mergeBlocked(r *repo.Repo, head refs.Head) (stop, err error) {
	if err := r.Locked(); err != nil {
		return err, nil
	}
	// merge records itself for undo first, after the newest record there.
	numbers, err := oplog.Numbers(r)
	if err != nil {
		return nil, err
	}
	if len(numbers) > 0 {
		if _, err := oplog.Read(r, numbers[len(numbers)-1]); err != nil {
			return fmt.Errorf("%w; move it elsewhere to carry on", err), nil
		}
	}
	m, merging, err := refs.ReadMerge(r)
	if err != nil {
		return nil, err
	}
	pending, err := refs.PendingSwitch(r)
	if err != nil {
		return nil, err
	}
	switch {
	case merging && m.Ours != head.ID && !mergeFinished(r, m, head.ID):
		return fmt.Errorf("cannot merge: HEAD has moved since the merge of %s began; check grove status, then know that the next grove merge only says so and forgets that merge", m.Name), nil
	case merging && m.Ours == head.ID, pending != "" && pending != head.ID:
		return errors.New("cannot merge: a merge, switch or undo is unfinished (see grove status)"), nil
	}
	return nil, nil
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
	// Every conflict leaves a file in res.Folder, so these are all the paths.
	all := maps.Clone(before)
	maps.Copy(all, after)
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
