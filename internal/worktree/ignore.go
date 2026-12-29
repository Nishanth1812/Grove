package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"
)

// IgnoreFile is the file at the top of a project that lists what not to track.
const IgnoreFile = ".groveignore"

// Ignore holds the patterns of a project's ignore file. Each pattern is matched
// against single names: * and ? stand for characters, [a-z] for a set of them,
// and a backslash escapes. The zero value ignores nothing.
type Ignore struct {
	patterns []pattern
}

type pattern struct {
	name    *regexp.Regexp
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
		line = trimSpaces(strings.TrimRight(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		glob, dirOnly := strings.CutSuffix(line, "/")
		name, err := compile(glob)
		if err != nil || glob == "" || strings.HasPrefix(glob, "!") || strings.Contains(glob, "/") {
			fmt.Fprintf(warn, "warning: %s: unsupported line %q ignores nothing; use a file or folder name\n", IgnoreFile, line)
			continue
		}
		ig.patterns = append(ig.patterns, pattern{name, dirOnly})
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
		if p.name.MatchString(name) {
			return true
		}
	}
	return false
}

// trimSpaces drops trailing spaces, except one escaped with a backslash.
func trimSpaces(line string) string {
	end := len(strings.TrimRight(line, " "))
	slashes := end - len(strings.TrimRight(line[:end], `\`))
	if end < len(line) && slashes%2 == 1 {
		end++
	}
	return line[:end]
}

// compile turns a name pattern into a regular expression. Matching it without
// letter case, as Git does on Windows and macOS, then works for [ ] sets too.
func compile(glob string) (*regexp.Regexp, error) {
	if _, err := path.Match(glob, ""); err != nil {
		return nil, err
	}
	expr := "(?s)^"
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		expr = "(?is)^"
	}
	inSet := false
	for i := 0; i < len(glob); i++ {
		c := glob[i : i+1] // bytes of a longer character pass through unchanged
		switch {
		case c == `\` && i+1 < len(glob):
			i++
			if c = glob[i : i+1]; c == "-" {
				expr += `\-` // QuoteMeta leaves it, but in a set it means a range
			} else {
				expr += regexp.QuoteMeta(c)
			}
		case inSet:
			// A named class such as [:digit:] is the same in Go's syntax.
			if strings.HasPrefix(glob[i:], "[:") {
				if end := strings.Index(glob[i:], ":]"); end > 0 {
					expr += glob[i : i+end+2]
					i += end + 1
					continue
				}
			}
			inSet = c != "]"
			if c == "-" || c == "]" {
				expr += c
			} else {
				expr += regexp.QuoteMeta(c)
			}
		case c == "[":
			inSet = true
			expr += c
			// Git writes "not these" as [!...] or [^...].
			if strings.HasPrefix(glob[i+1:], "^") || strings.HasPrefix(glob[i+1:], "!") {
				i++
				expr += "^"
			}
		case c == "*":
			expr += ".*"
		case c == "?":
			expr += "."
		default:
			expr += regexp.QuoteMeta(c)
		}
	}
	return regexp.Compile(expr + "$")
}
