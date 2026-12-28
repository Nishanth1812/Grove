package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// IgnoreFile is the file at the top of a project that lists what not to track.
const IgnoreFile = ".groveignore"

// Ignore holds the patterns of a project's ignore file. Each pattern is matched
// against single names. The zero value ignores nothing.
type Ignore struct {
	patterns []pattern
}

type pattern struct {
	glob    string
	dirOnly bool // written with a trailing slash
}

// ReadIgnore loads the ignore file of the project at top, if it has one. Lines
// it cannot honour are reported to warn, so that nobody thinks a file is hidden
// when it is not.
func ReadIgnore(top string, warn io.Writer) (Ignore, error) {
	file := filepath.Join(top, IgnoreFile)
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return Ignore{}, nil
	}
	if err != nil {
		return Ignore{}, err
	}
	// A link could bring in a file from outside the project.
	if !info.Mode().IsRegular() {
		return Ignore{}, fmt.Errorf("%s is not a regular file", file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return Ignore{}, err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return Ignore{}, fmt.Errorf("%s is not UTF-8 text; save it as UTF-8", file)
	}

	var ig Ignore
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		line = strings.TrimRight(line, " \r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		glob, dirOnly := strings.CutSuffix(line, "/")
		if _, err := path.Match(glob, ""); err != nil || glob == "" || strings.HasPrefix(glob, "!") || strings.Contains(glob, "/") {
			fmt.Fprintf(warn, "warning: %s: unsupported line %q ignores nothing; use a file or folder name\n", IgnoreFile, line)
			continue
		}
		ig.patterns = append(ig.patterns, pattern{glob, dirOnly})
	}
	return ig, nil
}

// Ignored reports whether the slash path rel, or a folder that holds it,
// matches the ignore file.
func (ig Ignore) Ignored(rel string, isDir bool) bool {
	if rel == "" {
		return false
	}
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		if ig.match(part, isDir || i < len(parts)-1) {
			return true
		}
	}
	return false
}

func (ig Ignore) match(name string, isDir bool) bool {
	for _, p := range ig.patterns {
		if p.dirOnly && !isDir {
			continue
		}
		// Both ways, because lowering a range such as [Z-a] can empty it.
		exact, _ := path.Match(p.glob, name)
		folded, _ := path.Match(foldCase(p.glob), foldCase(name))
		if exact || folded {
			return true
		}
	}
	return false
}

// foldCase makes names compare without letter case where file systems usually
// ignore it, as Git does there.
func foldCase(s string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(s)
	}
	return s
}
