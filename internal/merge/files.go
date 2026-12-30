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

	var res Result
	keep := func(folder, staged index.Entry) {
		res.Folder, res.Staged = append(res.Folder, folder), append(res.Staged, staged)
	}
	conflict := func(path, code, why string) {
		res.Conflicts = append(res.Conflicts, Conflict{path, code, why})
	}
	for _, path := range slices.Sorted(maps.Keys(all)) {
		was, inBase := b[path]
		mine, inOurs := o[path]
		other, inTheirs := t[path]
		same := func(x index.Entry, hasX bool, y index.Entry, hasY bool) bool {
			return hasX == hasY && x.ID == y.ID && x.Mode == y.Mode
		}
		switch {
		case same(mine, inOurs, other, inTheirs), same(was, inBase, other, inTheirs):
			if inOurs {
				keep(mine, mine)
			}
		case same(was, inBase, mine, inOurs):
			if inTheirs {
				keep(other, other)
			}
		case !inOurs: // changed on their side, deleted on ours: keep the file
			keep(other, other)
			conflict(path, "DU", "")
		case !inTheirs:
			keep(mine, mine)
			conflict(path, "UD", "")
		default:
			code := "UU"
			if !inBase {
				code = "AA"
			}
			merged, clashed, why := mine, false, ""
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
			case inBase && was.ID == mine.ID:
				merged.ID, inFolder.ID = other.ID, other.ID
			default:
				var versions [3][]byte
				for i, e := range []index.Entry{was, mine, other} {
					if e.ID == "" {
						continue // added on both sides: there is no older version
					}
					obj, err := blobs.read(e.ID)
					if err == nil && obj.Type != object.TypeBlob {
						err = fmt.Errorf("object %s is a %s, not a blob", e.ID, obj.Type)
					}
					if err != nil {
						return Result{}, fmt.Errorf("%s: %w", path, err)
					}
					versions[i] = obj.Data
				}
				// A binary file cannot be combined or marked: ours stays.
				if slices.ContainsFunc(versions[:], binary) {
					clashed = true
					break
				}
				data, unsettled := Lines(versions[0], versions[1], versions[2], labels)
				if inBase && strings.HasSuffix(strings.ToLower(path), ".json") {
					if byKey, clash, ok := JSON(versions[0], versions[1], versions[2]); ok {
						switch {
						case clash == "":
							data, unsettled = byKey, false
						case !unsettled: // no lines to mark: ours stays as it is
							data, unsettled, why = versions[1], true, clash
						}
					}
				}
				id, err := blobs.write(data)
				if err != nil {
					return Result{}, fmt.Errorf("%s: %w", path, err)
				}
				inFolder.ID = id
				if unsettled {
					clashed = true
				} else {
					merged.ID = id
				}
			}
			keep(inFolder, merged)
			if clashed {
				conflict(path, code, why)
			}
		}
	}
	return res, fileAndFolder(res)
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
