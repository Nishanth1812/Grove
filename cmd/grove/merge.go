package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

const (
	mergeUsage     = "usage: grove merge ([--preview] (<branch> | <commit>) | --abort)"
	mergeBaseUsage = "usage: grove merge-base <commit> <commit>"
)

// runMergeBase only reads, so it takes no lock.
func runMergeBase(c *cli, args []string) error {
	if len(args) != 2 {
		return errors.New(mergeBaseUsage)
	}
	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	var ids [2]string
	for i, rev := range args {
		if ids[i], err = refs.Resolve(r, rev); err != nil {
			return err
		}
	}
	bases, err := bases(r, ids[0], ids[1])
	if err != nil {
		return err
	}
	if len(bases) == 0 {
		return errors.New("no common ancestor")
	}
	fmt.Fprintln(c.stdout, bases[0])
	return nil
}

func bases(r *repo.Repo, a, b string) ([]string, error) {
	return merge.Bases(func(id string) (object.Commit, error) { return readCommit(r, id) }, a, b)
}

func runMerge(c *cli, args []string) error {
	preview := len(args) == 2 && args[0] == "--preview"
	if preview {
		args = args[1:]
	}
	if len(args) != 1 || args[0] == "" || (strings.HasPrefix(args[0], "-") && (preview || args[0] != "--abort")) {
		return errors.New(mergeUsage)
	}
	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	if preview {
		return previewMerge(c, r, args[0])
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
	finish, err := c.startRecord(r, "merge", args)
	switch {
	case err == nil:
		defer finish()
	case args[0] == "--abort":
		// The way out of a merge must not depend on being able to record it.
		fmt.Fprintf(c.stderr, "warning: this cannot be undone: %v\n", err)
	default:
		return err
	}
	switch {
	case args[0] == "--abort":
		if !s.merging {
			if refs.IsAbort(s.pending) {
				return refs.EndSwitch(r)
			}
			return errors.New("there is no merge to abort; grove status shows where things stand")
		}
		return abortMerge(c, r, s.merge)
	case refs.IsAbort(s.pending):
		return errors.New("a merge abort was cut short; run grove merge --abort to finish it")
	case s.merging && s.pending != "":
		return resumeMerge(c, r, s, args[0])
	case s.merging:
		return fmt.Errorf("a merge of %s is in progress; finish it with grove commit, or undo it with grove merge --abort", s.merge.Name)
	case s.pending != "":
		return fmt.Errorf("a switch to %s is unfinished; %s", s.pending[:7], howToFinish(s.head))
	}
	return startMerge(c, r, s.head, args[0])
}

func startMerge(c *cli, r *repo.Repo, head refs.Head, name string) error {
	m, found, err := describeMerge(r, head, name)
	if err != nil {
		return err
	}
	if found[0] == m.Theirs {
		fmt.Fprintln(c.stdout, "Already up to date.")
		return nil
	}
	// Check cleanliness before running the merge so a refused merge does no
	// heavy merge work and writes no stray objects.
	ours, err := commitFiles(r, m.Ours)
	if err != nil {
		return err
	}
	staged, err := loadIndex(r)
	if err != nil {
		return err
	}
	if err := clean(c, r, "merge", ours, staged); err != nil {
		return err
	}
	held := map[string][]byte{}
	_, res, err := planMergeWithOurs(r, m, found, held, ours)
	if err != nil {
		return err
	}
	s, _, err := mergeSwitchWithStaged(c, r, m, found, ours, res, staged, held)
	if err != nil {
		return err
	}
	// All checks passed: now persist any newly merged blobs needed by the result.
	if err := storeHeldBlobs(r.Path("objects"), held, res); err != nil {
		return err
	}
	s.Unstored = nil
	// The order matters: with a merge recorded and no switch pending, the files
	// are all in place, and commit may finish it.
	if err := refs.BeginSwitch(r, m.Theirs); err != nil {
		return err
	}
	if err := refs.BeginMerge(r, m); err != nil {
		// No file has changed, so do not leave what looks like a cut-short switch.
		return errors.Join(err, refs.EndSwitch(r))
	}
	return finishMerge(c, r, head, m, found, s, res, staged)
}

func storeHeldBlobs(objectsDir string, held map[string][]byte, res merge.Result) error {
	if len(held) == 0 {
		return nil
	}
	needed := make(map[string][]byte)
	for _, e := range slices.Concat(res.Folder, res.Staged) {
		if data, ok := held[e.ID]; ok {
			needed[e.ID] = data
		}
	}
	ids := make([]string, 0, len(needed))
	for id := range needed {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return object.Each(len(ids), func(i int) error {
		_, err := object.Write(objectsDir, object.TypeBlob, needed[ids[i]])
		return err
	})
}

// describeMerge looks up what merging name into head means: the record it would
// leave and the common ancestors of the two. It writes nothing.
func describeMerge(r *repo.Repo, head refs.Head, name string) (refs.Merge, []string, error) {
	var m refs.Merge
	if head.ID == "" {
		return m, nil, fmt.Errorf("cannot merge: %w", refs.ErrNoCommits)
	}
	target, err := findTarget(r, name)
	if err != nil {
		return m, nil, err
	}
	m = refs.Merge{Theirs: target.ID, Ours: head.ID, Name: name, Message: "Merge commit '" + name + "'"}
	if target.Branch != "" {
		m.Name, m.Message = target.Branch, "Merge branch '"+target.Branch+"'"
	}
	// Git does not say "into" for the branches projects start with.
	switch head.Branch {
	case "main", "master":
	case "":
		m.Message += " into HEAD"
	default:
		m.Message += " into " + head.Branch
	}

	found, err := bases(r, m.Ours, m.Theirs)
	if err == nil && len(found) == 0 {
		err = fmt.Errorf("cannot merge: %s shares no history with HEAD; grove checkout %[1]s looks at it on its own", name)
	}
	return m, found, err
}

// mergeSwitch works out the files a merge would write, and makes the checks it
// has to pass before anything is written. unstored holds the contents that are
// not in the object store.
func mergeSwitch(c *cli, r *repo.Repo, m refs.Merge, found []string, ours []index.Entry, res merge.Result, unstored map[string][]byte) (s worktree.Switch, staged []index.Entry, err error) {
	if staged, err = loadIndex(r); err != nil {
		return s, nil, err
	}
	if err := clean(c, r, "merge", ours, staged); err != nil {
		return s, nil, err
	}
	return mergeSwitchWithStaged(c, r, m, found, ours, res, staged, unstored)
}

func mergeSwitchWithStaged(c *cli, r *repo.Repo, m refs.Merge, found []string, ours []index.Entry, res merge.Result, staged []index.Entry, unstored map[string][]byte) (s worktree.Switch, _ []index.Entry, err error) {
	foldCase := worktree.FoldsCase(r.GroveDir)
	if s, err = worktree.PlanSwitch(ours, res.Folder, foldCase); err != nil {
		return s, nil, err
	}
	s.Unstored = unstored
	if err := s.Check(r.WorkTree, r.Path("objects"), ours, foldCase); err != nil {
		return s, nil, err
	}
	// A merge that commits by itself does so once the files are written, which
	// is too late to find there is nobody to commit as.
	if found[0] != m.Ours && len(res.Conflicts) == 0 {
		err = canCommit(r, m.Theirs)
	}
	return s, staged, err
}

// canCommit reports why a merge commit could not be stored, if it could not.
// Any object ID does for tree, as only the form of the commit is checked.
func canCommit(r *repo.Repo, tree string) error {
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	author, committer, err := buildSignatures(cfg)
	if err == nil {
		_, err = object.EncodeCommit(object.Commit{Tree: tree, Author: author, Committer: committer, Message: "merge"})
	}
	if err != nil {
		return fmt.Errorf("cannot merge, as the merge commit could not be made: %w (check [user] in .grove/config and the GROVE_AUTHOR_ and GROVE_COMMITTER_ variables)", err)
	}
	return nil
}

// mergeBases finds again the common ancestors that a recorded merge started
// from.
func mergeBases(r *repo.Repo, m refs.Merge) ([]string, error) {
	found, err := bases(r, m.Ours, m.Theirs)
	if err == nil && len(found) == 0 {
		err = errors.New("the merged commits share no history")
	}
	return found, err
}

// planMerge works out what a merge comes to. It reads only the commits, so it
// gives the same answer however far the merge got. The contents it combines are
// stored, or kept in held if that is not nil.
func planMerge(r *repo.Repo, m refs.Merge, found []string, held map[string][]byte) (ours []index.Entry, res merge.Result, err error) {
	return planMergeWithOurs(r, m, found, held, nil)
}

func planMergeWithOurs(r *repo.Repo, m refs.Merge, found []string, held map[string][]byte, knownOurs []index.Entry) (ours []index.Entry, res merge.Result, err error) {
	blobs := merge.Blobs{Dir: r.Path("objects"), Held: held}
	commitCache := make(map[string]object.Commit)
	fileCache := make(map[string][]index.Entry)
	if knownOurs != nil {
		fileCache[m.Ours] = knownOurs
	}
	getCommit := func(id string) (object.Commit, error) {
		if c, ok := commitCache[id]; ok {
			return c, nil
		}
		c, err := readCommit(r, id)
		if err == nil {
			commitCache[id] = c
		}
		return c, err
	}
	getFiles := func(id string) ([]index.Entry, error) {
		if entries, ok := fileCache[id]; ok {
			return entries, nil
		}
		c, err := getCommit(id)
		if err != nil {
			return nil, err
		}
		entries, err := index.ReadTree(r.Path("objects"), c.Tree)
		if err == nil {
			fileCache[id] = entries
		}
		return entries, err
	}
	base, err := merge.Ancestor(blobs, found, getCommit, getFiles)
	if err != nil {
		return nil, res, err
	}
	if ours, err = getFiles(m.Ours); err != nil {
		return nil, res, err
	}
	theirs, err := getFiles(m.Theirs)
	if err != nil {
		return nil, res, err
	}
	res, err = merge.Files(blobs, base, ours, theirs,
		merge.Labels{Ours: "HEAD", Base: merge.BaseName(found), Theirs: m.Name})
	return ours, res, err
}

// finishMerge writes the result of a merge that has been recorded, and moves
// HEAD if nothing is left for the user to do.
func finishMerge(c *cli, r *repo.Repo, head refs.Head, m refs.Merge, found []string, s worktree.Switch, res merge.Result, staged []index.Entry) error {
	if err := apply(c, r, s, res.Staged, staged); err != nil {
		return err
	}
	if found[0] == m.Ours { // nothing of ours to combine: just move forward
		if err := refs.UpdateHead(r, head, m.Theirs); err != nil {
			return err
		}
		if err := refs.EndMerge(r); err != nil {
			return err
		}
		if err := refs.EndSwitch(r); err != nil {
			return err
		}
		fmt.Fprintf(c.stdout, "Updating %s..%s\nFast-forward\n", m.Ours[:7], m.Theirs[:7])
		return nil
	}
	if err := refs.WriteConflicts(r, res.Conflicts); err != nil {
		return err
	}
	if err := refs.EndSwitch(r); err != nil {
		return err
	}
	if len(res.Conflicts) > 0 {
		printConflicts(c, m, res)
		return errors.New("automatic merge failed; fix the conflicts, grove add the files, then grove commit")
	}
	id, err := commitMerge(c, r, head, m, m.Message)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.stdout, "Merge made: %s\n", id[:7])
	return nil
}

func printConflicts(c *cli, m refs.Merge, res merge.Result) {
	marked := make(map[string]bool) // paths whose two versions differ
	for i, e := range res.Folder {
		marked[e.Path] = e.ID != res.Staged[i].ID
	}
	for _, k := range res.Conflicts {
		path := quotePath(k.Path, false)
		switch {
		case k.Why != "":
			fmt.Fprintf(c.stdout, "CONFLICT (%s): %s: %s; ours is kept\n", conflictKind(k.Code), path, k.Why)
		case k.Code == "DU":
			fmt.Fprintf(c.stdout, "CONFLICT (modify/delete): %s deleted in HEAD and modified in %s; theirs is in the folder\n", path, m.Name)
		case k.Code == "UD":
			fmt.Fprintf(c.stdout, "CONFLICT (modify/delete): %s modified in HEAD and deleted in %s; ours is kept\n", path, m.Name)
		case !marked[k.Path]:
			fmt.Fprintf(c.stdout, "CONFLICT (%s): %s cannot be marked; ours is kept\n", conflictKind(k.Code), path)
		default:
			fmt.Fprintf(c.stdout, "CONFLICT (%s): merge conflict in %s\n", conflictKind(k.Code), path)
		}
	}
}

func conflictKind(code string) string {
	if code == "AA" {
		return "add/add"
	}
	return "content"
}

// commitMerge commits the staging list with both sides of the merge as parents
// and ends the merge.
func commitMerge(c *cli, r *repo.Repo, head refs.Head, m refs.Merge, message string) (string, error) {
	// A damaged record must not put a missing parent into history.
	if _, err := readCommit(r, m.Theirs); err != nil {
		return "", fmt.Errorf("cannot commit the merge of %s: %w (grove merge --abort undoes it)", m.Name, err)
	}
	entries, err := loadIndex(r)
	if err != nil {
		return "", err
	}
	// A HEAD that cannot be read only means every blob is read in full.
	ours, _ := readCommit(r, head.ID)
	tree, err := index.WriteTree(r.Path("objects"), entries, ours.Tree)
	if err != nil {
		return "", err
	}
	id, err := storeCommit(r, tree, []string{head.ID, m.Theirs}, message)
	if err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	if err := refs.UpdateHead(r, head, id); err != nil {
		return "", err
	}
	// The commit is made, so a record that will not go is only worth a warning:
	// the next command drops it.
	if err := refs.EndMerge(r); err != nil {
		fmt.Fprintf(c.stderr, "warning: %v\n", err)
	}
	return id, nil
}

// resumeMerge finishes a merge that was cut short while writing files. A file
// may be as we had it, as the merge leaves it, or missing.
func resumeMerge(c *cli, r *repo.Repo, s state, name string) error {
	target, err := findTarget(r, name)
	if err != nil {
		return err
	}
	if target.ID != s.merge.Theirs {
		// By ID, which still works if the branch has moved since.
		return fmt.Errorf("a merge was cut short; run grove merge %s to finish it, or grove merge --abort", s.merge.Theirs[:7])
	}
	found, err := mergeBases(r, s.merge)
	if err != nil {
		return err
	}
	ours, res, err := planMerge(r, s.merge, found, nil)
	if err != nil {
		return err
	}
	foldCase := worktree.FoldsCase(r.GroveDir)
	sw, err := worktree.PlanSwitch(ours, res.Folder, foldCase)
	if err != nil {
		return err
	}
	staged, err := loadIndex(r)
	if err != nil {
		return err
	}
	if err := sw.Check(r.WorkTree, r.Path("objects"), slices.Concat(ours, res.Folder), foldCase); err != nil {
		return err
	}
	return finishMerge(c, r, s.head, s.merge, found, sw, res, staged)
}

// abortMerge puts the folder and the staging list back as HEAD has them. What
// the user wrote into a file that this overwrites is stored first, and its ID
// printed.
func abortMerge(c *cli, r *repo.Repo, m refs.Merge) error {
	ours, err := commitFiles(r, m.Ours)
	if err != nil {
		return err
	}
	staged, err := loadIndex(r)
	if err != nil {
		return err
	}
	var res merge.Result
	found, planErr := mergeBases(r, m)
	if planErr == nil {
		_, res, planErr = planMerge(r, m, found, nil)
	}
	from := res.Folder
	if planErr != nil {
		// The way out must not depend on the other side being readable.
		fmt.Fprintf(c.stderr, "warning: cannot work out what the merge did (%v); putting back every file of HEAD\n", planErr)
		from = staged
	}
	foldCase := worktree.FoldsCase(r.GroveDir)
	s, err := worktree.PlanSwitch(from, ours, foldCase)
	if err != nil {
		return err
	}
	if planErr != nil {
		s.Write = ours
	}
	// A conflict may leave our version in the folder, for the user to change.
	for _, k := range res.Conflicts {
		listed := func(e index.Entry) bool { return e.Path == k.Path }
		if i := slices.IndexFunc(ours, listed); i >= 0 && !slices.ContainsFunc(s.Write, listed) {
			s.Write = append(s.Write, ours[i])
		}
	}
	kept := make(map[string]bool)
	s.Keep = func(path string, data []byte) error {
		id, err := object.Write(r.Path("objects"), object.TypeBlob, data)
		if err != nil {
			return err
		}
		kept[id] = true
		fmt.Fprintf(c.stdout, "your version of %s is kept as %s (grove cat-file -p %[2]s)\n", quotePath(filepath.ToSlash(path), false), id)
		return nil
	}
	if err := s.Check(r.WorkTree, r.Path("objects"), slices.Concat(ours, res.Folder), foldCase); err != nil {
		return err
	}
	// What was staged and is now only in the list is named too.
	known := make(map[string]bool)
	for _, e := range slices.Concat(ours, res.Folder, res.Staged) {
		known[e.Path+"\x00"+e.ID] = true
	}
	for _, e := range staged {
		if !known[e.Path+"\x00"+e.ID] && !kept[e.ID] {
			typ, _, err := object.Stat(r.Path("objects"), e.ID)
			if err == nil && typ != object.TypeBlob {
				err = fmt.Errorf("object %s is a %s, not a blob", e.ID, typ)
			}
			if err != nil {
				return fmt.Errorf("cannot keep what you had staged for %s: %w", quotePath(e.Path, false), err)
			}
			fmt.Fprintf(c.stdout, "what you had staged for %s is kept as %s\n", quotePath(e.Path, false), e.ID)
		}
	}
	if err := refs.BeginAbort(r); err != nil {
		return err
	}
	if err := apply(c, r, s, ours, staged); err != nil {
		return err
	}
	// The merge record goes first, so that it is never there without its files.
	if err := refs.EndMerge(r); err != nil {
		return err
	}
	if err := refs.EndSwitch(r); err != nil {
		return err
	}
	fmt.Fprintln(c.stdout, "Merge aborted.")
	return nil
}
