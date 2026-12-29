// Package oplog keeps the records that grove undo and redo work from: one file
// for each command that changed something, in .grove/undo, numbered in order.
//
// A file is a version line followed by lines such as these, with names and
// paths quoted as Go strings:
//
//	status done
//	command "commit -m \"first\""
//	time 1700000000
//	before head "main" -
//	before branch "main" <commit ID, or ? if its file could not be read>
//	before index <tree ID>
//	before merge <theirs> <ours> "name" "message"
//	before conflict UU "path"
//	after ...
//	file <mode> <blob ID> <mode> <blob ID> "path"
//
// A record holds the state before and after its command: HEAD, the branches,
// the staging list and any merge. Of the folder it holds only the files the
// command wrote or deleted, with "- -" where there was no file.
package oplog

import (
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

const (
	dirName = "undo"
	header  = "grove-undo 1"
)

// Status says what a record can still be used for.
type Status string

const (
	Open   Status = "open"   // the command has not finished
	Done   Status = "done"   // it can be undone
	Undone Status = "undone" // it can be redone
	Spent  Status = "spent"  // it was undone, and then something else happened
)

// Unreadable stands in State.Branches for a branch file that could not be read,
// so that it is not taken for a branch that is not there.
const Unreadable = "?"

// Version is one side of a file's change. The zero value means no file.
type Version struct{ Mode, ID string }

// File is a file of the folder that a command wrote or deleted.
type File struct {
	Path          string
	Before, After Version
}

// State is everything but the folder that a command can change.
type State struct {
	Branch    string            // the branch HEAD names, or ""
	ID        string            // the commit of a detached HEAD, or ""
	Branches  map[string]string // name to commit ID
	Index     string            // the tree of the staging list
	Merge     *refs.Merge       // a merge in progress, or nil
	Conflicts []merge.Conflict
}

// Record is one command.
type Record struct {
	N             int
	Status        Status
	Command       string
	Time          int64
	Before, After State
	Files         []File // in path order
}

// Numbers returns the numbers of the records, lowest first.
func Numbers(r *repo.Repo) ([]int, error) {
	if err := checkDir(r); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(r.Path(dirName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list undo records: %w", err)
	}
	var numbers []int
	for _, e := range entries {
		// Anything else is a temporary file left behind by a crash.
		if n, err := strconv.Atoi(e.Name()); err == nil && n > 0 && strconv.Itoa(n) == e.Name() {
			numbers = append(numbers, n)
		}
	}
	slices.Sort(numbers)
	return numbers, nil
}

// Read loads record n.
func Read(r *repo.Repo, n int) (Record, error) {
	if err := checkDir(r); err != nil {
		return Record{}, err
	}
	path := r.Path(dirName, strconv.Itoa(n))
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	var data []byte
	if err == nil {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return Record{}, fmt.Errorf("read undo record %d: %w", n, err)
	}
	rec, err := parse(string(data))
	if err != nil {
		return Record{}, fmt.Errorf("damaged undo record %s: %w", path, err)
	}
	rec.N = n
	return rec, nil
}

// Write stores a record, whole or not at all. The caller holds the repository
// lock.
func Write(r *repo.Repo, rec Record) error {
	if err := checkDir(r); err != nil {
		return err
	}
	dir := r.Path(dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("write undo record: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("write undo record: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // nothing to remove once renamed

	_, err = tmp.Write(format(rec))
	if err == nil {
		err = tmp.Sync()
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return fmt.Errorf("write undo record: %w", err)
	}
	if err := repo.Rename(tmp.Name(), r.Path(dirName, strconv.Itoa(rec.N))); err != nil {
		return fmt.Errorf("write undo record: %w", err)
	}
	return nil
}

// Remove deletes record n.
func Remove(r *repo.Repo, n int) error {
	if err := checkDir(r); err != nil {
		return err
	}
	return os.Remove(r.Path(dirName, strconv.Itoa(n)))
}

// checkDir refuses a link where the records' folder should be.
func checkDir(r *repo.Repo) error {
	info, err := os.Lstat(r.Path(dirName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil && !info.IsDir() {
		err = errors.New("not a folder")
	}
	if err != nil {
		return fmt.Errorf("refusing to use %s: %w", r.Path(dirName), err)
	}
	return nil
}

func format(rec Record) []byte {
	out := fmt.Appendf(nil, "%s\nstatus %s\ncommand %q\ntime %d\n", header, rec.Status, rec.Command, rec.Time)
	states := []struct {
		side string
		s    State
	}{{"before", rec.Before}, {"after", rec.After}}
	if rec.Status == Open {
		states = states[:1]
	}
	for _, st := range states {
		s := st.s
		out = fmt.Appendf(out, "%s head %q %s\n", st.side, s.Branch, orDash(s.ID))
		for _, name := range slices.Sorted(maps.Keys(s.Branches)) {
			out = fmt.Appendf(out, "%s branch %q %s\n", st.side, name, s.Branches[name])
		}
		out = fmt.Appendf(out, "%s index %s\n", st.side, s.Index)
		if m := s.Merge; m != nil {
			out = fmt.Appendf(out, "%s merge %s %s %q %q\n", st.side, m.Theirs, m.Ours, m.Name, m.Message)
		}
		for _, k := range s.Conflicts {
			out = fmt.Appendf(out, "%s conflict %s %q\n", st.side, k.Code, k.Path)
		}
	}
	for _, f := range rec.Files {
		out = fmt.Appendf(out, "file %s %s %s %s %q\n",
			orDash(f.Before.Mode), orDash(f.Before.ID), orDash(f.After.Mode), orDash(f.After.ID), f.Path)
	}
	// Says that nothing is missing from the end.
	return append(out, "end\n"...)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func parse(data string) (Record, error) {
	var rec Record
	lines := strings.Split(data, "\n")
	if lines[0] != header {
		return rec, fmt.Errorf("unsupported version line %q", lines[0])
	}
	if len(lines) < 3 || lines[len(lines)-2] != "end" || lines[len(lines)-1] != "" {
		return rec, errors.New("the file is cut off")
	}
	indexes := 0
	for _, line := range lines[1 : len(lines)-2] {
		f, err := fields(line)
		if err != nil {
			return rec, err
		}
		bad := fmt.Errorf("unexpected line %q", line)
		if len(f) < 2 {
			return rec, bad
		}
		switch f[0] {
		case "status":
			switch rec.Status = Status(f[1]); rec.Status {
			case Open, Done, Undone, Spent:
			default:
				return rec, bad
			}
		case "command":
			// Printed as it is, so nothing in it may drive a terminal.
			rec.Command = f[1]
			control := func(r rune) bool { return !unicode.IsPrint(r) }
			if !utf8.ValidString(rec.Command) || strings.ContainsFunc(rec.Command, control) {
				return rec, bad
			}
		case "time":
			if rec.Time, err = strconv.ParseInt(f[1], 10, 64); err != nil {
				return rec, bad
			}
		case "before", "after":
			s := &rec.Before
			if f[0] == "after" {
				s = &rec.After
			}
			if f[1] == "index" {
				indexes++
			}
			if err := s.parse(f[1:]); err != nil {
				return rec, fmt.Errorf("%w in %q", err, line)
			}
		case "file":
			if len(f) != 6 {
				return rec, bad
			}
			before, err1 := version(f[1], f[2])
			after, err2 := version(f[3], f[4])
			if err := errors.Join(err1, err2, checkPath(f[5])); err != nil {
				return rec, fmt.Errorf("%w in %q", err, line)
			}
			rec.Files = append(rec.Files, File{Path: f[5], Before: before, After: after})
		default:
			return rec, bad
		}
	}
	want := 2
	if rec.Status == Open {
		want = 1
	}
	if rec.Status == "" || indexes != want {
		return rec, errors.New("a part of the record is missing")
	}
	return rec, nil
}

// parse reads one line of a state: what it is, then its values.
func (s *State) parse(f []string) error {
	bad := errors.New("unexpected line")
	if s.Branches == nil {
		s.Branches = map[string]string{}
	}
	switch {
	case f[0] == "head" && len(f) == 3:
		s.Branch = f[1]
		if f[2] != "-" {
			s.ID = f[2]
		}
		if (s.Branch == "") == (s.ID == "") {
			return bad
		}
		if s.Branch != "" {
			return refs.ValidateBranchName(s.Branch)
		}
		return checkID(s.ID)
	case f[0] == "branch" && len(f) == 3:
		s.Branches[f[1]] = f[2]
		if f[2] == Unreadable {
			return refs.ValidateBranchName(f[1])
		}
		return errors.Join(refs.ValidateBranchName(f[1]), checkID(f[2]))
	case f[0] == "index" && len(f) == 2:
		s.Index = f[1]
		return checkID(f[1])
	case f[0] == "merge" && len(f) == 5:
		s.Merge = &refs.Merge{Theirs: f[1], Ours: f[2], Name: f[3], Message: f[4]}
		return errors.Join(checkID(f[1]), checkID(f[2]))
	case f[0] == "conflict" && len(f) == 3 && len(f[1]) == 2:
		s.Conflicts = append(s.Conflicts, merge.Conflict{Code: f[1], Path: f[2]})
		return checkPath(f[2])
	}
	return bad
}

// fields splits a line at spaces, reading a quoted part as one value.
func fields(line string) ([]string, error) {
	var out []string
	for line != "" {
		if line[0] == '"' {
			quoted, err := strconv.QuotedPrefix(line)
			if err != nil {
				return nil, fmt.Errorf("bad quoting in %q", line)
			}
			value, err := strconv.Unquote(quoted)
			if err != nil {
				return nil, fmt.Errorf("bad quoting in %q", line)
			}
			out = append(out, value)
			line = strings.TrimPrefix(line[len(quoted):], " ")
			continue
		}
		var value string
		value, line, _ = strings.Cut(line, " ")
		out = append(out, value)
	}
	return out, nil
}

func version(mode, id string) (Version, error) {
	if mode == "-" && id == "-" {
		return Version{}, nil
	}
	if mode != object.ModeFile && mode != object.ModeExec {
		return Version{}, fmt.Errorf("bad file mode %q", mode)
	}
	return Version{mode, id}, checkID(id)
}

func checkID(id string) error {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 40 || id != strings.ToLower(id) {
		return fmt.Errorf("%q is not an object ID", id)
	}
	return nil
}

// checkPath keeps a record from naming anything outside the project, or inside
// a repository folder.
func checkPath(path string) error {
	for _, part := range strings.Split(path, "/") {
		if err := object.ValidateEntryName(part); err != nil {
			return err
		}
	}
	return nil
}
