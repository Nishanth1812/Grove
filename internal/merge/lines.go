package merge

import (
	"bytes"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/diff"
)

// Labels names the three versions beside the conflict markers.
type Labels struct {
	Ours, Base, Theirs string
	Extra              int // characters added to each marker
}

// Lines combines the changes that ours and theirs each made to base. Where both
// changed the same lines, or lines that touch, differently, all three versions
// are written between markers, as Git does in its diff3 style, and conflicted
// is true.
func Lines(base, ours, theirs []byte, labels Labels) (merged []byte, conflicted bool) {
	toOurs := diff.Lines(base, ours)
	var old []string // the lines of base
	for _, l := range toOurs {
		if l.Op != '+' {
			old = append(old, l.Text)
		}
	}
	a, b := changes(toOurs), changes(diff.Lines(base, theirs))

	// Markers end as the files' own lines do.
	eol := "\n"
	if first, _, ok := bytes.Cut(ours, []byte("\n")); ok && bytes.HasSuffix(first, []byte("\r")) {
		eol = "\r\n"
	}
	var out bytes.Buffer
	// version is base[from:to] as these changes leave it.
	version := func(from, to int, changed []change) string {
		var s strings.Builder
		for _, c := range changed {
			s.WriteString(strings.Join(old[from:c.from], ""))
			s.WriteString(strings.Join(c.lines, ""))
			from = c.to
		}
		s.WriteString(strings.Join(old[from:to], ""))
		return s.String()
	}
	mark := func(c string) string { return strings.Repeat(c, 7+labels.Extra) }
	block := func(marker, label, text string) {
		if label != "" {
			marker += " " + label
		}
		out.WriteString(marker + eol + text)
		if text != "" && !strings.HasSuffix(text, "\n") {
			out.WriteString(eol)
		}
	}

	done := 0 // lines of base already dealt with
	for len(a) > 0 || len(b) > 0 {
		var start int
		switch {
		case len(b) == 0 || len(a) > 0 && a[0].from <= b[0].from:
			start = a[0].from
		default:
			start = b[0].from
		}
		// Take in every change of either side that overlaps or touches.
		end, i, j := start, 0, 0
		for {
			if i < len(a) && a[i].from <= end {
				end = max(end, a[i].to)
				i++
			} else if j < len(b) && b[j].from <= end {
				end = max(end, b[j].to)
				j++
			} else {
				break
			}
		}
		out.WriteString(strings.Join(old[done:start], ""))
		mine, others := version(start, end, a[:i]), version(start, end, b[:j])
		switch {
		// Both sides making the very same changes is no conflict. Different
		// changes that happen to read alike still are one, as in Git.
		case j == 0 || slices.EqualFunc(a[:i], b[:j], change.equal):
			out.WriteString(mine)
		case i == 0:
			out.WriteString(others)
		default:
			conflicted = true
			block(mark("<"), labels.Ours, mine)
			block(mark("|"), labels.Base, strings.Join(old[start:end], ""))
			block(mark("="), "", others)
			out.WriteString(mark(">") + " " + labels.Theirs + eol)
		}
		done, a, b = end, a[i:], b[j:]
	}
	out.WriteString(strings.Join(old[done:], ""))
	return out.Bytes(), conflicted
}

// change replaces the lines from to to of the old file.
type change struct {
	from, to int
	lines    []string
}

func (c change) equal(d change) bool {
	return c.from == d.from && c.to == d.to && slices.Equal(c.lines, d.lines)
}

func changes(compared []diff.Line) []change {
	var out []change
	at, open := 0, false // at counts lines of the old file
	for _, l := range compared {
		if l.Op == ' ' {
			at, open = at+1, false
			continue
		}
		if !open {
			out, open = append(out, change{from: at, to: at}), true
		}
		c := &out[len(out)-1]
		if l.Op == '-' {
			at++
			c.to = at
		} else {
			c.lines = append(c.lines, l.Text)
		}
	}
	return out
}
