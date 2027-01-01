package merge

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
)

// Conflict is a path the merge could not settle. Code says how, as Git's status
// does: "UU" both changed it, "AA" both added it, "DU" we deleted it and they
// changed it, "UD" the other way round. Why says what clashed in a JSON file;
// it is not recorded with the merge.
type Conflict struct{ Path, Code, Why string }

// Result is what a merge of two commits' files comes to.
type Result struct {
	Folder    []index.Entry // what the folder should hold
	Staged    []index.Entry // the same, but our version where the folder has markers
	Conflicts []Conflict    // in path order
}

// Blobs is where a merge reads file contents and puts the ones it combines: the
// object store in Dir. With Held not nil they are kept there instead, by ID, and
// nothing is written.
type Blobs struct {
	Dir  string
	Held map[string][]byte
}

func (b Blobs) read(id string) (object.Object, error) {
	if data, ok := b.Held[id]; ok {
		return object.Object{ID: id, Type: object.TypeBlob, Data: data}, nil
	}
	return object.Read(b.Dir, id)
}

func (b Blobs) write(data []byte) (string, error) {
	if b.Held == nil {
		return object.Write(b.Dir, object.TypeBlob, data)
	}
	id, err := object.Hash(object.TypeBlob, data)
	if err == nil {
		b.Held[id] = data
	}
	return id, err
}

// Files merges the files of ours and theirs, given those of their common
// ancestor. The contents it combines go into blobs. It changes nothing else, and
// the same commits always give the same result.
func Files(blobs Blobs, base, ours, theirs []index.Entry, labels Labels) (Result, error) {
	return mergeFiles(blobs, base, ours, theirs, labels, true)
}

func mergeFiles(blobs Blobs, base, ours, theirs []index.Entry, labels Labels, checkTree bool) (Result, error) {
	byPath := func(entries []index.Entry) map[string]index.Entry {
		m := make(map[string]index.Entry, len(entries))
		for _, e := range entries {
			m[e.Path] = e
		}
		return m
	}
	b, o, t := byPath(base), byPath(ours), byPath(theirs)
	all := maps.Clone(o)
	maps.Copy(all, t)
	paths := slices.Sorted(maps.Keys(all))

	type job struct {
		path             string
		inBase           bool
		was, mine, other index.Entry
		code             string
		merged, inFolder index.Entry
		clashed          bool
		why              string
		writtenID        string
		writtenData      []byte
		hasWritten       bool
		resIdx           int // index into res.Folder / res.Staged
		conflictIdx      int // -1 if not yet added
	}

	var res Result
	var jobs []job
	same := func(x index.Entry, hasX bool, y index.Entry, hasY bool) bool {
		return hasX == hasY && x.ID == y.ID && x.Mode == y.Mode
	}
	for _, path := range paths {
		was, inBase := b[path]
		mine, inOurs := o[path]
		other, inTheirs := t[path]
		switch {
		case same(mine, inOurs, other, inTheirs), same(was, inBase, other, inTheirs):
			if inOurs {
				res.Folder = append(res.Folder, mine)
				res.Staged = append(res.Staged, mine)
			}
		case same(was, inBase, mine, inOurs):
			if inTheirs {
				res.Folder = append(res.Folder, other)
				res.Staged = append(res.Staged, other)
			}
		case !inOurs: // changed on their side, deleted on ours: keep the file
			res.Folder = append(res.Folder, other)
			res.Staged = append(res.Staged, other)
			res.Conflicts = append(res.Conflicts, Conflict{path, "DU", ""})
		case !inTheirs:
			res.Folder = append(res.Folder, mine)
			res.Staged = append(res.Staged, mine)
			res.Conflicts = append(res.Conflicts, Conflict{path, "UD", ""})
		default:
			code := "UU"
			if !inBase {
				code = "AA"
			}
			merged, clashed := mine, false
			switch {
			case mine.Mode == other.Mode, inBase && was.Mode == other.Mode:
			case inBase && was.Mode == mine.Mode:
				merged.Mode = other.Mode
			default:
				clashed = true // added twice, run by one and not the other
			}
			inFolder := merged
			switch {
			case mine.ID == other.ID, inBase && was.ID == other.ID:
				res.Folder = append(res.Folder, inFolder)
				res.Staged = append(res.Staged, merged)
				if clashed {
					res.Conflicts = append(res.Conflicts, Conflict{path, code, ""})
				}
			case inBase && was.ID == mine.ID:
				merged.ID, inFolder.ID = other.ID, other.ID
				res.Folder = append(res.Folder, inFolder)
				res.Staged = append(res.Staged, merged)
				if clashed {
					res.Conflicts = append(res.Conflicts, Conflict{path, code, ""})
				}
			default:
				idx := len(res.Folder)
				res.Folder = append(res.Folder, inFolder)
				res.Staged = append(res.Staged, merged)
				jobs = append(jobs, job{
					path:     path,
					inBase:   inBase,
					was:      was,
					mine:     mine,
					other:    other,
					code:     code,
					merged:   merged,
					inFolder: inFolder,
					clashed:  clashed,
					resIdx:   idx,
				})
			}
		}
	}

	// Content merges of distinct files are independent, so run them concurrently
	// with bounded parallelism. Writes to blobs.Held happen serially afterwards.
	err := object.Each(len(jobs), func(i int) error {
		j := &jobs[i]
		var versions [3][]byte
		for vi, e := range []index.Entry{j.was, j.mine, j.other} {
			if e.ID == "" {
				continue // added on both sides: there is no older version
			}
			obj, err := blobs.read(e.ID)
			if err == nil && obj.Type != object.TypeBlob {
				err = fmt.Errorf("object %s is a %s, not a blob", e.ID, obj.Type)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", j.path, err)
			}
			versions[vi] = obj.Data
		}
		// A binary file cannot be combined or marked: ours stays.
		if slices.ContainsFunc(versions[:], binary) {
			j.clashed = true
			return nil
		}
		var data []byte
		var unsettled bool
		if j.inBase && strings.HasSuffix(strings.ToLower(j.path), ".json") {
			if byKey, clash, ok := JSON(versions[0], versions[1], versions[2]); ok {
				if clash == "" {
					data, unsettled = byKey, false
				} else {
					data, unsettled = Lines(versions[0], versions[1], versions[2], labels)
					if !unsettled { // no lines to mark: ours stays as it is
						data, unsettled, j.why = versions[1], true, clash
					}
				}
			} else {
				data, unsettled = Lines(versions[0], versions[1], versions[2], labels)
			}
		} else {
			data, unsettled = Lines(versions[0], versions[1], versions[2], labels)
		}
		var id string
		var err error
		if blobs.Held == nil {
			id, err = object.Write(blobs.Dir, object.TypeBlob, data)
		} else {
			id, err = object.Hash(object.TypeBlob, data)
			j.writtenData = data
			j.hasWritten = true
		}
		if err != nil {
			return fmt.Errorf("%s: %w", j.path, err)
		}
		j.writtenID = id
		j.inFolder.ID = id
		if unsettled {
			j.clashed = true
		} else {
			j.merged.ID = id
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}

	if len(jobs) > 0 {
		for _, j := range jobs {
			if j.hasWritten {
				blobs.Held[j.writtenID] = j.writtenData
			}
			res.Folder[j.resIdx] = j.inFolder
			res.Staged[j.resIdx] = j.merged
			if j.clashed {
				res.Conflicts = append(res.Conflicts, Conflict{j.path, j.code, j.why})
			}
		}
		slices.SortFunc(res.Conflicts, func(a, b Conflict) int { return strings.Compare(a.Path, b.Path) })
	}

	if checkTree {
		return res, fileAndFolder(res)
	}
	return res, nil
}

// binary says, as Git does, that a file with a zero byte near its start is not
// text.
func binary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}

// fileAndFolder refuses a result in which one side has a file where the other
// has a folder: it could not be written without moving one of them elsewhere.
func fileAndFolder(res Result) error {
	files := make(map[string]bool, len(res.Folder))
	for _, e := range res.Folder {
		files[e.Path] = true
	}
	for _, e := range res.Folder {
		for i := range len(e.Path) {
			if e.Path[i] == '/' && files[e.Path[:i]] {
				return fmt.Errorf("cannot merge: %q is a file on one side and a folder on the other", e.Path[:i])
			}
		}
	}
	return nil
}
