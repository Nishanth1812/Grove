// Package merge brings the work of two lines of history together.
package merge

import (
	"cmp"
	"slices"

	"github.com/Nishanth1812/grove/internal/object"
)

// Bases returns the best common ancestors of commits a and b: those that no
// other common ancestor descends from, newest first. There is usually one, none
// for unrelated histories, and more after branches have merged into each other
// both ways. read returns a commit by its ID.
//
// shortcut: reads the whole history of both commits; if that gets slow, walk
// newest first and stop once only shared history is left.
func Bases(read func(id string) (object.Commit, error), a, b string) ([]string, error) {
	commits := make(map[string]object.Commit)
	// history is every commit that can be reached from these, including them.
	history := func(from []string) (map[string]bool, error) {
		seen := make(map[string]bool)
		for todo := slices.Clone(from); len(todo) > 0; {
			id := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if seen[id] {
				continue
			}
			seen[id] = true
			c, ok := commits[id]
			if !ok {
				var err error
				if c, err = read(id); err != nil {
					return nil, err
				}
				commits[id] = c
			}
			todo = append(todo, c.Parents...)
		}
		return seen, nil
	}
	ofA, err := history([]string{a})
	if err != nil {
		return nil, err
	}
	ofB, err := history([]string{b})
	if err != nil {
		return nil, err
	}
	var common, parents []string
	for id := range ofA {
		if ofB[id] {
			common = append(common, id)
			parents = append(parents, commits[id].Parents...)
		}
	}
	older, err := history(parents)
	if err != nil {
		return nil, err
	}
	common = slices.DeleteFunc(common, func(id string) bool { return older[id] })
	slices.SortFunc(common, func(x, y string) int {
		return cmp.Or(commits[y].Committer.When.Compare(commits[x].Committer.When), cmp.Compare(x, y))
	})
	return common, nil
}
