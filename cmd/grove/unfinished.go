package main

import (
	"fmt"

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
	pending, head, err := switchRecord(r)
	switch {
	case err != nil:
	case pending == "":
	case pending == head.ID: // HEAD had moved: only the record was left
		err = refs.EndSwitch(r)
	default:
		err = fmt.Errorf("a switch to %s is unfinished; %s", pending[:7], howToFinish(head))
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// switchRecord returns where an unfinished switch was heading, and HEAD.
func switchRecord(r *repo.Repo) (string, refs.Head, error) {
	head, err := refs.ReadHead(r)
	if err != nil {
		return "", head, err
	}
	pending, err := refs.PendingSwitch(r)
	return pending, head, err
}

func howToFinish(head refs.Head) string {
	back := head.Branch
	if back == "" {
		back = head.ID
	}
	return fmt.Sprintf("run grove checkout with that commit or its branch to finish it, or grove checkout %s to undo it", back)
}
