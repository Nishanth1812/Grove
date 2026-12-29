package diff_test

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/diff"
)

// sides puts a comparison back into the two files and counts the kept lines.
func sides(lines []diff.Line) (old, new string, kept int) {
	for _, l := range lines {
		if l.Op != '+' {
			old += l.Text
		}
		if l.Op != '-' {
			new += l.Text
		}
		if l.Op == ' ' {
			kept++
		}
	}
	return old, new, kept
}

// longest is the textbook table for the longest run of lines two files share.
func longest(a, b []string) int {
	table := make([][]int, len(a)+1)
	for i := range table {
		table[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i][j] = table[i+1][j+1] + 1
			} else {
				table[i][j] = max(table[i+1][j], table[i][j+1])
			}
		}
	}
	return table[0][0]
}

func TestLines(t *testing.T) {
	for _, c := range []struct{ old, new, want string }{
		{"", "", ""},
		{"", "a\n", "+a\n"},
		{"a\n", "", "-a\n"},
		{"a\nb\n", "a\nb\n", " a\n b\n"},
		{"a\nb\nc\n", "a\nx\nc\n", " a\n-b\n+x\n c\n"},
		{"a\n", "a", "-a\n+a"},
		{"a\r\nb\n", "a\nb\n", "-a\r\n+a\n b\n"},
		// A line that moved is removed in one place and added in another.
		{"m\na\nb\n", "a\nb\nm\n", "-m\n a\n b\n+m\n"},
		// Where either of two equal lines could be the new one, it is the later.
		{"a\n}\n", "a\n}\nb\n}\n", " a\n }\n+b\n+}\n"},
	} {
		var got strings.Builder
		for _, l := range diff.Lines([]byte(c.old), []byte(c.new)) {
			got.WriteByte(l.Op)
			got.WriteString(l.Text)
		}
		if got.String() != c.want {
			t.Errorf("%q to %q: got %q, want %q", c.old, c.new, got.String(), c.want)
		}
	}
}

// Whatever the files, the comparison must rebuild both and keep as many lines
// as can be kept.
func TestLinesKeepsAsMuchAsPossible(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	file := func() []string {
		lines := make([]string, r.IntN(30))
		for i := range lines {
			lines[i] = string(rune('a'+r.IntN(1+r.IntN(8)))) + "\n"
		}
		return lines
	}
	for range 5000 {
		a, b := file(), file()
		old, new := strings.Join(a, ""), strings.Join(b, "")
		gotOld, gotNew, kept := sides(diff.Lines([]byte(old), []byte(new)))
		if gotOld != old || gotNew != new {
			t.Fatalf("%q to %q rebuilt as %q and %q", old, new, gotOld, gotNew)
		}
		if want := longest(a, b); kept != want {
			t.Fatalf("%q to %q keeps %d lines, could keep %d", old, new, kept, want)
		}
	}
}

// Files that differ a great deal are not searched for the smallest change, which
// can take minutes. What is shown must still rebuild both.
func TestLinesStopsSearchingWhenFilesDifferGreatly(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for _, words := range []int{2, 40, 4000} {
		file := func() []string {
			lines := make([]string, 3000)
			for i := range lines {
				lines[i] = strconv.Itoa(r.IntN(words)) + "\n"
			}
			return lines
		}
		a, b := file(), file()
		old, new := strings.Join(a, ""), strings.Join(b, "")
		gotOld, gotNew, kept := sides(diff.Lines([]byte(old), []byte(new)))
		if gotOld != old || gotNew != new {
			t.Fatalf("%d words: the files were not rebuilt", words)
		}
		// Keeping as much as possible would mean the search went all the way.
		if best := longest(a, b); words > 2 && kept >= best {
			t.Errorf("%d words: kept %d of a possible %d, so the search never stopped", words, kept, best)
		}
	}
}
