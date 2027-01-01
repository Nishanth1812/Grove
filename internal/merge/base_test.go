package merge_test

import (
	"cmp"
	"errors"
	"fmt"
	"math/rand"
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

func TestBasesStopsAtSharedHistory(t *testing.T) {
	// a is missing: below c both sides hold the same, so it is never asked for.
	got, err := merge.Bases(history("b:a", "c:b", "d:c", "e:c"), "d", "e")
	if err != nil || strings.Join(got, " ") != "c" {
		t.Errorf("got %q, %v; want c", got, err)
	}
}

// Random histories, full of merges and many with wrong dates, must give the
// answer that comparing everything gives.
func TestBasesAgainstEveryCommonCommit(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	dates := map[string]func(i, n int) int{
		"in order":  func(i, n int) int { return i },
		"wrong":     func(i, n int) int { return rng.Intn(n) },
		"backwards": func(i, n int) int { return n - i },
		"all equal": func(i, n int) int { return 0 },
	}
	for _, mode := range []string{"in order", "wrong", "backwards", "all equal"} {
		for trial := range 2000 {
			n := 2 + rng.Intn(30)
			commits := map[string]object.Commit{}
			var ids []string
			for i := range n {
				c := object.Commit{Committer: object.Signature{When: time.Unix(int64(dates[mode](i, n)), 0)}}
				// Mostly one or two parents, taken from the last few commits,
				// so that lines cross; sometimes none or three.
				for range []int{0, 1, 1, 1, 1, 2, 2, 2, 2, 3}[rng.Intn(10)] {
					if p := len(ids); p > 0 {
						if id := ids[p-1-rng.Intn(min(p, 6))]; !slices.Contains(c.Parents, id) {
							c.Parents = append(c.Parents, id)
						}
					}
				}
				ids = append(ids, fmt.Sprintf("c%02d", i))
				commits[ids[i]] = c
			}
			reach := func(from ...string) map[string]bool {
				seen := map[string]bool{}
				for from = slices.Clone(from); len(from) > 0; {
					id := from[len(from)-1]
					from = from[:len(from)-1]
					if !seen[id] {
						seen[id] = true
						from = append(from, commits[id].Parents...)
					}
				}
				return seen
			}
			a, b := ids[rng.Intn(n)], ids[rng.Intn(n)]
			ofA, ofB := reach(a), reach(b)
			older := map[string]bool{}
			for _, id := range ids {
				if ofA[id] && ofB[id] {
					for old := range reach(commits[id].Parents...) {
						older[old] = true
					}
				}
			}
			var want []string
			for _, id := range ids {
				if ofA[id] && ofB[id] && !older[id] {
					want = append(want, id)
				}
			}
			slices.SortFunc(want, func(x, y string) int {
				return cmp.Or(commits[y].Committer.When.Compare(commits[x].Committer.When), cmp.Compare(x, y))
			})
			got, err := merge.Bases(func(id string) (object.Commit, error) { return commits[id], nil }, a, b)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("dates %s, trial %d, %s and %s in %v: got %q, %v; want %q", mode, trial, a, b, commits, got, err, want)
			}
		}
	}
}
