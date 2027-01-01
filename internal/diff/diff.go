// Package diff works out how one version of a file became another, line by
// line.
package diff

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// Line is one line of a comparison: ' ' for kept, '-' for removed or '+' for
// added. Text keeps its newline, so that a missing one shows.
type Line struct {
	Op   byte
	Text string
}

// Lines compares two files and returns the lines of both in order, with the
// removed lines of a change before the added ones.
func Lines(old, new []byte) []Line {
	a, b := split(old), split(new)
	// Lines are numbered, equal ones alike, so that comparing them is cheap.
	numbers := make(map[string]int, len(a))
	number := func(lines []string) []int {
		out := make([]int, len(lines))
		for i, line := range lines {
			n, ok := numbers[line]
			if !ok {
				n = len(numbers)
				numbers[line] = n
			}
			out[i] = n
		}
		return out
	}
	x, y := number(a), number(b)
	gone, came := changes(x, y, len(numbers))

	out := make([]Line, 0, max(len(a), len(b)))
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && gone[i]:
			out = append(out, Line{'-', a[i]})
			i++
		case j < len(b) && came[j]:
			out = append(out, Line{'+', b[j]})
			j++
		default:
			out = append(out, Line{' ', a[i]})
			i, j = i+1, j+1
		}
	}
	return out
}

// split cuts data after each newline.
func split(data []byte) []string {
	lines := strings.SplitAfter(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// changes marks the lines of x that were removed and those of y that were
// added. The rest pair up in order.
// Lines are numbered below count.
func changes(x, y []int, count int) (gone, came []bool) {
	gone, came = make([]bool, len(x)), make([]bool, len(y))
	// A line the other file does not have is changed, whatever else is. Leaving
	// those out makes files with little in common quick.
	only := func(lines, other []int, changed []bool) (kept, at []int) {
		has := make([]bool, count)
		for _, n := range other {
			has[n] = true
		}
		for i, n := range lines {
			if has[n] {
				kept, at = append(kept, n), append(at, i)
			} else {
				changed[i] = true
			}
		}
		return kept, at
	}
	a, atA := only(x, y, gone)
	b, atB := only(y, x, came)

	m := myers{gone: make([]bool, len(a)), came: make([]bool, len(b))}
	size := len(a) + len(b) + 4
	m.forward, m.backward = make([]int, size), make([]int, size)
	m.mark(a, b, 0, 0)
	for i, changed := range m.gone {
		gone[atA[i]] = changed
	}
	for j, changed := range m.came {
		came[atB[j]] = changed
	}
	compact(x, gone, came)
	compact(y, came, gone)
	return gone, came
}

// myers is Myers' comparison in linear space: find a run of equal lines in the
// middle of a shortest way from one file to the other, then do the same before
// and after it.
type myers struct {
	gone, came        []bool
	forward, backward []int // furthest line reached on each diagonal
}

// mark compares a with b, which start at i and j in the whole.
func (m *myers) mark(a, b []int, i, j int) {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b, i, j = a[1:], b[1:], i+1, j+1
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a) == 0 || len(b) == 0 {
		for k := range a {
			m.gone[i+k] = true
		}
		for k := range b {
			m.came[j+k] = true
		}
		return
	}
	x, y, u, v := m.middle(a, b)
	m.mark(a[:x], b[:y], i, j)
	m.mark(a[u:], b[v:], i+u, j+v)
}

// middle searches from both ends at once until the two meet, and returns the
// equal run they meet on: a[x:u] is b[y:v].
//
// A search that goes on too long, as between two large files in different
// orders, stops at the furthest it has reached, as Git's does. The result is
// then still right but may show more lines than it must.
func (m *myers) middle(a, b []int) (x, y, u, v int) {
	n, k := len(a), len(b)
	delta := n - k
	limit := (n + k + 1) / 2
	mid := limit + 1 // where diagonal 0 sits
	forward, backward := m.forward, m.backward
	forward[mid+1], backward[mid+1] = 0, 0
	tooFar := max(256, int(math.Sqrt(float64(n+k))))
	// furthest extends the search by one change on diagonal d, then along the
	// equal lines that follow. It counts from the start, or from the end.
	furthest := func(reached []int, d, changes int, fromEnd bool) (x0, y0, x, y int) {
		if d == -changes || (d != changes && reached[mid+d-1] < reached[mid+d+1]) {
			x = reached[mid+d+1]
		} else {
			x = reached[mid+d-1] + 1
		}
		y = x - d
		x0, y0 = x, y
		for x < n && y < k {
			i, j := x, y
			if fromEnd {
				i, j = n-1-x, k-1-y
			}
			if a[i] != b[j] {
				break
			}
			x, y = x+1, y+1
		}
		reached[mid+d] = x
		return x0, y0, x, y
	}
	for changes := 0; changes <= limit; changes++ {
		if changes == tooFar {
			// Split where the search from the start got furthest.
			bx, by := 0, 0
			for d := 1 - changes; d < changes; d += 2 {
				px := forward[mid+d]
				if py := px - d; px <= n && py >= 0 && py <= k && px+py > bx+by && px+py < n+k {
					bx, by = px, py
				}
			}
			if bx+by > 0 {
				return bx, by, bx, by
			}
		}
		// From the high diagonal down here, and from the low one up below, as
		// Git does: of two smallest changes it then finds the one Git would.
		for d := changes; d >= -changes; d -= 2 {
			x0, y0, x, y := furthest(forward, d, changes, false)
			other := delta - d // the same diagonal, counted from the end
			if delta%2 != 0 && other > -changes && other < changes && x <= n && y <= k && x+backward[mid+other] >= n {
				return x0, y0, x, y
			}
		}
		for d := -changes; d <= changes; d += 2 {
			x0, y0, x, y := furthest(backward, d, changes, true)
			other := delta - d
			if delta%2 == 0 && other >= -changes && other <= changes && x <= n && y <= k && x+forward[mid+other] >= n {
				return n - x, k - y, n - x0, k - y0
			}
		}
	}
	panic("diff: the two searches never met")
}

// run is a stretch of changed lines. Between two unchanged lines that follow
// each other it is empty.
type run struct{ start, end int }

func (g *run) grow(changed []bool) {
	for g.end = g.start; g.end < len(changed) && changed[g.end]; g.end++ {
	}
}

// next moves to the run after the following unchanged line.
func (g *run) next(changed []bool) bool {
	if g.end == len(changed) {
		return false
	}
	g.start = g.end + 1
	g.grow(changed)
	return true
}

// previous moves to the run before the preceding unchanged line.
func (g *run) previous(changed []bool) {
	g.end = max(g.start-1, 0)
	for g.start = g.end; g.start > 0 && changed[g.start-1]; g.start-- {
	}
}

// down moves a run one line later, if that says the same: the line it leaves
// equals the line it takes. It takes in any run it then touches.
func (g *run) down(lines []int, changed []bool) bool {
	if g.end == len(lines) || lines[g.start] != lines[g.end] {
		return false
	}
	changed[g.start], changed[g.end] = false, true
	g.start, g.end = g.start+1, g.end+1
	for g.end < len(changed) && changed[g.end] {
		g.end++
	}
	return true
}

// up is down the other way.
func (g *run) up(lines []int, changed []bool) bool {
	if g.start == 0 || lines[g.start-1] != lines[g.end-1] {
		return false
	}
	g.start, g.end = g.start-1, g.end-1
	changed[g.start], changed[g.end] = true, false
	for g.start > 0 && changed[g.start-1] {
		g.start--
	}
	return true
}

// compact moves the changed runs of one file to where Git shows them. Where
// equal lines leave a choice, runs that can meet are joined, a run goes beside
// the change in the other file that it replaces, and otherwise as low as it
// can.
func compact(lines []int, changed, other []bool) {
	var g, o run // o follows g through the unchanged lines of the other file
	g.grow(changed)
	o.grow(other)
	for {
		if g.end > g.start {
			var highest, beside int
			for size := 0; size != g.end-g.start; { // until it joins no more
				size = g.end - g.start
				for g.up(lines, changed) {
					o.previous(other)
				}
				highest, beside = g.end, -1
				if o.end > o.start {
					beside = g.end
				}
				for g.down(lines, changed) {
					o.next(other)
					if o.end > o.start {
						beside = g.end
					}
				}
			}
			if g.end != highest && beside >= 0 {
				for o.end == o.start {
					g.up(lines, changed)
					o.previous(other)
				}
			}
		}
		if !g.next(changed) {
			return
		}
		o.next(other)
	}
}

// context is how many unchanged lines are shown around a change.
const context = 3

// Hunks writes the changed parts of a comparison as Git does: each group of
// changes under a line saying where it is in both files. It writes nothing for
// files that are the same.
func Hunks(w io.Writer, lines []Line) error {
	old, new := 0, 0 // lines of each file before lines[done]
	done := 0
	for start := 0; start < len(lines); start++ {
		if lines[start].Op == ' ' {
			continue
		}
		// Take in every later change that is near enough to share context.
		last := start
		for i := start + 1; i < len(lines) && i-last <= 2*context+1; i++ {
			if lines[i].Op != ' ' {
				last = i
			}
		}
		from, to := max(start-context, 0), min(last+context+1, len(lines))
		for ; done < from; done++ {
			old, new = old+1, new+1 // only unchanged lines lie between hunks
		}
		var removed, added int
		for _, l := range lines[from:to] {
			if l.Op != '+' {
				removed++
			}
			if l.Op != '-' {
				added++
			}
		}
		if _, err := fmt.Fprintf(w, "@@ -%s +%s @@\n", span(old, removed), span(new, added)); err != nil {
			return err
		}
		var op [1]byte
		for _, l := range lines[from:to] {
			op[0] = l.Op
			if _, err := w.Write(op[:]); err != nil {
				return err
			}
			if _, err := io.WriteString(w, l.Text); err != nil {
				return err
			}
			if !strings.HasSuffix(l.Text, "\n") {
				if _, err := io.WriteString(w, "\n\\ No newline at end of file\n"); err != nil {
					return err
				}
			}
		}
		old, new, done = old+removed, new+added, to
		start = to - 1
	}
	return nil
}

// span names count lines that follow the first before lines, as "start,count".
func span(before, count int) string {
	switch count {
	case 0:
		return fmt.Sprintf("%d,0", before) // the line it comes after
	case 1:
		return strconv.Itoa(before + 1)
	}
	return fmt.Sprintf("%d,%d", before+1, count)
}

// Side is one version of a file. The zero value means there is no file.
type Side struct {
	Mode, ID string
	Data     []byte
}

// File writes how a file changed, under the headers Git uses. aName and bName
// are its two names as they are to be shown, such as a/x and b/x. It writes
// nothing if the two versions are the same.
func File(w io.Writer, aName, bName string, old, new Side) error {
	if old.Mode == new.Mode && old.ID == new.ID {
		return nil
	}
	if _, err := fmt.Fprintf(w, "diff --git %s %s\n", aName, bName); err != nil {
		return err
	}
	// An ID is shortened to 7 digits, and all zeros stands for no file.
	short := func(s Side) string {
		if s.Mode == "" {
			return "0000000"
		}
		return s.ID[:7]
	}
	mode := ""
	switch {
	case old.Mode == "":
		if _, err := fmt.Fprintf(w, "new file mode %s\n", new.Mode); err != nil {
			return err
		}
	case new.Mode == "":
		if _, err := fmt.Fprintf(w, "deleted file mode %s\n", old.Mode); err != nil {
			return err
		}
	case old.Mode != new.Mode:
		if _, err := fmt.Fprintf(w, "old mode %s\nnew mode %s\n", old.Mode, new.Mode); err != nil {
			return err
		}
	default:
		mode = " " + old.Mode
	}
	if old.ID != new.ID {
		if _, err := fmt.Fprintf(w, "index %s..%s%s\n", short(old), short(new), mode); err != nil {
			return err
		}
	}
	if old.Mode == "" {
		aName = "/dev/null"
	}
	if new.Mode == "" {
		bName = "/dev/null"
	}
	switch {
	case bytes.Equal(old.Data, new.Data):
		return nil
	case binary(old.Data) || binary(new.Data):
		_, err := fmt.Fprintf(w, "Binary files %s and %s differ\n", aName, bName)
		return err
	default:
		// Git ends a name that has a space with a tab, to show where it stops.
		end := func(name string) string {
			if strings.Contains(name, " ") {
				return name + "\t"
			}
			return name
		}
		if _, err := fmt.Fprintf(w, "--- %s\n+++ %s\n", end(aName), end(bName)); err != nil {
			return err
		}
		return Hunks(w, Lines(old.Data, new.Data))
	}
}

// binary says, as Git does, that a file with a zero byte near its start is not
// text.
func binary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}
