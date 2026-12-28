package worktree

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/object"
)

// FileMode returns the tree mode for a regular file with these permissions.
func FileMode(mode os.FileMode) string {
	if runtime.GOOS != "windows" && mode&0o100 != 0 {
		return object.ModeExec
	}
	return object.ModeFile
}

// Rel returns target, an absolute path, relative to the project at top. The
// path may reach the project through a link above it, as /var does on macOS.
func Rel(top, target string) (string, error) {
	if rel, err := filepath.Rel(top, target); err == nil && filepath.IsLocal(rel) {
		return rel, nil
	}
	outside := fmt.Errorf("%s is outside the project %s", target, top)
	topInfo, err := os.Stat(top)
	if err != nil {
		return "", err
	}
	var parents []string // target and the folders above it
	for dir := filepath.Clean(target); ; dir = filepath.Dir(dir) {
		parents = append(parents, dir)
		if dir == filepath.Dir(dir) {
			break
		}
	}
	// Highest first, so that links inside the project are not followed.
	for _, dir := range slices.Backward(parents) {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, topInfo) {
			return filepath.Rel(dir, target)
		}
	}
	return "", outside
}

// Locate finds target, an absolute path, in the project at top. It returns the
// path relative to top with forward slashes ("" for top itself), spelled as it
// is on disk, and the file's details, which are nil if nothing is there.
// It refuses paths outside the project, inside repository folders, or reached
// through a linked folder.
func Locate(top, target string) (string, os.FileInfo, error) {
	rel, err := Rel(top, target)
	if err != nil {
		return "", nil, err
	}
	if rel == "." {
		info, err := os.Stat(top) // the project folder itself may be a link
		return "", info, err
	}

	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts {
		if strings.EqualFold(part, ".grove") || strings.EqualFold(part, ".git") {
			return "", nil, fmt.Errorf("%s: %s holds repository data and is never added", target, part)
		}
	}

	dir := top
	for i, part := range parts {
		info, err := os.Lstat(filepath.Join(dir, part))
		if errors.Is(err, os.ErrNotExist) {
			return strings.Join(parts, "/"), nil, nil
		}
		if err != nil {
			return "", nil, err
		}
		if parts[i], err = nameOnDisk(dir, part, info); err != nil {
			return "", nil, err
		}
		if err := object.ValidateEntryName(parts[i]); err != nil {
			return "", nil, fmt.Errorf("%s: %w", target, err)
		}
		if i == len(parts)-1 {
			return strings.Join(parts, "/"), info, nil
		}
		if info.Mode().IsRegular() {
			break // nothing can be inside a file
		}
		if !info.IsDir() {
			return "", nil, fmt.Errorf("%s is reached through a link", target)
		}
		dir = filepath.Join(dir, parts[i])
	}
	return strings.Join(parts, "/"), nil, nil
}

// nameOnDisk returns how dir spells the entry that name opened, which can
// differ in letter case on Windows and macOS.
func nameOnDisk(dir, name string, info os.FileInfo) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.Name() == name {
			return name, nil
		}
	}
	found := name
	for _, e := range entries {
		if other, err := e.Info(); err == nil && os.SameFile(other, info) {
			found = e.Name()
			if strings.EqualFold(found, name) {
				break
			}
		}
	}
	return found, nil
}

// File is one regular file found in the project.
type File struct {
	Path   string      // as on disk, relative to the top, with forward slashes
	Listed string      // how the staging list spells it; "" if it is not listed
	Info   os.FileInfo // only for listed files
}

// Listed looks up the files of a staging list, and the folders that hold them.
// The zero value lists nothing.
type Listed struct {
	files, dirs pathSet
}

// NewListed indexes the paths of a staging list.
func NewListed(paths []string) Listed {
	l := Listed{newPathSet(), newPathSet()}
	for _, p := range paths {
		l.files.add(p)
		for i := range len(p) {
			if p[i] == '/' {
				l.dirs.add(p[:i])
			}
		}
	}
	return l
}

// Has reports whether the file or folder at rel, with these details, is listed
// or holds listed files. A file is not listed just because files were listed
// under a folder of that name.
func (l Listed) Has(top, rel string, info os.FileInfo) bool {
	details := func() (os.FileInfo, error) { return info, nil }
	return info.IsDir() && l.dirs.find(top, rel, details) != "" || l.files.find(top, rel, details) != ""
}

type pathSet struct {
	exact  map[string]bool
	folded map[string]string // path to path, letter case folded where names ignore it
}

func newPathSet() pathSet {
	return pathSet{map[string]bool{}, map[string]string{}}
}

func (s pathSet) add(p string) {
	s.exact[p] = true
	s.folded[foldCase(p)] = p
}

// find returns how the set spells the file or folder that is on disk at rel, or
// "". On Windows and macOS the spellings can differ in letter case; elsewhere
// such a name is another file.
func (s pathSet) find(top, rel string, info func() (os.FileInfo, error)) string {
	if s.exact[rel] {
		return rel
	}
	other, ok := s.folded[foldCase(rel)]
	if !ok {
		return ""
	}
	here, err := info()
	if err != nil {
		return ""
	}
	there, err := os.Lstat(filepath.Join(top, filepath.FromSlash(other)))
	if err != nil || !os.SameFile(here, there) {
		return ""
	}
	return other
}

// Files finds the regular files under dir, a folder of the project at top given
// as a slash path ("" for top itself): every listed one, and the others that ig
// does not ignore. It skips .grove and .git, and skips links and special files
// with a warning.
func Files(top, dir string, ig Ignore, listed Listed, warn io.Writer) ([]File, error) {
	return walk(top, dir, ig, listed, warn, ig.Ignored(dir, true))
}

func walk(top, dir string, ig Ignore, listed Listed, warn io.Writer, inIgnored bool) ([]File, error) {
	entries, err := os.ReadDir(filepath.Join(top, filepath.FromSlash(dir)))
	if err != nil {
		return nil, err
	}

	var files []File
	for _, de := range entries {
		name := de.Name()
		// Repository metadata is never tracked, whatever its letter case.
		if strings.EqualFold(name, ".grove") || strings.EqualFold(name, ".git") {
			continue
		}
		rel := name
		if dir != "" {
			rel = dir + "/" + name
		}
		ignored := inIgnored || ig.match(name, de.IsDir())

		if de.IsDir() {
			// An ignored folder is only worth reading for the listed files in it.
			if ignored && listed.dirs.find(top, rel, de.Info) == "" {
				continue
			}
			inside, err := walk(top, rel, ig, listed, warn, ignored)
			if err != nil {
				return nil, err
			}
			files = append(files, inside...)
			continue
		}

		as := listed.files.find(top, rel, de.Info)
		if ignored && as == "" {
			continue
		}
		switch {
		case de.Type()&os.ModeSymlink != 0:
			fmt.Fprintf(warn, "warning: skipping unsupported symbolic link %s\n", rel)
		case !de.Type().IsRegular():
			fmt.Fprintf(warn, "warning: skipping unsupported file %s\n", rel)
		default:
			file := File{Path: rel, Listed: as}
			// Outside Windows each of these is a system call, so only listed
			// files get one.
			if as != "" {
				if file.Info, err = de.Info(); err != nil {
					return nil, err
				}
			}
			files = append(files, file)
		}
	}
	return files, nil
}
