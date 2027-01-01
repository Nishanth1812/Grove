package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

const checkoutUsage = "usage: grove checkout (<branch> | <commit> | -b <new-branch>)"

func runCheckout(c *cli, args []string) error {
	create := len(args) == 2 && args[0] == "-b"
	if !create && len(args) != 1 {
		return errors.New(checkoutUsage)
	}
	name := args[len(args)-1]
	if name == "" || strings.HasPrefix(name, "-") {
		return errors.New(checkoutUsage)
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

	s, err := readState(r)
	if err != nil {
		return err
	}
	head, pending := s.head, s.pending
	if s.merging {
		return fmt.Errorf("you are merging %s; finish with grove commit, or undo it with grove merge --abort", s.merge.Name)
	}
	finish, err := c.startRecord(r, "checkout", args)
	if err != nil {
		return err
	}
	defer finish()
	if pending != "" {
		if refs.IsAbort(pending) {
			return errors.New("a merge abort was cut short; run grove merge --abort to finish it")
		}
		if create {
			return fmt.Errorf("a switch to %s is unfinished; %s", pending[:7], howToFinish(head))
		}
		return resume(c, r, head, pending, name)
	}
	if create {
		return newBranch(c, r, head, name)
	}
	if head.ID != "" && (name == head.Branch || name == "HEAD") {
		if head.Branch == "" {
			fmt.Fprintf(c.stdout, "HEAD is already at %s\n", head.ID[:7])
		} else {
			fmt.Fprintf(c.stdout, "Already on '%s'\n", head.Branch)
		}
		return nil
	}

	target, err := findTarget(r, name)
	if err != nil {
		return err
	}
	if err := switchFiles(c, r, head.ID, target.ID); err != nil {
		return err
	}
	return arrive(c, r, target)
}

// arrive moves HEAD, last, so that it names a commit only once its files are
// there, and drops the record of the switch.
func arrive(c *cli, r *repo.Repo, target refs.Head) error {
	if err := refs.SetHead(r, target); err != nil {
		return err
	}
	if err := refs.EndSwitch(r); err != nil {
		return err
	}
	if target.Branch == "" {
		fmt.Fprintf(c.stdout, "HEAD is now detached at %s\n", target.ID[:7])
	} else {
		fmt.Fprintf(c.stdout, "Switched to branch '%s'\n", target.Branch)
	}
	return nil
}

// newBranch adds a branch at the current commit and switches to it. No file
// changes, so what is not committed yet stays. Before the first commit there
// is nothing to add; HEAD just names the branch to commit on.
func newBranch(c *cli, r *repo.Repo, head refs.Head, name string) error {
	if head.ID == "" {
		if err := refs.CheckNewBranch(r, name); err != nil {
			return err
		}
	} else {
		if _, err := readCommit(r, head.ID); err != nil {
			return err
		}
		if err := refs.CreateBranch(r, name, head.ID); err != nil {
			return err
		}
		if actual, err := refs.ActualBranchName(r, name); err == nil {
			name = actual
		}
	}
	if err := refs.SetHead(r, refs.Head{Branch: name}); err != nil {
		return err
	}
	fmt.Fprintf(c.stdout, "Switched to a new branch '%s'\n", name)
	return nil
}

// findTarget reads name as a full 40-digit object ID, a branch, or a short ID
// in that precedence order, matching refs.Resolve.
func findTarget(r *repo.Repo, name string) (refs.Head, error) {
	fullHex := len(name) == 40
	if fullHex {
		_, err := hex.DecodeString(name)
		fullHex = err == nil
	}
	if !fullHex && refs.ValidateBranchName(name) == nil {
		id, err := refs.ReadBranch(r, name)
		if err != nil {
			return refs.Head{}, err
		}
		if id != "" {
			// The disk may have opened it under another letter case. HEAD takes
			// the branch's own spelling.
			actual, err := refs.ActualBranchName(r, name)
			if err != nil {
				return refs.Head{}, err
			}
			return refs.Head{Branch: actual, ID: id}, nil
		}
	}
	id, err := refs.Resolve(r, name)
	if err != nil {
		return refs.Head{}, err
	}
	return refs.Head{ID: id}, nil
}

// commitFiles lists the files of a commit, or none for "".
func commitFiles(r *repo.Repo, id string) ([]index.Entry, error) {
	if id == "" {
		return nil, nil
	}
	commit, err := readCommit(r, id)
	if err != nil {
		return nil, err
	}
	return index.ReadTree(r.Path("objects"), commit.Tree)
}

// switchFiles makes the folder and the staging list go from one commit to
// another. It refuses if anything that is not committed would be lost.
func switchFiles(c *cli, r *repo.Repo, fromID, toID string) error {
	from, err := commitFiles(r, fromID)
	if err != nil {
		return err
	}
	to, err := commitFiles(r, toID)
	if err != nil {
		return err
	}
	foldCase := worktree.FoldsCase(r.GroveDir)
	s, err := worktree.PlanSwitch(from, to, foldCase)
	if err != nil {
		return err
	}
	if len(s.Write)+len(s.Delete) == 0 {
		return nil // the same files: nothing to lose, so nothing to check
	}

	staged, err := loadIndex(r)
	if err != nil {
		return err
	}
	if err := clean(c, r, "switch", from, staged); err != nil {
		return err
	}
	if err := s.Check(r.WorkTree, r.Path("objects"), from, foldCase); err != nil {
		return err
	}
	// From here on a failure leaves the folder part way, and the record says so.
	if err := refs.BeginSwitch(r, toID); err != nil {
		return err
	}
	return apply(c, r, s, to, staged)
}

// resume finishes a switch that was cut short, or undoes it if name is where
// HEAD still is. A file may be as either commit has it, or missing; anything
// else is somebody's edit and stops it.
func resume(c *cli, r *repo.Repo, head refs.Head, pending, name string) error {
	target := head
	if name != "HEAD" && name != head.Branch {
		var err error
		if target, err = findTarget(r, name); err != nil {
			return err
		}
	}
	if target.ID != pending && target.ID != head.ID {
		return fmt.Errorf("a switch to %s is unfinished; %s", pending[:7], howToFinish(head))
	}
	here, err := commitFiles(r, head.ID)
	if err != nil {
		return err
	}
	there, err := commitFiles(r, pending)
	if err != nil {
		return err
	}
	from, to := here, there
	if target.ID == head.ID {
		from, to = there, here
	}
	foldCase := worktree.FoldsCase(r.GroveDir)
	s, err := worktree.PlanSwitch(from, to, foldCase)
	if err != nil {
		return err
	}
	staged, err := loadIndex(r)
	if err != nil {
		return err
	}
	if err := s.Check(r.WorkTree, r.Path("objects"), slices.Concat(here, there), foldCase); err != nil {
		return err
	}
	if err := apply(c, r, s, to, staged); err != nil {
		return err
	}
	return arrive(c, r, target)
}

// clean refuses unless the staging list and the listed files are as committed.
func clean(c *cli, r *repo.Repo, doing string, committed, staged []index.Entry) error {
	// Untracked files do not matter here: Check looks at any in the way.
	st, err := worktree.Compare(r.WorkTree, committed, staged, worktree.IgnoreAll(), c.stderr)
	if err != nil {
		return err
	}
	if n := len(st.Changes); n > 0 {
		more := ""
		if n > 1 {
			more = fmt.Sprintf(" and %d more", n-1)
		}
		return fmt.Errorf("cannot %s: %s%s changed and not committed (see grove status)", doing, quotePath(st.Changes[0].Path, false), more)
	}
	return nil
}

// apply writes the files and then the staging list that describes them. old is
// the list as it was.
func apply(c *cli, r *repo.Repo, s worktree.Switch, to, old []index.Entry) error {
	// Noted first: afterwards what the files held is gone.
	if err := c.noteFiles(r, s); err != nil {
		return err
	}
	written, err := s.Apply(r.WorkTree, r.Path("objects"), r.Path("checkout-tmp"))
	if err != nil {
		return err
	}
	known := make(map[string]index.Entry, len(written)+len(old))
	for _, e := range old {
		known[e.Path] = e
	}
	for _, e := range written {
		known[e.Path] = e
	}
	list := make([]index.Entry, len(to))
	for i, e := range to {
		// A file not written keeps what was known of it. Without that, the
		// time is left at 0, and the file is read to compare it.
		if k, ok := known[e.Path]; ok && k.ID == e.ID && k.Mode == e.Mode {
			e = k
		}
		list[i] = e
	}
	return index.Write(r.Path(index.FileName), list)
}
