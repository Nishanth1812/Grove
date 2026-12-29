package worktree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
)

// Switch is what has to change in the folder to go from one commit's files to
// another's. Files that are the same in both are left alone.
type Switch struct {
	Write  []index.Entry // new or different in the target, in path order
	Delete []index.Entry // only in the current commit, in path order
}

// PlanSwitch compares two lists of a commit's files. foldCase says that the
// disk ignores letter case. It refuses a target that cannot be written as it is.
func PlanSwitch(from, to []index.Entry, foldCase bool) (Switch, error) {
	if foldCase {
		if err := caseClash(to); err != nil {
			return Switch{}, err
		}
	}
	old, kept := byPath(from), byPath(to)
	var s Switch
	for _, e := range to {
		if was, ok := old[e.Path]; ok && was.ID == e.ID && was.Mode == e.Mode {
			continue
		}
		if runtime.GOOS == "windows" && !windowsCanWrite(e.Path) {
			return Switch{}, fmt.Errorf("%q cannot be written on Windows", e.Path)
		}
		s.Write = append(s.Write, e)
	}
	for _, e := range from {
		if _, ok := kept[e.Path]; !ok {
			s.Delete = append(s.Delete, e)
		}
	}
	return s, nil
}

// caseClash reports two files or folders that only letter case tells apart.
func caseClash(entries []index.Entry) error {
	seen := make(map[string]string, len(entries)) // lower-case path to path
	for _, e := range entries {
		for i := range len(e.Path) + 1 {
			if i < len(e.Path) && e.Path[i] != '/' {
				continue
			}
			name := e.Path[:i]
			other, ok := seen[strings.ToLower(name)]
			if ok && other != name {
				return fmt.Errorf("%q and %q differ only in letter case, which this disk ignores", other, name)
			}
			seen[strings.ToLower(name)] = name
		}
	}
	return nil
}

// windowsCanWrite reports whether Windows would create exactly this path. It
// drops a trailing dot or space, which could put one file over another.
func windowsCanWrite(path string) bool {
	for _, part := range strings.Split(path, "/") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, `<>:"|?*`) ||
			strings.ContainsFunc(part, func(r rune) bool { return r < ' ' }) {
			return false
		}
	}
	return true
}

// Check makes sure that the switch can be made without losing anything. known
// holds the committed versions a file it touches may be in: whatever is on disk
// there has to be one of them. It writes nothing.
func (s Switch) Check(top, objectsDir string, known []index.Entry, foldCase bool) error {
	key := func(path string) string {
		if foldCase {
			return strings.ToLower(path)
		}
		return path
	}
	versions := make(map[string][]index.Entry, len(known))
	for _, e := range known {
		versions[key(e.Path)] = append(versions[key(e.Path)], e)
	}
	deleted := make(map[string]bool, len(s.Delete))
	touched := make(map[string]bool, len(s.Delete)+len(s.Write))
	for _, e := range s.Delete {
		deleted[key(e.Path)], touched[key(e.Path)] = true, true
	}
	for _, e := range s.Write {
		touched[key(e.Path)] = true
	}

	check := func(path string, writing bool) error {
		for i := range len(path) + 1 {
			if i < len(path) && path[i] != '/' {
				continue
			}
			name := path[:i]
			full := filepath.Join(top, filepath.FromSlash(name))
			info, err := os.Lstat(full)
			switch {
			case errors.Is(err, os.ErrNotExist):
				return nil
			case err != nil:
				return err
			case info.IsDir():
				if i == len(path) && writing {
					return onlyDeleted(top, full, deleted, key)
				}
				continue
			case !info.Mode().IsRegular():
				return fmt.Errorf("%s is a link, so it is left alone", name)
			case i < len(path) && touched[key(name)]:
				return nil // a file that is itself switched, and checked there
			case i < len(path):
				return fmt.Errorf("%s is in the way and is not committed", name)
			}
			ok, err := holds(full, info, versions[key(name)])
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("%s has changes or is untracked, and would be overwritten", name)
			}
		}
		return nil
	}
	for _, e := range s.Delete {
		if err := check(e.Path, false); err != nil {
			return err
		}
	}
	for _, e := range s.Write {
		if err := check(e.Path, true); err != nil {
			return err
		}
	}
	// Better to find a missing or damaged file now than halfway through.
	return object.Each(len(s.Write), func(i int) error {
		e := s.Write[i]
		typ, _, err := object.Stat(objectsDir, e.ID)
		if err == nil && typ != object.TypeBlob {
			err = fmt.Errorf("object %s is a %s, not a blob", e.ID, typ)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		return nil
	})
}

// holds reports whether the file at full is one of these versions.
func holds(full string, info os.FileInfo, versions []index.Entry) (bool, error) {
	if len(versions) == 0 {
		return false, nil
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return false, err
	}
	id, err := object.Hash(object.TypeBlob, data)
	if err != nil {
		return false, err
	}
	for _, v := range versions {
		// Windows cannot tell whether a file is executable.
		if v.ID == id && (runtime.GOOS == "windows" || v.Mode == FileMode(info.Mode())) {
			return true, nil
		}
	}
	return false, nil
}

// onlyDeleted checks that a folder about to become a file holds nothing but
// files that the switch deletes.
func onlyDeleted(top, dir string, deleted map[string]bool, key func(string) string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(top, path)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); !deleted[key(rel)] {
			return fmt.Errorf("%s is not committed and is in the way", rel)
		}
		return nil
	})
}
