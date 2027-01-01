package merge

import (
	"slices"
	"strconv"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
)

// BaseName is what conflict markers call the ancestor, given the common
// ancestors found.
func BaseName(found []string) string {
	switch len(found) {
	case 0:
		return "empty tree"
	case 1:
		return found[0][:7]
	}
	return "merged common ancestors"
}

// Ancestor returns the files that a merge of two commits starts from, given
// their best common ancestors as Bases lists them. Several of those are first
// merged with each other, as Git does: starting from any one alone can bring
// back what was since taken out. read and files give a commit and its files.
// The same commits always give the same result.
func Ancestor(blobs Blobs, found []string, read func(id string) (object.Commit, error), files func(id string) ([]index.Entry, error)) ([]index.Entry, error) {
	made := make(map[string]object.Commit) // stand for ancestors merged so far
	commitCache := make(map[string]object.Commit)
	history := func(id string) (object.Commit, error) {
		if c, ok := made[id]; ok {
			return c, nil
		}
		if c, ok := commitCache[id]; ok {
			return c, nil
		}
		c, err := read(id)
		if err == nil {
			commitCache[id] = c
		}
		return c, err
	}
	var combine func(ids []string, depth int) ([]index.Entry, error)
	combine = func(ids []string, depth int) ([]index.Entry, error) {
		if len(ids) == 0 {
			return nil, nil
		}
		// Oldest first.
		ids = slices.Clone(ids)
		slices.Reverse(ids)
		last := ids[0]
		merged, err := files(last)
		if err != nil {
			return nil, err
		}
		for _, id := range ids[1:] {
			below, err := Bases(history, last, id)
			if err != nil {
				return nil, err
			}
			base, err := combine(below, depth+1)
			if err != nil {
				return nil, err
			}
			next, err := files(id)
			if err != nil {
				return nil, err
			}
			// Virtual ancestors are never checked out to disk, so historical
			// file-versus-folder clashes between ancestors must not block a merge.
			res, err := mergeFiles(blobs, base, merged, next, Labels{
				Ours: "Temporary merge branch 1", Base: BaseName(below), Theirs: "Temporary merge branch 2",
				Extra: 2 * depth, // longer markers, to tell them from the outer ones
			}, false)
			if err != nil {
				return nil, err
			}
			merged = unsettledAsBefore(res, base)
			name := "merged " + strconv.Itoa(len(made))
			made[name] = object.Commit{Parents: []string{last, id}}
			last = name
		}
		return merged, nil
	}
	return combine(found, 1)
}

// unsettledAsBefore takes the older version of each file that two ancestors
// disagree on and no markers can show: one that was deleted by one of them, a
// binary one, or a JSON one whose lines merge but whose keys do not.
func unsettledAsBefore(res Result, base []index.Entry) []index.Entry {
	older := make(map[string]index.Entry, len(base))
	for _, e := range base {
		older[e.Path] = e
	}
	clashed := make(map[string]string, len(res.Conflicts))
	for _, c := range res.Conflicts {
		clashed[c.Path] = c.Code
	}
	for i, e := range res.Folder {
		code := clashed[e.Path]
		if was, ok := older[e.Path]; ok && (code == "DU" || code == "UD" || code != "" && e.ID == res.Staged[i].ID) {
			res.Folder[i] = was
		}
	}
	return res.Folder
}
