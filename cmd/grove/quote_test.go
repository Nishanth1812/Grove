package main

import "testing"

// Windows cannot create these names, so the quoting is checked directly too.
func TestQuotePath(t *testing.T) {
	for _, c := range []struct {
		path        string
		quoteSpaces bool
		want        string
	}{
		{"plain/café.txt", true, "plain/café.txt"},
		{"a b", true, `"a b"`},
		{"a b", false, "a b"},
		{"a\tb\nc", false, `"a\tb\nc"`},
		{"say \"hi\"\\", true, `"say \"hi\"\\"`},
		{"\a\x01\x7f", false, `"\a\001\177"`},
	} {
		if got := quotePath(c.path, c.quoteSpaces); got != c.want {
			t.Errorf("quotePath(%q, %v) = %s, want %s", c.path, c.quoteSpaces, got, c.want)
		}
	}
}
