package merge_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/object"
)

// history reads commits from "child:parent,parent" descriptions. A commit is
// newer the later its name sorts.
func history(commits ...string) func(string) (object.Commit, error) {
	all := map[string]object.Commit{}
	for _, line := range commits {
		id, parents, _ := strings.Cut(line, ":")
		c := object.Commit{Committer: object.Signature{When: time.Unix(int64(id[0]), 0)}}
		if parents != "" {
			c.Parents = strings.Split(parents, ",")
		}
		all[id] = c
	}
	return func(id string) (object.Commit, error) {
		c, ok := all[id]
		if !ok {
			return c, errors.New("missing " + id)
		}
		return c, nil
	}
}

func TestBases(t *testing.T) {
	for name, c := range map[string]struct {
		commits []string
		a, b    string
		want    string
	}{
		"the same commit": {[]string{"a:"}, "a", "a", "a"},
		"one behind":      {[]string{"a:", "b:a"}, "a", "b", "a"},
		"two branches":    {[]string{"a:", "b:a", "c:b", "d:b"}, "c", "d", "b"},
		"unrelated":       {[]string{"a:", "b:"}, "a", "b", ""},
		"after a merge":   {[]string{"a:", "b:a", "c:a", "d:b,c", "e:c"}, "d", "e", "c"},
		// The nearest common commit is not the best one: e's history holds c
		// through both sides, and b only as something older than c.
		"a short way round": {[]string{"a:", "b:a", "c:b", "d:c", "e:d,b", "f:c"}, "e", "f", "c"},
		"merged both ways":  {[]string{"a:", "b:a", "c:a", "d:b,c", "e:c,b"}, "d", "e", "c b"},
	} {
		got, err := merge.Bases(history(c.commits...), c.a, c.b)
		if err != nil || strings.Join(got, " ") != c.want {
			t.Errorf("%s: got %q, %v; want %q", name, got, err, c.want)
		}
		slices.Reverse(got)
		if back, err := merge.Bases(history(c.commits...), c.b, c.a); err != nil || len(back) != len(got) {
			t.Errorf("%s, swapped: got %q, %v", name, back, err)
		}
	}
}

func TestBasesWithAMissingCommit(t *testing.T) {
	if _, err := merge.Bases(history("a:gone", "b:a"), "a", "b"); err == nil {
		t.Error("expected an error")
	}
}
