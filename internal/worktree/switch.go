package worktree

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/Nishanth1812/grove/internal/index"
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
