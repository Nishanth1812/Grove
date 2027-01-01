package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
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

	// Running the expression is slow, so names are first held against the plain
	// text every match starts and ends with. For a pattern with no wildcard, or
	// only one *, that settles it. Without letter case they are in lower case.
	head, tail    string
	plain, anyMid bool
}

// IgnoreAll hides every untracked file, to compare only what is listed.
func IgnoreAll() Ignore { return Ignore{[]pattern{{name: regexp.MustCompile("")}}} }

// foldsNames says that patterns are matched without letter case, as Git does on
// Windows and macOS.
const foldsNames = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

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
		ig.patterns = append(ig.patterns, newPattern(glob, name, dirOnly))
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
	// Beyond ASCII, letters that differ only in case are left to the expression.
	byText, low := true, name
	if foldsNames {
		if byText = isASCII(name); byText {
			low = strings.ToLower(name)
		}
	}
	for _, p := range ig.patterns {
		if p.dirOnly && !isDir {
			continue
		}
		if byText {
			if len(low) < len(p.head)+len(p.tail) || !strings.HasPrefix(low, p.head) || !strings.HasSuffix(low, p.tail) {
				continue
			}
			if p.plain {
				if p.anyMid || len(low) == len(p.head) {
					return true
				}
				continue
			}
		}
		if p.name.MatchString(name) {
			return true
		}
	}
	return false
}

// newPattern adds to a compiled glob what match can tell from its text alone.
func newPattern(glob string, name *regexp.Regexp, dirOnly bool) pattern {
	p := pattern{name: name, dirOnly: dirOnly}
	if !isASCII(glob) {
		return p
	}
	if foldsNames {
		glob = strings.ToLower(glob)
	}
	first := strings.IndexAny(glob, `*?[\`)
	if first < 0 {
		p.head, p.plain = glob, true
		return p
	}
	// After the last of these no set or escape is open, so the rest is itself.
	p.head, p.tail = glob[:first], glob[strings.LastIndexAny(glob, `*?[]\`)+1:]
	p.plain = glob == p.head+"*"+p.tail
	p.anyMid = p.plain
	return p
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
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
	expr := "(?s)^"
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		expr = "(?is)^"
	}
	for i := 0; i < len(glob); i++ {
		switch c := glob[i : i+1]; c { // bytes of a longer character pass through unchanged
		case `\`:
			if i++; i == len(glob) {
				return nil, errors.New("nothing after the backslash")
			}
			expr += literal(glob[i : i+1])
		case "[":
			set, end, err := compileSet(glob, i)
			if err != nil {
				return nil, err
			}
			expr, i = expr+set, end
		case "*":
			expr += ".*"
		case "?":
			expr += "."
		default:
			expr += literal(c)
		}
	}
	return regexp.Compile(expr + "$")
}

// literal matches one byte of a name. QuoteMeta leaves "-", which in a set
// would mean a range.
func literal(c string) string {
	if c == "-" {
		return `\-`
	}
	return regexp.QuoteMeta(c)
}

// compileSet turns the [ ] set opening at glob[i] into Go's syntax, reading it
// as Git does, and returns where it ends.
func compileSet(glob string, i int) (string, int, error) {
	expr := "["
	i++
	// Git writes "not these" as [!...] or [^...].
	if i < len(glob) && (glob[i] == '!' || glob[i] == '^') {
		expr += "^"
		i++
	}
	ranged := false // the item before can start a range
	var low byte
	for first := true; i < len(glob); i, first = i+1, false {
		switch c := glob[i]; {
		case c == ']' && !first: // a ] right at the start is one of the set
			return expr + "]", i, nil
		case c == '-' && ranged && i+1 < len(glob) && glob[i+1] != ']':
			if i++; glob[i] == '\\' && i+1 < len(glob) {
				i++
			}
			if glob[i] >= low { // as in Git, a backwards range holds nothing
				expr += "-" + literal(glob[i:i+1])
			}
			ranged = false
			continue
		case c == '[' && strings.HasPrefix(glob[i+1:], ":"):
			// A named class such as [:digit:] is the same in Go's syntax.
			// Without the closing ":]" the [ is only itself.
			if end := strings.IndexByte(glob[i+2:], ']'); end > 0 && glob[i+1+end] == ':' {
				expr += glob[i : i+3+end]
				i += 2 + end
				ranged = false
				continue
			}
			expr += `\[`
		case c == '\\' && i+1 < len(glob):
			i++
			expr += literal(glob[i : i+1])
		default:
			expr += literal(glob[i : i+1])
		}
		ranged, low = true, glob[i]
	}
	return "", 0, errors.New("[ without ]")
}
