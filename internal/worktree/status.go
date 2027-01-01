package worktree

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
)

// Change says how one path differs: 'A' added, 'M' modified, 'D' deleted, or
// ' ' for no difference.
type Change struct {
	Path     string
	Staged   byte // the current commit against the staging list
	Unstaged byte // the staging list against the folder
}

// Status is the difference between the current commit, the staging list and the
// folder.
type Status struct {
	Changes   []Change // in path order
	Untracked []string // in path order; a folder with nothing listed ends in "/"
}

// Compare works out the status of the project at top from the files of its
// current commit and its staging list. It writes nothing.
func Compare(top string, committed, staged []index.Entry, ig Ignore, warn io.Writer) (Status, error) {
	paths := make([]string, len(staged))
	for i, e := range staged {
		paths[i] = e.Path // in list order, so that the result never varies
	}
	listed := NewListed(paths)
	files, err := filesForStatus(top, "", ig, listed, warn)
	if err != nil {
		return Status{}, err
	}

	var st Status
	onDisk := make(map[string]File, len(files)) // by listed path
	untracked := make(map[string]bool)
	for _, f := range files {
		if f.Listed != "" {
			onDisk[f.Listed] = f
		} else if strings.HasSuffix(f.Path, "/") {
			untracked[f.Path] = true
		} else {
			untracked[untrackedName(top, f.Path, listed)] = true
		}
	}
	st.Untracked = slices.Sorted(maps.Keys(untracked))

	// Files that only reading can settle, by their place in st.Changes.
	type unread struct {
		at    int
		file  File
		entry index.Entry
	}
	var toRead []unread
	// Both lists are in path order, so they are walked side by side.
	committed, staged = inPathOrder(committed), inPathOrder(staged)
	for len(committed) > 0 || len(staged) > 0 {
		order := 0 // below 0: only committed; above 0: only staged
		switch {
		case len(committed) == 0:
			order = 1
		case len(staged) == 0:
			order = -1
		default:
			order = strings.Compare(committed[0].Path, staged[0].Path)
		}
		inCommit, inList := order <= 0, order >= 0
		var old, e index.Entry
		var path string
		if inCommit {
			old, committed = committed[0], committed[1:]
			path = old.Path
		}
		if inList {
			e, staged = staged[0], staged[1:]
			path = e.Path
		}
		c := Change{Path: path, Staged: ' ', Unstaged: ' '}
		switch {
		case !inCommit:
			c.Staged = 'A'
		case !inList:
			c.Staged = 'D'
		case old.Mode != e.Mode || old.ID != e.ID:
			c.Staged = 'M'
		}
		unread1 := false
		if inList {
			f, found := onDisk[path]
			if !found && becameSpecial(top, path) {
				c.Unstaged = 'T' // add keeps it, so it is not gone
			} else if !found {
				c.Unstaged = 'D'
			} else if differs, unsure := compareDetails(f, e); differs {
				c.Unstaged = 'M'
			} else if unsure {
				toRead = append(toRead, unread{len(st.Changes), f, e})
				unread1 = true
			}
		}
		// Most files are unchanged, and are not worth holding.
		if unread1 || c.Staged != ' ' || c.Unstaged != ' ' {
			st.Changes = append(st.Changes, c)
		}
	}
	// Reading is the slow part, so several files are read at once.
	err = object.Each(len(toRead), func(i int) error {
		u := toRead[i]
		differs, err := contentDiffers(top, u.file, u.entry)
		if differs {
			st.Changes[u.at].Unstaged = 'M'
		}
		return err
	})
	if err != nil {
		return Status{}, err
	}
	st.Changes = slices.DeleteFunc(st.Changes, func(c Change) bool { return c.Staged == ' ' && c.Unstaged == ' ' })
	return st, nil
}

// becameSpecial reports whether a link or a special file now stands at path or
// at any parent folder along the way to a listed file.
func becameSpecial(top, path string) bool {
	for i := range len(path) + 1 {
		if i < len(path) && path[i] != '/' {
			continue
		}
		info, err := os.Lstat(filepath.Join(top, filepath.FromSlash(path[:i])))
		if err != nil || info.Mode().IsRegular() {
			return false
		}
		if !info.IsDir() {
			return true
		}
	}
	return false
}

// inPathOrder returns entries sorted by path, which they mostly are already.
func inPathOrder(entries []index.Entry) []index.Entry {
	byName := func(a, b index.Entry) int { return strings.Compare(a.Path, b.Path) }
	if !slices.IsSortedFunc(entries, byName) {
		entries = slices.Clone(entries)
		slices.SortFunc(entries, byName)
	}
	return entries
}

func byPath(entries []index.Entry) map[string]index.Entry {
	m := make(map[string]index.Entry, len(entries))
	for _, e := range entries {
		m[e.Path] = e
	}
	return m
}

// untrackedName is the topmost folder of rel with nothing listed in it, or rel.
func untrackedName(top, rel string, listed Listed) string {
	for i := range len(rel) {
		if rel[i] != '/' {
			continue
		}
		dir := rel[:i]
		info := func() (os.FileInfo, error) { return os.Lstat(filepath.Join(top, filepath.FromSlash(dir))) }
		if listed.dirs.find(top, dir, info) == "" {
			return dir + "/"
		}
	}
	return rel
}

// compareDetails settles what it can without reading the file: that it is no
// longer what was staged, or that only its content can tell. It has to be read
// when its time differs from the list's or the list has no time it can trust
// (index.Read sets that to 0). When the list has a trusted size that already
// differs from disk, the file is definitely modified without reading it.
func compareDetails(f File, e index.Entry) (differs, unsure bool) {
	// Windows cannot tell whether a file is executable.
	if runtime.GOOS != "windows" && FileMode(f.Info.Mode()) != e.Mode {
		return true, false
	}
	if e.MTime != 0 && f.Info.Size() != e.Size {
		return true, false
	}
	return false, e.MTime == 0 || f.Info.ModTime().UnixNano() != e.MTime
}

// contentDiffers streams the file to see whether it still holds what was staged.
func contentDiffers(top string, f File, e index.Entry) (bool, error) {
	id, _, err := object.HashFile(filepath.Join(top, filepath.FromSlash(f.Path)))
	if errors.Is(err, object.ErrSizeMismatch) {
		return true, nil // changed concurrently while reading
	}
	return id != e.ID, err
}
