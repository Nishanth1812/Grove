package diff_test

import (
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/diff"
	"github.com/Nishanth1812/grove/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

// regexpFunctionNames finds the line of code Git names after the @@ signs.
var regexpFunctionNames = regexp.MustCompile(`(?m)^(@@[^@\n]*@@).*$`)

// gitHunks is what Git prints for two files, from the first hunk on and without
// the line of code it names after the @@ signs.
func gitHunks(e *testutil.Env, old, new string) string {
	e.T.Helper()
	e.WriteFile("old", []byte(old))
	e.WriteFile("new", []byte(new))
	out := e.RunGit("diff", "--no-index", "--no-indent-heuristic", "old", "new").Stdout
	_, hunks, found := strings.Cut(out, "\n@@")
	if !found {
		return ""
	}
	return regexpFunctionNames.ReplaceAllString("@@"+hunks, "$1")
}

func hunks(t *testing.T, old, new string) string {
	t.Helper()
	var out strings.Builder
	if err := diff.Hunks(&out, diff.Lines([]byte(old), []byte(new))); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// numbered is n different lines, with the listed ones replaced.
func numbered(n int, changed map[int]string) string {
	var out strings.Builder
	for i := 1; i <= n; i++ {
		if line, ok := changed[i]; ok {
			out.WriteString(line)
		} else {
			out.WriteString("line " + string(rune('A'+i)) + "\n")
		}
	}
	return out.String()
}

func TestHunksMatchGit(t *testing.T) {
	e := testutil.New(t)
	for name, c := range map[string][2]string{
		"same":                 {"a\nb\n", "a\nb\n"},
		"added in the middle":  {numbered(10, nil), numbered(10, map[int]string{5: "x\ny\n"})},
		"removed at the start": {numbered(10, nil), numbered(10, map[int]string{1: "", 2: ""})},
		"changed at the end":   {numbered(10, nil), numbered(10, map[int]string{10: "x\n"})},
		"far apart":            {numbered(30, nil), numbered(30, map[int]string{3: "x\n", 25: "y\n"})},
		"six lines apart":      {numbered(20, nil), numbered(20, map[int]string{3: "x\n", 10: "y\n"})},
		"seven lines apart":    {numbered(20, nil), numbered(20, map[int]string{3: "x\n", 11: "y\n"})},
		"from empty":           {"", "a\nb\n"},
		"to empty":             {"a\nb\n", ""},
		"one line":             {"a\n", "b\n"},
		"no final newline":     {"a\nb", "a\nc"},
		"gains a newline":      {"a\nb", "a\nb\n"},
		"loses a newline":      {"a\nb\n", "a\nb"},
		"neither has one, far": {numbered(10, nil) + "end", "x\n" + numbered(10, nil) + "end"},
		"Windows line endings": {"a\r\nb\r\n", "a\r\nc\r\n"},
		// Which of two equal lines changed: Git brings changes together.
		"joins the earlier change": {"\na\na\n", "a\n"},
		"sits by what it replaced": {"u1\nu2\nu3\n\n", "u1\n\n\n"},
		"a type turned alias":      {"type Note string\n\nfunc (n Note) Signal() {}\n\nfunc (n Note) String() string {\n\treturn string(n)\n}\n", "type Note = syscall.Note\n"},
	} {
		if got, want := hunks(t, c[0], c[1]), gitHunks(e, c[0], c[1]); got != want {
			t.Errorf("%s:\ngrove:\n%sgit:\n%s", name, got, want)
		}
	}
}

// Git may place a change elsewhere when lines repeat, but with all lines
// different the two must print exactly the same.
func TestHunksOfRandomEditsMatchGit(t *testing.T) {
	e := testutil.New(t)
	r := rand.New(rand.NewPCG(3, 4))
	next := 0
	line := func() string {
		next++
		return "line " + strconv.Itoa(next) + "\n"
	}
	for range 40 {
		var old, new []string
		for range r.IntN(60) {
			old = append(old, line())
		}
		for _, l := range old {
			switch r.IntN(10) {
			case 0: // removed
			case 1:
				new = append(new, line())
			case 2:
				new = append(new, l, line())
			default:
				new = append(new, l)
			}
		}
		a, b := strings.Join(old, ""), strings.Join(new, "")
		if got, want := hunks(t, a, b), gitHunks(e, a, b); got != want {
			t.Fatalf("%q to %q:\ngrove:\n%sgit:\n%s", a, b, got, want)
		}
	}
}

// With repeated lines there are many smallest changes. Git's must be shown.
func TestHunksOfRepeatedLinesMatchGit(t *testing.T) {
	e := testutil.New(t)
	r := rand.New(rand.NewPCG(9, 10))
	for range 60 {
		kinds := 2 + r.IntN(5)
		line := func() string { return strconv.Itoa(r.IntN(kinds)) + "\n" }
		var old, new []string
		for range r.IntN(20) {
			old = append(old, line())
		}
		for _, l := range old {
			switch r.IntN(8) {
			case 0: // removed
			case 1:
				new = append(new, line())
			case 2:
				new = append(new, l, line())
			default:
				new = append(new, l)
			}
		}
		a, b := strings.Join(old, ""), strings.Join(new, "")
		if got, want := hunks(t, a, b), gitHunks(e, a, b); got != want {
			t.Fatalf("%q to %q:\ngrove:\n%sgit:\n%s", a, b, got, want)
		}
	}
}
