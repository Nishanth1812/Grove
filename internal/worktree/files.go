package worktree

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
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

// Locator resolves paths within a project while caching directory listings
// across calls, avoiding repeated os.ReadDir scans for many explicit paths.
type Locator struct {
	top   string
	cache map[string]dirListing
}

type dirListing struct {
	exact   map[string]bool
	entries []os.DirEntry
}

// NewLocator returns a Locator for the project at top.
func NewLocator(top string) *Locator {
	return &Locator{top: top, cache: make(map[string]dirListing)}
}

// Locate finds target, an absolute path, in the project at top. It returns the
// path relative to top with forward slashes ("" for top itself), spelled as it
// is on disk, and the file's details, which are nil if nothing is there.
// It refuses paths outside the project, inside repository folders, or reached
// through a linked folder.
func Locate(top, target string) (string, os.FileInfo, error) {
	return NewLocator(top).Locate(target)
}

// Locate resolves target using this Locator's directory cache.
func (l *Locator) Locate(target string) (string, os.FileInfo, error) {
	rel, err := Rel(l.top, target)
	if err != nil {
		return "", nil, err
	}
	if rel == "." {
		info, err := os.Stat(l.top) // the project folder itself may be a link
		return "", info, err
	}

	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts {
		if strings.EqualFold(part, ".grove") || strings.EqualFold(part, ".git") {
			return "", nil, fmt.Errorf("%s: %s holds repository data and is never added", target, part)
		}
	}

	dir := l.top
	for i, part := range parts {
		info, err := os.Lstat(filepath.Join(dir, part))
		if errors.Is(err, os.ErrNotExist) {
			return strings.Join(parts, "/"), nil, nil
		}
		if err != nil {
			if runtime.GOOS == "windows" && strings.ContainsAny(part, "*?") {
				return "", nil, fmt.Errorf("%s contains wildcard characters; Grove does not expand wildcards itself (pass file or folder paths)", target)
			}
			return "", nil, err
		}
		if parts[i], err = l.nameOnDisk(dir, part, info); err != nil {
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

func (l *Locator) nameOnDisk(dir, name string, info os.FileInfo) (string, error) {
	listing, ok := l.cache[dir]
	if !ok {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", err
		}
		exact := make(map[string]bool, len(entries))
		for _, e := range entries {
			exact[e.Name()] = true
		}
		listing = dirListing{exact: exact, entries: entries}
		l.cache[dir] = listing
	}
	if listing.exact[name] {
		return name, nil
	}
	found := name
	for _, e := range listing.entries {
		if other, err := e.Info(); err == nil && os.SameFile(other, info) {
			found = e.Name()
			if strings.EqualFold(found, name) {
				break
			}
		}
	}
	return found, nil
}

// nameOnDisk returns how dir spells the entry that name opened, which can
// differ in letter case on Windows and macOS.
func nameOnDisk(dir, name string, info os.FileInfo) (string, error) {
	return NewLocator(dir).nameOnDisk(dir, name, info)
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
	folded map[string]string          // lower-case path to path
	names  map[string]map[string]bool // cache: the names each folder holds
}

func newPathSet() pathSet {
	return pathSet{map[string]bool{}, map[string]string{}, map[string]map[string]bool{}}
}

func (s pathSet) add(p string) {
	s.exact[p] = true
	s.folded[strings.ToLower(p)] = p
}

// find returns how the set spells the file or folder that is on disk at rel, or
// "". The spellings can differ in letter case where the file system ignores it.
func (s pathSet) find(top, rel string, info func() (os.FileInfo, error)) string {
	if s.exact[rel] {
		return rel
	}
	other, ok := s.folded[strings.ToLower(rel)]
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
	// Where letter case matters, a folder holding the listed spelling too means
	// it is a second name: a hard link or a link to a folder.
	disk, list := strings.Split(rel, "/"), strings.Split(other, "/")
	for i := range min(len(disk), len(list)) {
		if disk[i] != list[i] && s.holds(filepath.Join(top, filepath.Join(disk[:i]...)), list[i]) {
			return ""
		}
	}
	return other
}

// holds reports whether dir has an entry spelled exactly name.
func (s pathSet) holds(dir, name string) bool {
	names, ok := s.names[dir]
	if !ok {
		entries, _ := os.ReadDir(dir) // an unreadable folder holds no names
		names = make(map[string]bool, len(entries))
		for _, e := range entries {
			names[e.Name()] = true
		}
		s.names[dir] = names
	}
	return names[name]
}

// Files finds the regular files under dir, a folder of the project at top given
// as a slash path ("" for top itself): every listed one, and the others that ig
// does not ignore. It skips .grove and .git, and skips links and special files
// with a warning.
func Files(top, dir string, ig Ignore, listed Listed, warn io.Writer) ([]File, error) {
	return walk(top, dir, readFolder(top, dir), ig, listed, warn, ig.Ignored(dir, true), false)
}

// filesForStatus behaves like Files, except that a completely untracked folder
// (one containing no listed files) is reported as a single "dir/" entry as soon
// as one non-ignored regular file is found inside it, avoiding scanning huge
// untracked trees like node_modules.
func filesForStatus(top, dir string, ig Ignore, listed Listed, warn io.Writer) ([]File, error) {
	return walk(top, dir, readFolder(top, dir), ig, listed, warn, ig.Ignored(dir, true), true)
}

// folder is what listing one folder gave.
type folder struct {
	entries []os.DirEntry
	err     error
}

func readFolder(top, dir string) folder {
	entries, err := os.ReadDir(filepath.Join(top, filepath.FromSlash(dir)))
	return folder{entries, err}
}

// isRepository reports whether name is that of repository metadata, which is
// never tracked, whatever its letter case.
func isRepository(name string) bool {
	return strings.EqualFold(name, ".grove") || strings.EqualFold(name, ".git")
}

func walk(top, dir string, here folder, ig Ignore, listed Listed, warn io.Writer, inIgnored, stopUntracked bool) ([]File, error) {
	if here.err != nil {
		if dir != "" && errors.Is(here.err, fs.ErrPermission) {
			info := func() (os.FileInfo, error) { return os.Lstat(filepath.Join(top, filepath.FromSlash(dir))) }
			if listed.dirs.find(top, dir, info) == "" {
				fmt.Fprintf(warn, "warning: skipping unreadable folder %s: %v\n", dir, here.err)
				return nil, nil
			}
		}
		return nil, here.err
	}

	// Listing folders is much of the time a walk takes, so those below that are
	// not ignored are listed several at a time. The rest stays in order.
	var names []string
	for _, de := range here.entries {
		if name := de.Name(); de.IsDir() && !inIgnored && !isRepository(name) && !ig.match(name, true) {
			names = append(names, name)
		}
	}
	ahead := make([]folder, len(names))
	_ = object.Each(len(names), func(i int) error {
		ahead[i] = readFolder(top, path.Join(dir, names[i]))
		return nil
	})

	var files []File
	for _, de := range here.entries {
		name := de.Name()
		var sub *folder // listed ahead
		if len(names) > 0 && names[0] == name {
			sub, names, ahead = &ahead[0], names[1:], ahead[1:]
		}
		if isRepository(name) {
			continue
		}
		rel := name
		if dir != "" {
			rel = dir + "/" + name
		}
		// An interrupted init leaves such a folder. One with listed files in it is
		// somebody's own.
		if de.IsDir() && strings.HasPrefix(name, ".grove-init-") && listed.dirs.find(top, rel, de.Info) == "" {
			continue
		}
		// A name Grove cannot store would stop add after it had stored the rest.
		if object.ValidateEntryName(name) != nil {
			if !inIgnored && !ig.match(name, de.IsDir()) {
				fmt.Fprintf(warn, "warning: skipping unsafe name %q\n", rel)
			}
			continue
		}
		ignored := inIgnored || ig.match(name, de.IsDir())

		if de.IsDir() {
			hasListed := listed.dirs.find(top, rel, de.Info) != ""
			// An ignored folder is only worth reading for the listed files in it.
			if ignored && !hasListed {
				continue
			}
			if sub == nil {
				listing := readFolder(top, rel)
				sub = &listing
			}
			if stopUntracked && !hasListed {
				found, err := hasUntrackedFile(top, rel, *sub, ig, warn)
				if err != nil {
					return nil, err
				}
				if found {
					files = append(files, File{Path: rel + "/"})
				}
				continue
			}
			inside, err := walk(top, rel, *sub, ig, listed, warn, ignored, stopUntracked)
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
				info, err := de.Info()
				if err != nil {
					return nil, err
				}
				file.Info = info
			}
			files = append(files, file)
		}
	}
	return files, nil
}

// hasUntrackedFile reports whether an untracked folder contains at least one
// non-ignored regular file, stopping as soon as one is found.
func hasUntrackedFile(top, dir string, here folder, ig Ignore, warn io.Writer) (bool, error) {
	if here.err != nil {
		if errors.Is(here.err, fs.ErrPermission) {
			fmt.Fprintf(warn, "warning: skipping unreadable folder %s: %v\n", dir, here.err)
			return false, nil
		}
		return false, here.err
	}
	var subdirs []string
	for _, de := range here.entries {
		name := de.Name()
		if isRepository(name) {
			continue
		}
		if de.IsDir() && strings.HasPrefix(name, ".grove-init-") {
			continue
		}
		if object.ValidateEntryName(name) != nil {
			continue
		}
		if ig.match(name, de.IsDir()) {
			continue
		}
		if de.IsDir() {
			subdirs = append(subdirs, dir+"/"+name)
			continue
		}
		if de.Type().IsRegular() {
			return true, nil
		}
	}
	for _, sub := range subdirs {
		found, err := hasUntrackedFile(top, sub, readFolder(top, sub), ig, warn)
		if err != nil || found {
			return found, err
		}
	}
	return false, nil
}
