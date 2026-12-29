package merge_test

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

var labels = merge.Labels{Ours: "HEAD", Base: "abc1234", Theirs: "side"}

// check compares a merge of three files with what "git merge-file" makes of
// them.
func check(e *testutil.Env, name, base, ours, theirs string) {
	e.T.Helper()
	e.WriteFile("base", []byte(base))
	e.WriteFile("ours", []byte(ours))
	e.WriteFile("theirs", []byte(theirs))
	git := e.RunGit("-c", "core.autocrlf=false", "merge-file", "-p", "--diff3",
		"-L", labels.Ours, "-L", labels.Base, "-L", labels.Theirs, "ours", "base", "theirs")
	got, conflicted := merge.Lines([]byte(base), []byte(ours), []byte(theirs), labels)
	if string(got) != git.Stdout || conflicted != (git.ExitCode > 0) {
		e.T.Errorf("%s:\nbase %q\nours %q\ntheirs %q\ngrove (%v) %q\ngit   (%d) %q",
			name, base, ours, theirs, conflicted, got, git.ExitCode, git.Stdout)
	}
}

func TestLinesMatchesGit(t *testing.T) {
	e := testutil.New(t)
	const base = "a\nb\nc\nd\ne\n"
	for name, c := range map[string][3]string{
		"only ours":          {base, "a\nB\nc\nd\ne\n", base},
		"only theirs":        {base, base, "a\nb\nc\nD\ne\n"},
		"apart":              {base, "A\nb\nc\nd\ne\n", "a\nb\nc\nd\nE\n"},
		"the same change":    {base, "a\nB\nc\nd\ne\n", "a\nB\nc\nd\ne\n"},
		"the same line":      {base, "a\nmine\nc\nd\ne\n", "a\nother\nc\nd\ne\n"},
		"lines that touch":   {base, "a\nB\nc\nd\ne\n", "a\nb\nC\nd\ne\n"},
		"overlapping":        {base, "a\nx\nd\ne\n", "a\nb\ny\ne\n"},
		"delete and edit":    {base, "a\nc\nd\ne\n", "a\nB\nc\nd\ne\n"},
		"both add at an end": {base, base + "x\n", base + "y\n"},
		"added on both":      {"", "x\ny\n", "x\nz\n"},
		"no final newline":   {"a\nb", "a\nB", "a\nbee"},
		"one gains newline":  {"a\nb", "a\nb\n", "A\nb"},
		"Windows endings":    {"a\r\nb\r\nc\r\n", "a\r\nmine\r\nc\r\n", "a\r\nother\r\nc\r\n"},
		"two conflicts":      {numbered(20, nil), numbered(20, map[int]string{2: "x\n", 15: "y\n"}), numbered(20, map[int]string{2: "p\n", 15: "q\n"})},
	} {
		check(e, name, c[0], c[1], c[2])
	}
}

// numbered is n different lines, with the listed ones replaced.
func numbered(n int, changed map[int]string) string {
	var out strings.Builder
	for i := 1; i <= n; i++ {
		if line, ok := changed[i]; ok {
			out.WriteString(line)
		} else {
			out.WriteString("line " + strconv.Itoa(i) + "\n")
		}
	}
	return out.String()
}

// With every line different, there is one way to see each side's changes, so
// the two must agree exactly.
func TestLinesOfRandomEditsMatchesGit(t *testing.T) {
	e := testutil.New(t)
	r := rand.New(rand.NewPCG(11, 12))
	next := 0
	line := func() string {
		next++
		return "new " + strconv.Itoa(next) + "\n"
	}
	edit := func(lines []string) string {
		var out []string
		for _, l := range lines {
			switch r.IntN(12) {
			case 0: // removed
			case 1:
				out = append(out, line())
			case 2:
				out = append(out, l, line())
			default:
				out = append(out, l)
			}
		}
		return strings.Join(out, "")
	}
	for i := range 60 {
		var base []string
		for range r.IntN(30) {
			base = append(base, line())
		}
		check(e, strconv.Itoa(i), strings.Join(base, ""), edit(base), edit(base))
		if t.Failed() {
			return
		}
	}
}

// Repeated lines leave many ways to see a change. Git's way must be picked, or
// a merge comes out clean where Git conflicts, or the other way round.
func TestLinesOfRepeatedLinesMatchesGit(t *testing.T) {
	e := testutil.New(t)
	check(e, "reviewed", "a\nb\na\n", "a\na\nb\na\n", "b\nb\na\nb\n")
	r := rand.New(rand.NewPCG(21, 22))
	for i := range 60 {
		kinds := 2 + r.IntN(5)
		line := func() string { return strconv.Itoa(r.IntN(kinds)) + "\n" }
		var base []string
		for range r.IntN(14) {
			base = append(base, line())
		}
		edit := func() string {
			var out []string
			for _, l := range base {
				switch r.IntN(8) {
				case 0: // removed
				case 1:
					out = append(out, line())
				case 2:
					out = append(out, l, line())
				default:
					out = append(out, l)
				}
			}
			return strings.Join(out, "")
		}
		check(e, strconv.Itoa(i), strings.Join(base, ""), edit(), edit())
		if t.Failed() {
			return
		}
	}
}
