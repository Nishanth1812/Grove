package merge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// JSON combines key by key the changes that ours and theirs each made to base,
// by putting theirs into the text of ours. An array counts as one value. ok is
// false if this cannot be done, as when a version is not valid JSON, and the
// files are then for Lines alone. A non-empty clash says which key the two
// changed differently, and nothing is merged.
func JSON(base, ours, theirs []byte) (merged []byte, clash string, ok bool) {
	var v [3]*node
	for i, data := range [][]byte{base, ours, theirs} {
		if v[i], ok = parseJSON(data); !ok {
			return nil, "", false
		}
	}
	s := splicer{ours: ours, theirs: theirs, eol: "\n", unit: "  ",
		multiline: bytes.Contains(bytes.TrimSpace(ours), []byte("\n"))}
	if first, _, found := bytes.Cut(ours, []byte("\n")); found && bytes.HasSuffix(first, []byte("\r")) {
		s.eol = "\r\n"
	}
	for line := range bytes.Lines(ours) {
		if text := bytes.TrimLeft(line, " \t"); len(text) < len(line) && len(bytes.TrimSpace(text)) > 0 {
			s.unit = string(line[:len(line)-len(text)])
			break
		}
	}
	text, value, clash := s.merge(nil, v[0], v[1], v[2])
	if clash != "" {
		return nil, clash, true
	}
	merged = slices.Concat(ours[:v[1].start], text, ours[v[1].end:])
	// The text has to read back as exactly the values merged.
	if back, ok := parseJSON(merged); !ok || !reflect.DeepEqual(back.value, value) {
		return nil, "", false
	}
	return merged, "", true
}

// node is a value and where it is in its file.
type node struct {
	start, end int
	value      any
	members    []member         // of an object, in the order written
	keys       map[string]*node // the same members by key
}

type member struct {
	key           string
	start, keyEnd int // of the quoted key
	v             *node
}

func (n *node) object() bool {
	_, ok := n.value.(map[string]any)
	return ok
}

// parseJSON refuses whatever could make two different files look alike: a key
// written twice, and text that the decoder would replace by U+FFFD.
func parseJSON(data []byte) (*node, bool) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // so large numbers are not rounded
	next := func() int {
		i := int(dec.InputOffset())
		for i < len(data) && strings.IndexByte(" \t\r\n,:", data[i]) >= 0 {
			i++
		}
		return i
	}
	ok := true
	token := func() any {
		t, err := dec.Token()
		if s, is := t.(string); err != nil || is && strings.ContainsRune(s, utf8.RuneError) {
			ok = false
		}
		return t
	}
	var read func() *node
	read = func() *node {
		n := &node{start: next()}
		switch t := token(); t {
		case json.Delim('{'):
			object := map[string]any{}
			n.keys = map[string]*node{}
			for ok && dec.More() {
				m := member{start: next()}
				m.key, _ = token().(string)
				m.keyEnd = int(dec.InputOffset())
				if _, twice := object[m.key]; twice || !ok {
					ok = false
					break
				}
				m.v = read()
				object[m.key], n.keys[m.key] = m.v.value, m.v
				n.members = append(n.members, m)
			}
			n.value = object
			if ok {
				token()
			}
		case json.Delim('['):
			array := []any{}
			for ok && dec.More() {
				array = append(array, read().value)
			}
			n.value = array
			if ok {
				token()
			}
		default:
			n.value = t
		}
		n.end = int(dec.InputOffset())
		return n
	}
	n := read()
	return n, ok
}

type splicer struct {
	ours, theirs []byte
	eol, unit    string // of ours
	multiline    bool
}

// merge gives the text and value that replace o, or says what clashes. base is
// nil for a value that both sides added: two of those that differ clash, as
// filling one with the keys of both can make something neither side wrote.
func (s *splicer) merge(path []string, base, o, t *node) (text []byte, value any, clash string) {
	was := func(n *node) bool { return base != nil && reflect.DeepEqual(base.value, n.value) }
	switch {
	case reflect.DeepEqual(o.value, t.value):
	case o.object() && t.object() && base != nil && base.object():
		return s.object(path, base, o, t)
	case was(t):
	case was(o):
		return s.take(t, t.start, s.indent(s.ours, o.start)), t.value, ""
	default:
		return nil, nil, clashed(path)
	}
	return s.ours[o.start:o.end], o.value, ""
}

func clashed(path []string) string {
	if len(path) == 0 {
		return "both sides changed it differently"
	}
	return fmt.Sprintf("both sides changed %q differently", strings.Join(path, "."))
}

// object merges two objects, member by member.
func (s *splicer) object(path []string, base, o, t *node) (text []byte, value any, clash string) {
	// item is one member of the result: the space before it, the member
	// itself and the space before its comma.
	type item struct {
		key, lead, body, sep string
		follows              bool // had a member before it, so lead is its own
		added                bool // by us
	}
	var items []item
	values := map[string]any{}
	var leads []string // of our members
	var closing, colon string
	from := o.start + 1
	for i, m := range o.members {
		lead, sep := string(s.ours[from:m.start]), ""
		leads = append(leads, lead)
		if i < len(o.members)-1 {
			comma := m.v.end + bytes.IndexByte(s.ours[m.v.end:], ',')
			sep, from = string(s.ours[m.v.end:comma]), comma+1
		} else {
			closing = string(s.ours[m.v.end : o.end-1])
		}
		if i == 0 {
			colon = string(s.ours[m.keyEnd:m.v.start])
		}
		head := string(s.ours[m.start:m.v.start])
		b, their := base.keys[m.key], t.keys[m.key]
		var body []byte
		var v any
		switch {
		case their != nil:
			if body, v, clash = s.merge(append(path, m.key), b, m.v, their); clash != "" {
				return nil, nil, clash
			}
		case b == nil: // added by us
			body, v = s.ours[m.v.start:m.v.end], m.v.value
		case reflect.DeepEqual(b.value, m.v.value): // deleted by them
			continue
		default:
			return nil, nil, clashed(append(path, m.key))
		}
		values[m.key] = v
		items = append(items, item{key: m.key, lead: lead, body: head + string(body), sep: sep, follows: i > 0, added: b == nil && their == nil})
	}

	// The space that sets out a member added to ours.
	next, first := "", ""
	if len(leads) > 0 {
		first, next = leads[0], leads[len(leads)-1]
		if len(leads) == 1 && !strings.Contains(next, "\n") && strings.ContainsAny(colon, " \t") {
			next = " "
		}
	} else if s.multiline {
		outer := s.indent(s.ours, o.start)
		next, closing, colon = s.eol+outer+s.unit, s.eol+outer, ": "
		first = next
	}

	after := 0 // where their next new member goes
	for _, m := range t.members {
		if i := slices.IndexFunc(items, func(it item) bool { return it.key == m.key }); i >= 0 {
			after = i + 1
			continue
		}
		if o.keys[m.key] != nil {
			continue // deleted by them, and left out above
		}
		if b := base.keys[m.key]; b != nil {
			if reflect.DeepEqual(b.value, m.v.value) {
				continue // deleted by us
			}
			return nil, nil, clashed(append(path, m.key))
		}
		// Behind what we added at the same place.
		for after < len(items) && items[after].added {
			after++
		}
		sep := colon
		if sep == "" {
			sep = string(s.theirs[m.keyEnd:m.v.start])
		}
		at := s.indent(s.ours, o.start)
		if i := strings.LastIndexByte(next, '\n'); i >= 0 {
			at = next[i+1:]
		}
		body := string(s.theirs[m.start:m.keyEnd]) + sep + string(s.take(m.v, m.start, at))
		items = slices.Insert(items, after, item{key: m.key, body: body})
		values[m.key] = m.v.value
		after++
	}

	if len(items) == 0 {
		return []byte("{}"), values, ""
	}
	var out strings.Builder
	out.WriteByte('{')
	for i, it := range items {
		lead := next // for a member that had no comma before it
		switch {
		case i == 0:
			lead = first
		case it.follows:
			lead = it.lead
		}
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteString(lead + it.body + it.sep)
	}
	out.WriteString(closing + "}")
	return []byte(out.String()), values, ""
}

// take returns the text of their value, set out to sit on a line of ours that
// is indented by to. In theirs it belongs to the line at position at. A JSON
// string holds no line ends, so every one here is space between values.
func (s *splicer) take(n *node, at int, to string) []byte {
	raw := s.theirs[n.start:n.end]
	if !s.multiline {
		var out bytes.Buffer
		if json.Compact(&out, raw) == nil {
			return out.Bytes()
		}
	}
	from := s.indent(s.theirs, at)
	lines := strings.Split(string(raw), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
		if rest, ok := strings.CutPrefix(lines[i], from); ok && i > 0 {
			lines[i] = to + rest
		}
	}
	return []byte(strings.Join(lines, s.eol))
}

// indent is the space at the start of the line that holds position at.
func (s *splicer) indent(data []byte, at int) string {
	line := data[bytes.LastIndexByte(data[:at], '\n')+1:]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}
