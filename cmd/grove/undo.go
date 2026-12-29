package main

import (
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
	numbers, err := oplog.Numbers(r)
	if err != nil {
		return nil, err
	}
	pending, err := refs.PendingSwitch(r)
	if err != nil {
		return nil, err
	}
	next := 1
	if len(numbers) > 0 {
		last, err := oplog.Read(r, numbers[len(numbers)-1])
		if err != nil {
			return nil, err
		}
		next = last.N + 1
		if last.Status == oplog.Open {
			if pending != "" { // this command finishes or undoes that one
				c.record = &last
				return c.finishRecord(r), nil
			}
			if err := closeRecord(r, last); err != nil { // that one was killed
				return nil, err
			}
		}
	}
	if pending != "" {
		return nothing, nil // cut short with no record, so where it began is not known
	}
	before, err := captureState(r)
	if err != nil {
		return nil, fmt.Errorf("record this for undo: %w", err)
	}
	rec := &oplog.Record{N: next, Status: oplog.Open, Command: commandLine(name, args), Time: time.Now().Unix(), Before: before}
	if err := oplog.Write(r, *rec); err != nil {
		return nil, err
	}
	c.record = rec
	return c.finishRecord(r), nil
}

func (c *cli) finishRecord(r *repo.Repo) func() {
	return func() {
		rec := c.record
		c.record = nil
		if rec == nil {
			return
		}
		// A switch cut short is closed by whatever finishes it.
		pending, err := refs.PendingSwitch(r)
		if err == nil && pending == "" {
			err = closeRecord(r, *rec)
		}
		if err != nil {
			fmt.Fprintf(c.stderr, "warning: %v\n", err)
		}
	}
}

// closeRecord adds where things stand now to an open record, or drops it if
// nothing changed. A change ends the chance to redo what was undone before it.
func closeRecord(r *repo.Repo, rec oplog.Record) error {
	after, err := captureState(r)
	if err != nil {
		return fmt.Errorf("record this for undo: %w", err)
	}
	rec.Files = slices.DeleteFunc(rec.Files, func(f oplog.File) bool { return f.Before == f.After })
	if len(rec.Files) == 0 && reflect.DeepEqual(rec.Before, after) {
		return oplog.Remove(r, rec.N)
	}
	for n := rec.N - 1; n > 0; n-- {
		older, err := oplog.Read(r, n)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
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
func captureState(r *repo.Repo) (s oplog.State, err error) {
	head, err := refs.ReadHead(r)
	if err != nil {
		return s, err
	}
	if s.Branch = head.Branch; s.Branch == "" {
		s.ID = head.ID
	}
	names, err := refs.ListBranches(r)
	if err != nil {
		return s, err
	}
	s.Branches = make(map[string]string, len(names))
	for _, name := range names {
		if s.Branches[name], err = refs.ReadBranch(r, name); err != nil {
			return s, err
		}
	}
	entries, err := loadIndex(r)
	if err != nil {
		return s, err
	}
	// An empty list needs no object, so a command that fails leaves none.
	if len(entries) == 0 {
		s.Index, err = emptyList()
	} else {
		s.Index, err = object.Write(r.Path("objects"), object.TypeBlob, index.Encode(entries))
	}
	if err != nil {
		return s, err
	}
	merge, merging, err := refs.ReadMerge(r)
	if err != nil || !merging {
		return s, err
	}
	s.Merge = &merge
	s.Conflicts, err = refs.ReadConflicts(r)
	return s, err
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
	note := func(path string, after oplog.Version) error {
		if i, ok := at[path]; ok { // noted before the switch was cut short
			c.record.Files[i].After = after
			return nil
		}
		var before oplog.Version
		// A file renamed only in letter case is not yet there under its new name.
		renamed := foldCase && slices.ContainsFunc(s.Delete, func(e index.Entry) bool {
			return e.Path != path && strings.EqualFold(e.Path, path)
		})
		if !renamed {
			var data []byte
			var err error
			if before, data, err = onDisk(r.WorkTree, path); err != nil {
				return err
			}
			if before.ID != "" {
				if _, err := object.Write(r.Path("objects"), object.TypeBlob, data); err != nil {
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
func onDisk(top, path string) (oplog.Version, []byte, error) {
	full := filepath.Join(top, filepath.FromSlash(path))
	info, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || (err == nil && !info.Mode().IsRegular()) {
		return oplog.Version{}, nil, nil
	}
	if err != nil {
		return oplog.Version{}, nil, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return oplog.Version{}, nil, err
	}
	id, err := object.Hash(object.TypeBlob, data)
	return oplog.Version{Mode: worktree.FileMode(info.Mode()), ID: id}, data, err
}

// commandLine shows a command as it could be typed again, on one line.
func commandLine(name string, args []string) string {
	parts := []string{name}
	for _, arg := range args {
		plain := arg != "" && !strings.ContainsFunc(arg, func(r rune) bool {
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
			if err := closeRecord(r, rec); err != nil {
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
func takeBack(r *repo.Repo, rec oplog.Record, verb string, from, to oplog.State, resume bool) error {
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
		if from.Branches[name] == to.Branches[name] {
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
	spellings := make(map[string]int) // of each file, in any letter case
	for _, f := range rec.Files {
		spellings[strings.ToLower(f.Path)]++
	}
	var had, will []index.Entry // the files as they are and as they will be
	for _, f := range rec.Files {
		a, b := f.After, f.Before
		if verb == "redo" {
			a, b = f.Before, f.After
		}
		if a.ID != "" {
			had = append(had, index.Entry{Mode: a.Mode, ID: a.ID, Path: f.Path})
		}
		if b.ID != "" {
			will = append(will, index.Entry{Mode: b.Mode, ID: b.ID, Path: f.Path})
		}
		disk, _, err := onDisk(r.WorkTree, f.Path)
		if err != nil {
			return err
		}
		// After a rename in letter case only, this name may open the file under
		// its other one. It is here only if the disk spells it this way.
		if foldCase && disk.ID != "" && spellings[strings.ToLower(f.Path)] > 1 {
			spelled, _, err := worktree.Locate(r.WorkTree, filepath.Join(r.WorkTree, filepath.FromSlash(f.Path)))
			if err != nil {
				return err
			}
			if spelled != f.Path {
				disk = oplog.Version{}
			}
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
		return fmt.Errorf("cannot %s grove %s: changed since: %s (nothing was touched)", verb, rec.Command, strings.Join(changed, ", "))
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
	// Read while HEAD is still where it was: without a list of its own, the
	// staging list is HEAD's commit.
	entries, err := loadIndex(r)
	if err != nil {
		return err
	}

	if err := refs.BeginReplay(r, verb, rec.N); err != nil {
		return err
	}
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
