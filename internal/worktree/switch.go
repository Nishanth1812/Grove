package worktree

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
)

// Switch is what has to change in the folder to go from one commit's files to
// another's. Files that are the same in both are left alone.
type Switch struct {
	Write  []index.Entry // new or different in the target, in path order
	Delete []index.Entry // only in the current commit, in path order

	// Keep, if set, is given a file that holds something of the user's own and
	// is about to be written over or deleted. Without it Check refuses.
	Keep func(path string, data []byte) error

	// Unstored holds, by ID, contents to write that are not in the object store
	// yet. Only a preview has any; Apply needs them all stored.
	Unstored map[string][]byte

	checked         map[string]checkedFile // snapshots recorded by Check
	checkedFoldCase bool
}

type checkedFile struct {
	exists bool
	size   int64
	mtime  int64
}

func (s *Switch) checkKey(p string) string {
	if s.checkedFoldCase {
		return strings.ToLower(p)
	}
	return p
}

// PlanSwitch compares two lists of a commit's files. foldCase says that the
// disk ignores letter case. It refuses a target that cannot be written as it is.
func PlanSwitch(from, to []index.Entry, foldCase bool) (Switch, error) {
	old, kept := byPath(from), byPath(to)
	var s Switch
	for _, e := range to {
		if was, ok := old[e.Path]; ok && was.ID == e.ID && was.Mode == e.Mode {
			continue
		}
		if !canWrite(e.Path) {
			return Switch{}, fmt.Errorf("%q cannot be written on this system", e.Path)
		}
		s.Write = append(s.Write, e)
	}
	for _, e := range from {
		if _, ok := kept[e.Path]; !ok {
			s.Delete = append(s.Delete, e)
		}
	}
	if foldCase {
		if err := CaseClash(to); err != nil {
			return Switch{}, err
		}
	}
	return s, nil
}

// CaseClash reports two files or folders that only letter case tells apart.
func CaseClash(entries []index.Entry) error {
	seen := make(map[string]string, len(entries)) // lower-case path to path
	for _, e := range entries {
		for i := range len(e.Path) + 1 {
			if i < len(e.Path) && e.Path[i] != '/' {
				continue
			}
			name := e.Path[:i]
			lower := strings.ToLower(name)
			other, ok := seen[lower]
			if ok && other != name {
				return fmt.Errorf("%q and %q differ only in letter case, which this disk ignores", other, name)
			}
			seen[lower] = name
		}
	}
	return nil
}

// NewCaseClash reports a case collision introduced in after that was not
// already present in before, so repositories created on case-sensitive disks
// keep working while local case-only renames cannot stage unusable trees.
func NewCaseClash(before, after []index.Entry) error {
	prior := make(map[string]map[string]bool)
	for _, e := range before {
		for i := range len(e.Path) + 1 {
			if i < len(e.Path) && e.Path[i] != '/' {
				continue
			}
			name := e.Path[:i]
			lower := strings.ToLower(name)
			if prior[lower] == nil {
				prior[lower] = map[string]bool{}
			}
			prior[lower][name] = true
		}
	}
	seen := make(map[string]string, len(after))
	for _, e := range after {
		for i := range len(e.Path) + 1 {
			if i < len(e.Path) && e.Path[i] != '/' {
				continue
			}
			name := e.Path[:i]
			lower := strings.ToLower(name)
			other, ok := seen[lower]
			if ok && other != name {
				if !(prior[lower][other] && prior[lower][name]) {
					return fmt.Errorf("%q and %q differ only in letter case, which this disk ignores", other, name)
				}
			} else {
				seen[lower] = name
			}
		}
	}
	return nil
}

// canWrite reports whether this system creates exactly this path. Refusing
// here beats failing halfway through a switch.
func canWrite(path string) bool {
	// Windows and macOS hold names as text.
	if (runtime.GOOS == "windows" || runtime.GOOS == "darwin") && !utf8.ValidString(path) {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		length := len(part)
		if runtime.GOOS == "windows" {
			length = len(utf16.Encode([]rune(part)))
		}
		if length > 255 {
			return false
		}
	}
	return runtime.GOOS != "windows" || windowsCanWrite(path)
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
func (s *Switch) Check(top, objectsDir string, known []index.Entry, foldCase bool) error {
	s.checked = make(map[string]checkedFile, len(s.Delete)+len(s.Write))
	s.checkedFoldCase = foldCase
	key := s.checkKey
	versions := make(map[string][]index.Entry, len(known))
	for _, e := range known {
		versions[key(e.Path)] = append(versions[key(e.Path)], e)
	}
	deleted := make(map[string]bool, len(s.Delete))
	emptied := make(map[string]bool) // folders that lose files
	touched := make(map[string]bool, len(s.Delete)+len(s.Write))
	for _, e := range s.Delete {
		k := key(e.Path)
		deleted[k], touched[k] = true, true
		s.checked[k] = checkedFile{}
		for i := range len(e.Path) {
			if e.Path[i] == '/' {
				emptied[key(e.Path[:i])] = true
			}
		}
	}
	for _, e := range s.Write {
		k := key(e.Path)
		touched[k] = true
		s.checked[k] = checkedFile{}
	}

	// The files to compare with what is committed, in the order of their paths.
	type found struct {
		name, full string
		info       os.FileInfo
		held       bool
		err        error
	}
	var files []found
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
			real, err := otherName(full, info)
			if err != nil {
				return err
			}
			if real != "" {
				// A short name of something else, so nothing of this name is
				// here to delete. To write it, the other must be on its way out.
				other := name[:strings.LastIndexByte(name, '/')+1] + real
				gone := deleted[key(other)]
				if info.IsDir() {
					gone = emptied[key(other)] && onlyDeleted(top, filepath.Join(top, filepath.FromSlash(other)), deleted, key) == nil
				}
				if !writing || gone {
					return nil
				}
				return fmt.Errorf("%s is another name for %s, so it is left alone", name, other)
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
			files = append(files, found{name: name, full: full, info: info})
			s.checked[key(name)] = checkedFile{exists: true, size: info.Size(), mtime: info.ModTime().UnixNano()}
		}
		return nil
	}
	// The walk stops at its first refusal. A file before that one can still be
	// refused, and is then the one to report.
	var blocked error
	for _, e := range s.Delete {
		if blocked = check(e.Path, false); blocked != nil {
			break
		}
	}
	for _, e := range s.Write {
		if blocked != nil {
			break
		}
		blocked = check(e.Path, true)
	}
	// Reading them is most of the time, so several are read at once.
	_ = object.Each(len(files), func(i int) error {
		f := &files[i]
		f.held, f.err = holds(f.full, f.info, versions[key(f.name)])
		return nil
	})
	for _, f := range files {
		if f.err != nil {
			return f.err
		}
		if f.held {
			continue
		}
		if s.Keep == nil {
			return fmt.Errorf("%s has changes or is untracked, and would be overwritten", f.name)
		}
		data, err := os.ReadFile(f.full)
		if err != nil {
			return err
		}
		if err := s.Keep(f.name, data); err != nil {
			return err
		}
	}
	if blocked != nil {
		return blocked
	}
	// Better to find a missing or damaged file now than halfway through.
	return object.Each(len(s.Write), func(i int) error {
		e := s.Write[i]
		// The merge stores one that is not stored yet, unless a damaged file is
		// already where it goes.
		if _, ok := s.Unstored[e.ID]; ok && object.Unwritten(objectsDir, e.ID) {
			return nil
		}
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
	id, _, err := object.HashFile(full)
	if errors.Is(err, object.ErrSizeMismatch) {
		return false, nil // changed concurrently while reading
	}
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
func (s *Switch) Apply(top, objectsDir, tmp string) ([]index.Entry, error) {
	full := func(path string) string { return filepath.Join(top, filepath.FromSlash(path)) }
	// Deletions first: they make way for a file that becomes a folder, a folder
	// that becomes a file and a name that changes only its letter case.
	for _, e := range s.Delete {
		// A short name may by now open the file that took its place.
		other, err := opensOther(top, e.Path)
		if err != nil {
			return nil, err
		}
		if other {
			continue
		}
		info, err := os.Lstat(full(e.Path))
		// Gone already, or a folder now stands where the file was.
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || (err == nil && info.IsDir()) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := s.verifyUnchanged(e.Path, info); err != nil {
			return nil, err
		}
		if err := os.Remove(full(e.Path)); err != nil {
			return nil, err
		}
		if s.checked != nil {
			s.checked[s.checkKey(e.Path)] = checkedFile{}
		}
		for dir := path.Dir(e.Path); dir != "."; dir = path.Dir(dir) {
			if os.Remove(full(dir)) != nil {
				break // not empty
			}
		}
	}

	// Names that look like short names are made first. Windows then gives a long
	// name beside one a short name that is still free.
	order := slices.Clone(s.Write)
	slices.SortStableFunc(order, func(a, b index.Entry) int {
		return slices.CompareFunc(strings.Split(a.Path, "/"), strings.Split(b.Path, "/"), shortFirst)
	})
	written := make([]index.Entry, 0, len(order))
	for _, e := range order {
		info, err := s.writeFile(top, objectsDir, tmp, e)
		if err != nil {
			return nil, fmt.Errorf("write %s: %w", e.Path, err)
		}
		e.Size, e.MTime = info.Size(), info.ModTime().UnixNano()
		if s.checked != nil {
			s.checked[s.checkKey(e.Path)] = checkedFile{exists: true, size: e.Size, mtime: e.MTime}
		}
		written = append(written, e)
	}
	return written, nil
}

// verifyUnchanged checks that a regular file observed during Check has not
// been modified or created concurrently before Apply deletes or replaces it.
func (s *Switch) verifyUnchanged(rel string, info os.FileInfo) error {
	if s.checked == nil || !info.Mode().IsRegular() {
		return nil
	}
	snap, ok := s.checked[s.checkKey(rel)]
	if !ok {
		return nil
	}
	if !snap.exists {
		return fmt.Errorf("%s appeared while switching, so it is left alone", rel)
	}
	if info.Size() != snap.size || info.ModTime().UnixNano() != snap.mtime {
		return fmt.Errorf("%s changed while switching, so it is left alone", rel)
	}
	return nil
}

// otherName returns the name of what full opened, if that is not the name it
// was opened by: a Windows short name such as GIT~1 opens something else, which
// could be a repository folder.
func otherName(full string, info os.FileInfo) (string, error) {
	base := filepath.Base(full)
	if runtime.GOOS != "windows" || !strings.Contains(base, "~") {
		return "", nil
	}
	real, err := nameOnDisk(filepath.Dir(full), base, info)
	if err != nil || strings.EqualFold(real, base) {
		return "", err
	}
	return real, nil
}

// ownName refuses what was opened by a name it does not have.
func ownName(full string, info os.FileInfo) error {
	real, err := otherName(full, info)
	if err == nil && real != "" {
		err = fmt.Errorf("%s is another name for %s, so it is left alone", full, real)
	}
	return err
}

// opensOther reports whether rel, or a folder on the way to it, opens something
// that has another name.
func opensOther(top, rel string) (bool, error) {
	for i := range len(rel) + 1 {
		if i < len(rel) && rel[i] != '/' {
			continue
		}
		full := filepath.Join(top, filepath.FromSlash(rel[:i]))
		info, err := os.Lstat(full)
		if err != nil {
			return false, nil // nothing there; the caller's own look reports the rest
		}
		if real, err := otherName(full, info); err != nil || real != "" {
			return real != "", err
		}
	}
	return false, nil
}

// shortFirst orders names that Windows takes as they are for short names, such
// as LONGFI~1.TXT, before all others. Only those can be a name it gives out.
func shortFirst(a, b string) int {
	rank := func(name string) int {
		base, ext, _ := strings.Cut(name, ".")
		unfit := func(r rune) bool { return r > unicode.MaxASCII || strings.ContainsRune(" .+,;=[]", r) }
		if strings.Contains(name, "~") && base != "" && len(base) <= 8 && len(ext) <= 3 && !strings.ContainsFunc(base+ext, unfit) {
			return 0
		}
		return 1
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a, b))
}

// writeFile puts one committed file in place, whole or not at all.
func (s *Switch) writeFile(top, objectsDir, tmp string, e index.Entry) (os.FileInfo, error) {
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
			if err == nil {
				err = ownName(dir, info)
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
	err = object.CopyBlob(objectsDir, e.ID, f)
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	readOnly := false
	if info, err := os.Lstat(target); err == nil {
		if err := ownName(target, info); err != nil {
			return nil, err
		}
		if err := s.verifyUnchanged(e.Path, info); err != nil {
			return nil, err
		}
		// Windows will not replace a read-only file.
		if runtime.GOOS == "windows" && info.Mode().IsRegular() && info.Mode()&0o200 == 0 {
			if err := os.Chmod(target, 0o666); err != nil {
				return nil, err
			}
			readOnly = true
		}
	}
	if err := repo.Rename(tmp, target); err != nil {
		if readOnly { // the file is still the old one, so leave it as it was
			err = errors.Join(err, os.Chmod(target, 0o444))
		}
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
	other := strings.ToUpper(filepath.Base(dir))
	if other == filepath.Base(dir) {
		other = strings.ToLower(other)
	}
	b, errB := os.Lstat(filepath.Join(filepath.Dir(dir), other))
	return errA == nil && errB == nil && os.SameFile(a, b)
}
