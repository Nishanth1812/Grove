package worktree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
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
	if runtime.GOOS == "windows" {
		if err := shortNameClash(to); err != nil {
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

// shortNameClash reports two names in one folder that could be one file on
// Windows, which also opens a long name by a short one such as LONGFI~1.TXT. A
// short name is made from the first two characters and the extension, so only
// those are compared.
func shortNameClash(entries []index.Entry) error {
	long := map[string]string{} // folder, start and extension to a name
	var short [][2]string       // the same key, and the short-looking name
	for _, e := range entries {
		dir := ""
		for _, part := range strings.Split(e.Path, "/") {
			name := strings.ToLower(part)
			base, ext := name, ""
			if i := strings.LastIndexByte(name, '.'); i > 0 {
				base, ext = name[:i], name[i+1:]
			}
			i := strings.LastIndexByte(base, '~')
			isShort := i > 0 && len(base) <= 8 && len(ext) <= 3 && i < len(base)-1 && strings.Trim(base[i+1:], "0123456789") == ""
			// What Windows leaves out of a short name, or writes differently.
			start := strings.NewReplacer(" ", "", ".", "", "+", "_", ",", "_", ";", "_", "=", "_", "[", "_", "]", "_").Replace(base)
			key := dir + "/" + start[:min(2, len(start))] + "." + ext[:min(3, len(ext))]
			if isShort {
				short = append(short, [2]string{key, dir + part})
			} else if len(base) > 8 || len(ext) > 3 || start != base { // else it has no other name
				long[key] = dir + part
			}
			dir += part + "/"
		}
	}
	for _, s := range short {
		if other, ok := long[s[0]]; ok {
			return fmt.Errorf("%q and %q could be one file on Windows", other, s[1])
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
			}
			// A short name such as GIT~1 opens something spelled otherwise,
			// which could be a repository folder.
			if base := filepath.Base(full); runtime.GOOS == "windows" && strings.Contains(base, "~") {
				real, err := nameOnDisk(filepath.Dir(full), base, info)
				if err != nil {
					return err
				}
				if !strings.EqualFold(real, base) {
					return fmt.Errorf("%s is another name for %s, so it is left alone", name, real)
				}
			}
			switch {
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

// Apply makes the changes, after Check has passed, and returns entries for the
// files it wrote. tmp is a spare path on the same disk, where each file is made
// before it moves into place. Running it again finishes a run that was cut short.
func (s Switch) Apply(top, objectsDir, tmp string) ([]index.Entry, error) {
	full := func(path string) string { return filepath.Join(top, filepath.FromSlash(path)) }
	// Deletions first: they make way for a file that becomes a folder, a folder
	// that becomes a file and a name that changes only its letter case.
	for _, e := range s.Delete {
		info, err := os.Lstat(full(e.Path))
		// Gone already, or a folder now stands where the file was.
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || (err == nil && info.IsDir()) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := os.Remove(full(e.Path)); err != nil {
			return nil, err
		}
		for dir := path.Dir(e.Path); dir != "."; dir = path.Dir(dir) {
			if os.Remove(full(dir)) != nil {
				break // not empty
			}
		}
	}

	written := make([]index.Entry, 0, len(s.Write))
	for _, e := range s.Write {
		info, err := writeFile(top, objectsDir, tmp, e)
		if err != nil {
			return nil, fmt.Errorf("write %s: %w", e.Path, err)
		}
		e.Size, e.MTime = info.Size(), info.ModTime().UnixNano()
		written = append(written, e)
	}
	return written, nil
}

// writeFile puts one committed file in place, whole or not at all.
func writeFile(top, objectsDir, tmp string, e index.Entry) (os.FileInfo, error) {
	obj, err := object.Read(objectsDir, e.ID)
	if err != nil {
		return nil, err
	}
	// One folder at a time, so that nothing is made or written through a link.
	dir := top
	parts := strings.Split(e.Path, "/")
	for _, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		err := os.Mkdir(dir, 0o777)
		if errors.Is(err, os.ErrExist) {
			var info os.FileInfo
			if info, err = os.Lstat(dir); err == nil && !info.IsDir() {
				err = fmt.Errorf("%s is not a folder", dir)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	target := filepath.Join(dir, parts[len(parts)-1])
	// A folder that becomes this file is empty by now, or holds empty folders.
	if info, err := os.Lstat(target); err == nil && info.IsDir() {
		if err := removeEmptyTree(target); err != nil {
			return nil, err
		}
	}

	perm := os.FileMode(0o666)
	if e.Mode == object.ModeExec {
		perm = 0o777
	}
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// Opened rather than made with CreateTemp, so the user's umask applies.
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp) // gone already unless something fails
	_, err = f.Write(obj.Data)
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	// Windows will not replace a read-only file.
	if info, err := os.Lstat(target); runtime.GOOS == "windows" && err == nil && info.Mode().IsRegular() && info.Mode()&0o200 == 0 {
		if err := os.Chmod(target, 0o666); err != nil {
			return nil, err
		}
	}
	if err := repo.Rename(tmp, target); err != nil {
		return nil, err
	}
	return os.Lstat(target)
}

// removeEmptyTree removes dir and the empty folders under it. It fails, and
// removes no file, if one is left.
func removeEmptyTree(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			if err := removeEmptyTree(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return os.Remove(dir)
}

// FoldsCase reports whether the disk holding dir, whose name has letters in it,
// takes names that differ only in letter case to be the same.
func FoldsCase(dir string) bool {
	a, errA := os.Lstat(dir)
	b, errB := os.Lstat(filepath.Join(filepath.Dir(dir), strings.ToUpper(filepath.Base(dir))))
	return errA == nil && errB == nil && os.SameFile(a, b)
}
