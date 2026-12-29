package diff_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/diff"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/testutil"
)

func side(t *testing.T, mode, data string) diff.Side {
	t.Helper()
	if mode == "" {
		return diff.Side{}
	}
	id, err := object.Hash(object.TypeBlob, []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return diff.Side{Mode: mode, ID: id, Data: []byte(data)}
}

func TestFileMatchesGit(t *testing.T) {
	const file, exec = object.ModeFile, object.ModeExec
	type version struct{ mode, data string }
	none := version{}
	cases := map[string][2]version{
		"changed":          {{file, "a\nb\n"}, {file, "a\nc\n"}},
		"new":              {none, {file, "n\n"}},
		"gone":             {{file, "g\n"}, none},
		"new empty":        {none, {file, ""}},
		"gone empty":       {{file, ""}, none},
		"emptied":          {{file, "e\n"}, {file, ""}},
		"with space":       {{file, "1\n"}, {file, "2\n"}},
		"new with space":   {none, {file, "1\n"}},
		"binary":           {{file, "a\x00b"}, {file, "a\x00c"}},
		"binary new":       {none, {file, "\x00"}},
		"binary gone":      {{file, "\x00"}, none},
		"runs":             {{file, "r\n"}, {exec, "r\n"}},
		"runs and changed": {{file, "r\n"}, {exec, "s\n"}},
		"same":             {{file, "s\n"}, {file, "s\n"}},
	}
	e := testutil.New(t)
	git := func(args ...string) string {
		t.Helper()
		return e.MustRunGit(args...).Stdout
	}
	git("init", "-q")
	for name, c := range cases {
		if c[0] != none {
			e.WriteFile(name, []byte(c[0].data))
		}
	}
	git("add", "-A")
	git("-c", "user.name=a", "-c", "user.email=a@b", "commit", "-qm", "old")
	for name, c := range cases {
		if c[1] != none {
			e.WriteFile(name, []byte(c[1].data))
		} else if err := os.Remove(filepath.Join(e.Dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("update-index", "--chmod=+x", "runs", "runs and changed")

	var got strings.Builder
	for _, name := range slices.Sorted(maps.Keys(cases)) {
		c := cases[name]
		if err := diff.File(&got, "a/"+name, "b/"+name, side(t, c[0].mode, c[0].data), side(t, c[1].mode, c[1].data)); err != nil {
			t.Fatal(err)
		}
	}
	want := regexpFunctionNames.ReplaceAllString(git("diff", "--cached", "--no-renames", "--no-indent-heuristic"), "$1")
	if got.String() != want {
		t.Errorf("grove:\n%q\ngit:\n%q", got.String(), want)
	}
}
