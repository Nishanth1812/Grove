package main

import (
	"fmt"
	"slices"

	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

// lockForChange locks the repository for a command that changes it. Such a
// command waits until an unfinished switch is finished or undone.
func lockForChange(r *repo.Repo) (unlock func(), err error) {
	unlock, err = r.Lock()
	if err != nil {
		return nil, err
	}
	s, err := readState(r)
	switch {
	case err != nil:
	case s.pending == "":
	case refs.IsAbort(s.pending):
		err = fmt.Errorf("a merge abort was cut short; run grove merge --abort to finish it")
	case s.merging:
		err = fmt.Errorf("a merge was cut short; run grove merge %s to finish it, or grove merge --abort", s.merge.Name)
	default:
		err = fmt.Errorf("a switch to %s is unfinished; %s", s.pending[:7], howToFinish(s.head))
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// state is where the repository stands.
type state struct {
	head    refs.Head
	pending string // the commit that files were being written towards, or ""
	merge   refs.Merge
	merging bool
}

// mergeFinished reports whether HEAD is where the merge itself would put it.
func mergeFinished(r *repo.Repo, m refs.Merge, head string) bool {
	if head == m.Theirs {
		return true // a fast-forward
	}
	c, err := readCommit(r, head)
	return err == nil && slices.Equal(c.Parents, []string{m.Ours, m.Theirs})
}

// readState reads where the repository stands, and removes the records left
// over after HEAD had moved. The caller holds the lock.
func readState(r *repo.Repo) (s state, err error) {
	if s.head, err = refs.ReadHead(r); err != nil {
		return s, err
	}
	if s.merge, s.merging, err = refs.ReadMerge(r); err != nil {
		return s, err
	}
	if s.merging && s.merge.Ours != s.head.ID {
		s.merging = false
		finished := mergeFinished(r, s.merge, s.head.ID)
		if err := refs.EndMerge(r); err != nil {
			return s, err
		}
		// Said once, before conflict markers can be committed unawares.
		if !finished {
			return s, fmt.Errorf("HEAD has moved since the merge of %s began, so that merge is forgotten; check grove status before committing", s.merge.Name)
		}
	}
	if s.pending, err = refs.PendingSwitch(r); err != nil {
		return s, err
	}
	if verb, _, ok := refs.Replay(s.pending); ok {
		return s, fmt.Errorf("%s was cut short; run grove %s to finish it", aReplay(verb), verb)
	}
	if s.pending == s.head.ID {
		s.pending = ""
		return s, refs.EndSwitch(r)
	}
	return s, nil
}

func aReplay(verb string) string {
	if verb == "undo" {
		return "an undo"
	}
	return "a redo"
}

func howToFinish(head refs.Head) string {
	back := head.Branch
	if back == "" {
		back = head.ID
	}
	return fmt.Sprintf("run grove checkout with that commit or its branch to finish it, or grove checkout %s to undo it", back)
}
