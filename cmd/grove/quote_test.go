package main

import (
	"runtime"
	"strings"
	"testing"
)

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

func TestListingsQuoteSpecialNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows cannot create these names, so list them from a hand-made index.
		e := initEnv(t)
		e.WriteFile("a", []byte("a"))
		id := output(e, "hash-object", "-w", "a")
		e.WriteFile(".grove/grove-index", []byte("grove-index 1\n100644 "+id+" 1 0 \"a\\nb\"\n100644 "+id+" 1 0 \"q\\\"q\"\n"))
		want := "100644 " + id + " 0\t\"a\\nb\"\n100644 " + id + " 0\t\"q\\\"q\"\n"
		if got := e.MustRunGrove("ls-files", "--stage").Stdout; got != want {
			t.Errorf("ls-files = %q", got)
		}
		tree := output(e, "write-tree")
		if got := e.MustRunGrove("ls-tree", tree).Stdout; !strings.Contains(got, "\t\"a\\nb\"\n") {
			t.Errorf("ls-tree = %q", got)
		}
		return
	}
	p := newPair(t)
	p.write("a\nb", "1")
	p.write("q\"q", "1")
	p.add(".")
	p.sameList()
	tree := output(p.grove, "write-tree")
	p.git.MustRunGit("write-tree")
	if g, w := p.grove.MustRunGrove("ls-tree", tree).Stdout, p.git.MustRunGit("ls-tree", tree).Stdout; g != w {
		t.Errorf("ls-tree = %q, git %q", g, w)
	}
}
