package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/oplog"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

// startRecord notes where things stand before a command changes them, so that
// it can be undone. The caller holds the lock and calls finish when the command
// is over, however it ended.
func (c *cli) startRecord(r *repo.Repo, name string, args []string) (finish func(), err error) {
	nothing := func() {}
	latest, err := oplog.LatestNumber(r)
	if err != nil {
		return nil, err
	}
	pending, err := refs.PendingSwitch(r)
	if err != nil {
		return nil, err
	}
	next := 1
	if latest > 0 {
		last, err := oplog.Read(r, latest)
		if err != nil {
			return nil, fmt.Errorf("%w; move it elsewhere to carry on", err)
		}
		next = last.N + 1
		if last.Status == oplog.Open {
			if pending != "" { // this command finishes or undoes that one
				c.record = &last
				return c.finishRecord(r), nil
			}
			if err := closeRecord(r, last, nil, ""); err != nil { // that one was killed
				return nil, err
			}
		}
	}
	if pending != "" {
		return nothing, nil // cut short with no record, so where it began is not known
	}
	before, rawIdx, err := captureStateWithCache(r, nil, "")
	if err != nil {
		return nil, fmt.Errorf("record this for undo: %w", err)
	}
	rec := &oplog.Record{N: next, Status: oplog.Open, Command: commandLine(name, args), Time: time.Now().Unix(), Before: before}
	if err := oplog.Write(r, *rec); err != nil {
		return nil, err
	}
	c.record = rec
	c.indexSnapRaw = rawIdx
	c.indexSnapID = before.Index
	return c.finishRecord(r), nil
}

func (c *cli) finishRecord(r *repo.Repo) func() {
	return func() {
		rec := c.record
		rawIdx, idxID := c.indexSnapRaw, c.indexSnapID
		c.record = nil
		c.indexSnapRaw, c.indexSnapID = nil, ""
		if rec == nil {
			return
		}
		// A switch cut short is closed by whatever finishes it.
		pending, err := refs.PendingSwitch(r)
		if err == nil && pending == "" {
			err = closeRecord(r, *rec, rawIdx, idxID)
		}
		if err != nil {
			fmt.Fprintf(c.stderr, "warning: %v\n", err)
		}
	}
}

// closeRecord adds where things stand now to an open record, or drops it if
// nothing changed. A change ends the chance to redo what was undone before it.
func closeRecord(r *repo.Repo, rec oplog.Record, cachedIdxRaw []byte, cachedIdxID string) error {
	after, _, err := captureStateWithCache(r, cachedIdxRaw, cachedIdxID)
	if err != nil {
		return fmt.Errorf("record this for undo: %w", err)
	}
	rec.Files = slices.DeleteFunc(rec.Files, func(f oplog.File) bool { return f.Before == f.After })
	if len(rec.Files) == 0 && reflect.DeepEqual(rec.Before, after) {
		return oplog.Remove(r, rec.N)
	}
	numbers, err := oplog.Numbers(r)
	if err != nil {
		return err
	}
	for _, n := range slices.Backward(numbers) {
		if n >= rec.N {
			continue
		}
		older, err := oplog.Read(r, n)
		if err != nil {
			return err
		}
		if older.Status == oplog.Done {
			break
		}
		if older.Status == oplog.Undone {
			older.Status = oplog.Spent
			if err := oplog.Write(r, older); err != nil {
				return err
			}
		}
	}
	rec.Status, rec.After = oplog.Done, after
	return oplog.Write(r, rec)
}

// captureState reads everything but the folder that a command can change.
func captureState(r *repo.Repo) (oplog.State, error) {
	s, _, err := captureStateWithCache(r, nil, "")
	return s, err
}

func captureStateWithCache(r *repo.Repo, cachedIdxRaw []byte, cachedIdxID string) (s oplog.State, rawIdx []byte, err error) {
	head, err := refs.ReadHead(r)
	if err != nil {
		return s, nil, err
	}
	if s.Branch = head.Branch; s.Branch == "" {
		s.ID = head.ID
	}
	names, err := refs.ListBranches(r)
	if err != nil {
		return s, nil, err
	}
	s.Branches = make(map[string]string, len(names))
	for _, name := range names {
		id, err := refs.ReadBranch(r, name)
		if err != nil { // such as a file a sync tool left there: no reason to stop
			id = oplog.Unreadable
		}
		s.Branches[name] = id
	}
	idxPath := r.Path(index.FileName)
	if info, statErr := os.Lstat(idxPath); statErr == nil && info.Mode().IsRegular() {
		if data, readErr := os.ReadFile(idxPath); readErr == nil {
			rawIdx = data
		}
	}
	if len(rawIdx) > 0 && cachedIdxID != "" && bytes.Equal(rawIdx, cachedIdxRaw) {
		s.Index = cachedIdxID
	} else {
		entries, err := loadIndex(r)
		if err != nil {
			return s, nil, err
		}
		// An empty list needs no object, so a command that fails leaves none.
		if len(entries) == 0 {
			s.Index, err = emptyList()
		} else {
			s.Index, err = object.Write(r.Path("objects"), object.TypeBlob, index.Encode(entries))
		}
		if err != nil {
			return s, nil, err
		}
	}
	merge, merging, err := refs.ReadMerge(r)
	if err != nil || !merging {
		return s, rawIdx, err
	}
	s.Merge = &merge
	s.Conflicts, err = refs.ReadConflicts(r)
	return s, rawIdx, err
}

// noteFiles records what the files of a switch hold now and what it will leave,
// and stores that before the switch touches any of them.
func (c *cli) noteFiles(r *repo.Repo, s worktree.Switch) error {
	if c.record == nil {
		return nil
	}
	foldCase := worktree.FoldsCase(r.GroveDir)
	at := make(map[string]int, len(c.record.Files))
	for i, f := range c.record.Files {
		at[f.Path] = i
	}
	gone := make(map[string]string, len(s.Delete)) // by name in any letter case
	for _, e := range s.Delete {
		gone[strings.ToLower(e.Path)] = e.Path
	}
	note := func(path string, after oplog.Version) error {
		if i, ok := at[path]; ok { // noted before the switch was cut short
			c.record.Files[i].After = after
			return nil
		}
		var before oplog.Version
		// A file renamed only in letter case is not yet there under its new name.
		old, deleted := gone[strings.ToLower(path)]
		if !foldCase || !deleted || old == path {
			var err error
			if before, err = onDisk(r.WorkTree, path); err != nil {
				return err
			}
			if before.ID != "" {
				full := filepath.Join(r.WorkTree, filepath.FromSlash(path))
				if _, _, err := object.WriteFile(r.Path("objects"), full); err != nil {
					return err
				}
			}
		}
		at[path] = len(c.record.Files)
		c.record.Files = append(c.record.Files, oplog.File{Path: path, Before: before, After: after})
		return nil
	}
	for _, e := range s.Delete {
		if err := note(e.Path, oplog.Version{}); err != nil {
			return fmt.Errorf("record this for undo: %w", err)
		}
	}
	for _, e := range s.Write {
		if err := note(e.Path, oplog.Version{Mode: e.Mode, ID: e.ID}); err != nil {
			return fmt.Errorf("record this for undo: %w", err)
		}
	}
	slices.SortFunc(c.record.Files, func(a, b oplog.File) int { return strings.Compare(a.Path, b.Path) })
	return oplog.Write(r, *c.record)
}

// onDisk describes the file at a path of the project. A folder, a link or
// nothing there all count as no file.
func onDisk(top, path string) (oplog.Version, error) {
	full := filepath.Join(top, filepath.FromSlash(path))
	info, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || (err == nil && !info.Mode().IsRegular()) {
		return oplog.Version{}, nil
	}
	if err != nil {
		return oplog.Version{}, err
	}
	id, _, err := object.HashFile(full)
	return oplog.Version{Mode: worktree.FileMode(info.Mode()), ID: id}, err
}

// commandLine shows a command as it could be typed again, on one line.
func commandLine(name string, args []string) string {
	parts := []string{name}
	for _, arg := range args {
		plain := arg != "" && utf8.ValidString(arg) && !strings.ContainsFunc(arg, func(r rune) bool {
			return unicode.IsSpace(r) || !unicode.IsPrint(r) || r == '"' || r == '\\'
		})
		if !plain {
			arg = strconv.Quote(arg)
		}
		parts = append(parts, arg)
	}
	return strings.Join(parts, " ")
}

func runUndo(c *cli, args []string) error {
	const usage = "usage: grove undo [--list]"
	if len(args) == 1 && args[0] == "--list" {
		return listRecords(c)
	}
	if len(args) != 0 {
		return errors.New(usage)
	}
	return replay(c, "undo")
}

func runRedo(c *cli, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: grove redo")
	}
	return replay(c, "redo")
}

// listRecords shows what can be undone or redone, newest first.
func listRecords(c *cli) error {
	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	numbers, err := oplog.Numbers(r)
	if err != nil {
		return err
	}
	for _, n := range slices.Backward(numbers) {
		rec, err := oplog.Read(r, n)
		if err != nil {
			return err
		}
		note := map[oplog.Status]string{oplog.Undone: " (undone)", oplog.Open: " (unfinished)"}[rec.Status]
		if rec.Status != oplog.Spent {
			fmt.Fprintf(c.stdout, "%s  %s%s\n", time.Unix(rec.Time, 0).Format("2006-01-02 15:04:05"), rec.Command, note)
		}
	}
	return nil
}

// replay undoes or redoes one command.
func replay(c *cli, verb string) error {
	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	unlock, err := r.Lock()
	if err != nil {
		return err
	}
	defer unlock()

	pending, err := refs.PendingSwitch(r)
	if err != nil {
		return err
	}
	began, number, resume := refs.Replay(pending)
	if resume && began != verb {
		return fmt.Errorf("%s was cut short; run grove %s to finish it", aReplay(began), began)
	}
	var rec oplog.Record
	if resume {
		rec, err = oplog.Read(r, number)
	} else {
		rec, err = nextRecord(r, verb)
	}
	if err != nil {
		return err
	}

	from, to, done := rec.After, rec.Before, oplog.Undone
	if verb == "redo" {
		from, to, done = rec.Before, rec.After, oplog.Done
	}
	if rec.Status == done { // cut short after everything but the last step
		return refs.EndSwitch(r)
	}
	if err := takeBack(r, rec, verb, from, to, resume); err != nil {
		return err
	}
	rec.Status = done
	if err := oplog.Write(r, rec); err != nil {
		return err
	}
	if err := refs.EndSwitch(r); err != nil {
		return err
	}
	past := map[string]string{"undo": "Undid", "redo": "Redid"}[verb]
	fmt.Fprintf(c.stdout, "%s: grove %s\n", past, rec.Command)
	if verb == "undo" { // once redo is gone, the ID is the way back
		for _, name := range slices.Sorted(maps.Keys(from.Branches)) {
			id, back := from.Branches[name], to.Branches[name]
			if id != back && id != oplog.Unreadable && back != oplog.Unreadable {
				fmt.Fprintf(c.stdout, "branch %s was at %s\n", name, id)
			}
		}
		if from.ID != "" && from.ID != to.ID {
			fmt.Fprintf(c.stdout, "HEAD was at %s\n", from.ID)
		}
	}
	return nil
}

// nextRecord finds what an undo or redo would act on: the newest command still
// done, or the oldest of those undone since it.
func nextRecord(r *repo.Repo, verb string) (oplog.Record, error) {
	var none, redo oplog.Record
	s, err := readState(r)
	if err != nil {
		return none, err
	}
	if s.pending != "" {
		if refs.IsAbort(s.pending) {
			return none, errors.New("a merge abort was cut short; run grove merge --abort to finish it")
		}
		return none, fmt.Errorf("a switch is unfinished; %s", howToFinish(s.head))
	}
	numbers, err := oplog.Numbers(r)
	if err != nil {
		return none, err
	}
	for i := len(numbers) - 1; i >= 0; i-- {
		rec, err := oplog.Read(r, numbers[i])
		if err != nil {
			return none, err
		}
		if rec.Status == oplog.Open { // its command was killed
			if err := closeRecord(r, rec, nil, ""); err != nil {
				return none, err
			}
			if rec, err = oplog.Read(r, numbers[i]); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return none, err
			}
		}
		switch {
		case rec.Status == oplog.Undone:
			redo = rec
		case rec.Status == oplog.Done && verb == "undo":
			return rec, nil
		case rec.Status == oplog.Done:
			i = 0 // nothing below it can be redone
		}
	}
	if verb == "undo" || redo.N == 0 {
		return none, fmt.Errorf("nothing to %s", verb)
	}
	return redo, nil
}

// takeBack takes what a command changed from one side of its record to the other.
// It first makes sure that nothing changed since would be lost, and touches
// nothing if something would.
func takeBack(r *repo.Repo, rec oplog.Record, verb string, from, to oplog.State, resume bool) (err error) {
	// An interrupted run may have left any item on either side.
	ok := func(now, was, will any) bool {
		return reflect.DeepEqual(now, was) || resume && reflect.DeepEqual(now, will)
	}
	var changed []string // what stands in the way
	now, err := captureState(r)
	if err != nil {
		return err
	}
	moved := from.Branch != to.Branch || from.ID != to.ID
	if moved && !ok([2]string{now.Branch, now.ID}, [2]string{from.Branch, from.ID}, [2]string{to.Branch, to.ID}) {
		changed = append(changed, "HEAD")
	}
	var branches []string // those the command changed
	names := slices.Concat(slices.Collect(maps.Keys(from.Branches)), slices.Collect(maps.Keys(to.Branches)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		a, b := from.Branches[name], to.Branches[name]
		if a == b || a == oplog.Unreadable || b == oplog.Unreadable {
			continue
		}
		branches = append(branches, name)
		if !ok(now.Branches[name], from.Branches[name], to.Branches[name]) {
			changed = append(changed, "branch "+name)
		}
	}
	if !reflect.DeepEqual(from.Merge, to.Merge) && !ok(now.Merge, from.Merge, to.Merge) {
		changed = append(changed, "the merge in progress")
	}
	conflicts := !slices.Equal(from.Conflicts, to.Conflicts)
	if conflicts && !ok(now.Conflicts, from.Conflicts, to.Conflicts) {
		changed = append(changed, "the list of conflicts")
	}

	// The staging list is compared and changed file by file.
	var lists [3]map[string]index.Entry
	for i, id := range []string{now.Index, from.Index, to.Index} {
		if lists[i], err = storedList(r, id); err != nil {
			return err
		}
	}
	listNow, listFrom, listTo := lists[0], lists[1], lists[2]
	var staged []string // paths whose entry the command changed
	paths := slices.Concat(slices.Collect(maps.Keys(listFrom)), slices.Collect(maps.Keys(listTo)))
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		if listFrom[path] == listTo[path] {
			continue
		}
		staged = append(staged, path)
		if !ok(listNow[path], listFrom[path], listTo[path]) {
			changed = append(changed, "what is staged for "+quotePath(path, false))
		}
	}

	foldCase := worktree.FoldsCase(r.GroveDir)
	name := func(path string) string {
		if foldCase {
			return strings.ToLower(path)
		}
		return path
	}
	var had, will []index.Entry // the files as they are and as they will be
	// By name: where letter case is ignored, two spellings are one file, which
	// holds whatever either of them should.
	holds, takes := map[string]oplog.Version{}, map[string]oplog.Version{}
	for _, f := range rec.Files {
		a, b := f.After, f.Before
		if verb == "redo" {
			a, b = f.Before, f.After
		}
		if a.ID != "" {
			had = append(had, index.Entry{Mode: a.Mode, ID: a.ID, Path: f.Path})
			holds[name(f.Path)] = a
		}
		if b.ID != "" {
			will = append(will, index.Entry{Mode: b.Mode, ID: b.ID, Path: f.Path})
			takes[name(f.Path)] = b
		}
	}
	seen := map[string]bool{}
	for _, f := range rec.Files {
		key := name(f.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		a, b := holds[key], takes[key]
		disk, err := onDisk(r.WorkTree, f.Path)
		if err != nil {
			return err
		}
		if runtime.GOOS == "windows" { // which cannot tell what is executable
			if disk.ID != "" {
				disk.Mode, a.Mode, b.Mode = "", "", ""
			}
		}
		// A file missing from a run cut short holds nothing that could be lost.
		if !(resume && disk.ID == "") && !ok(disk, a, b) {
			changed = append(changed, quotePath(f.Path, false))
		}
	}
	if len(changed) > 0 {
		list := strings.Join(changed, ", ")
		if resume { // nothing else gets past an unfinished run, so say how to
			return fmt.Errorf("cannot finish grove %s: changed since it was cut short: %s\n"+
				"move these aside, run grove %s again, then put your changes back", verb, list, verb)
		}
		return fmt.Errorf("cannot %s grove %s: changed since: %s (nothing was touched)", verb, rec.Command, list)
	}

	s, err := worktree.PlanSwitch(had, will, foldCase)
	if err != nil {
		return err
	}
	known := had
	if resume {
		known = slices.Concat(had, will)
	}
	if err := s.Check(r.WorkTree, r.Path("objects"), known, foldCase); err != nil {
		return err
	}
	// Validate target commits, their trees, and staged blobs before moving any
	// refs or writing files so undo/redo cannot leave HEAD or branches broken.
	if err := validateTargetState(r, to, branches, moved, listTo, staged); err != nil {
		return fmt.Errorf("cannot %s grove %s: %w", verb, rec.Command, err)
	}
	// Read while HEAD is still where it was: without a list of its own, the
	// staging list is HEAD's commit.
	entries, err := loadIndex(r)
	if err != nil {
		return err
	}

	if err := refs.BeginReplay(r, verb, rec.N); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("%w\nrun grove %s again to finish", err, verb)
		}
	}()
	written, err := s.Apply(r.WorkTree, r.Path("objects"), r.Path("checkout-tmp"))
	if err != nil {
		return err
	}
	// Branches first, so that HEAD always has its branch to name; then HEAD, so
	// that the branch it leaves can go.
	for _, name := range branches {
		if id := to.Branches[name]; id != "" {
			if err := refs.UpdateHead(r, refs.Head{Branch: name}, id); err != nil {
				return err
			}
		}
	}
	if moved {
		if err := refs.SetHead(r, refs.Head{Branch: to.Branch, ID: to.ID}); err != nil {
			return err
		}
	}
	for _, name := range branches {
		if to.Branches[name] == "" {
			if err := refs.DeleteBranch(r, name); err != nil {
				return err
			}
		}
	}

	list := make(map[string]index.Entry, len(entries))
	for _, e := range entries {
		list[e.Path] = e
	}
	for _, path := range staged {
		if e, ok := listTo[path]; ok {
			list[path] = e
		} else {
			delete(list, path)
		}
	}
	// What was just written need not be read again to compare it.
	for _, e := range written {
		if k, ok := list[e.Path]; ok && k.ID == e.ID && k.Mode == e.Mode {
			list[e.Path] = e
		}
	}
	if err := index.Write(r.Path(index.FileName), slices.Collect(maps.Values(list))); err != nil {
		return err
	}

	switch {
	case reflect.DeepEqual(from.Merge, to.Merge):
	case to.Merge == nil:
		return refs.EndMerge(r)
	default:
		if err := refs.BeginMerge(r, *to.Merge); err != nil {
			return err
		}
		conflicts = true
	}
	if conflicts {
		return refs.WriteConflicts(r, to.Conflicts)
	}
	return nil
}

// emptyList is the ID a record gives a staging list with nothing in it.
func emptyList() (string, error) {
	return object.Hash(object.TypeBlob, index.Encode(nil))
}

// validateTargetState ensures every commit, tree, and staged blob that a
// replay will point HEAD, branches, merge state, or the staging list at is
// intact and readable before anything is modified.
func validateTargetState(r *repo.Repo, to oplog.State, branches []string, moved bool, listTo map[string]index.Entry, staged []string) error {
	commitIDs := make(map[string]bool)
	addCommit := func(id string) {
		if id != "" && id != oplog.Unreadable {
			commitIDs[id] = true
		}
	}
	for _, name := range branches {
		addCommit(to.Branches[name])
	}
	if moved {
		if to.Branch == "" {
			addCommit(to.ID)
		} else {
			addCommit(to.Branches[to.Branch])
		}
	}
	if to.Merge != nil {
		addCommit(to.Merge.Ours)
		addCommit(to.Merge.Theirs)
	}
	objectsDir := r.Path("objects")
	for _, id := range slices.Sorted(maps.Keys(commitIDs)) {
		c, err := readCommit(r, id)
		if err != nil {
			return fmt.Errorf("target commit %s: %w", id, err)
		}
		if _, err := index.ReadTree(objectsDir, c.Tree); err != nil {
			return fmt.Errorf("target commit %s tree: %w", id, err)
		}
	}
	var toCheck []index.Entry
	for _, path := range staged {
		if e, ok := listTo[path]; ok {
			toCheck = append(toCheck, e)
		}
	}
	return object.Each(len(toCheck), func(i int) error {
		e := toCheck[i]
		typ, _, err := object.Stat(objectsDir, e.ID)
		if err == nil && typ != object.TypeBlob {
			err = fmt.Errorf("object %s is a %s, not a blob", e.ID, typ)
		}
		if err != nil {
			return fmt.Errorf("staged file %s: %w", e.Path, err)
		}
		return nil
	})
}

// storedList reads a staging list that a record kept, by path.
func storedList(r *repo.Repo, id string) (map[string]index.Entry, error) {
	if empty, err := emptyList(); err != nil || id == empty {
		return nil, err
	}
	obj, err := object.Read(r.Path("objects"), id)
	if err != nil {
		return nil, fmt.Errorf("read the recorded staging list: %w", err)
	}
	entries, err := index.Decode(obj.Data)
	if err != nil {
		return nil, fmt.Errorf("damaged recorded staging list %s: %w", id, err)
	}
	list := make(map[string]index.Entry, len(entries))
	for _, e := range entries {
		list[e.Path] = e
	}
	return list, nil
}
