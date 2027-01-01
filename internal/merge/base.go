// Package merge brings the work of two lines of history together.
package merge

import (
	"cmp"
	"container/heap"
	"slices"

	"github.com/Nishanth1812/grove/internal/object"
)

type commitHeap struct {
	ids     []string
	commits map[string]object.Commit
}

func (h commitHeap) Len() int { return len(h.ids) }
func (h commitHeap) Less(i, j int) bool {
	x, y := h.ids[i], h.ids[j]
	return cmp.Or(h.commits[y].Committer.When.Compare(h.commits[x].Committer.When), cmp.Compare(x, y)) < 0
}
func (h commitHeap) Swap(i, j int) { h.ids[i], h.ids[j] = h.ids[j], h.ids[i] }
func (h *commitHeap) Push(x any)   { h.ids = append(h.ids, x.(string)) }
func (h *commitHeap) Pop() any {
	n := len(h.ids)
	x := h.ids[n-1]
	h.ids = h.ids[:n-1]
	return x
}

// Bases returns the best common ancestors of commits a and b: those that no
// other common ancestor descends from, newest first. There is usually one, none
// for unrelated histories, and more after branches have merged into each other
// both ways. read returns a commit by its ID.
//
// It walks newest first and stops once only history below a common ancestor is
// left to look at, so what both sides have shared for long is not read.
//
// shortcut: with more than one answer left it reads their whole history, to drop
// one that wrong commit dates kept; if criss-cross histories get slow, cut that
// walk off by generation numbers.
func Bases(read func(id string) (object.Commit, error), a, b string) ([]string, error) {
	const (
		ofA = 1 << iota // reached from a
		ofB             // reached from b
		old             // below a common ancestor, so never a best one
	)
	commits := make(map[string]object.Commit)
	load := func(id string) (object.Commit, error) {
		if c, ok := commits[id]; ok {
			return c, nil
		}
		c, err := read(id)
		if err == nil {
			commits[id] = c
		}
		return c, err
	}
	newest := func(x, y string) int {
		return cmp.Or(commits[y].Committer.When.Compare(commits[x].Committer.When), cmp.Compare(x, y))
	}

	marks := make(map[string]int)
	inQueue := make(map[string]bool)
	q := commitHeap{commits: commits}
	nonOld := 0
	mark := func(id string, m int) error {
		prev := marks[id]
		next := prev | m
		if next == prev {
			return nil
		}
		if _, err := load(id); err != nil {
			return err
		}
		marks[id] = next
		if inQueue[id] {
			if prev&old == 0 && next&old != 0 {
				nonOld--
			}
		} else {
			inQueue[id] = true
			heap.Push(&q, id)
			if next&old == 0 {
				nonOld++
			}
		}
		return nil
	}
	if err := mark(a, ofA); err != nil {
		return nil, err
	}
	if err := mark(b, ofB); err != nil {
		return nil, err
	}

	var common []string
	for nonOld > 0 {
		id := heap.Pop(&q).(string)
		delete(inQueue, id)
		m := marks[id]
		if m&old == 0 {
			nonOld--
		}
		if m == ofA|ofB {
			common = append(common, id)
			m |= old
		}
		for _, parent := range commits[id].Parents {
			if err := mark(parent, m); err != nil {
				return nil, err
			}
		}
	}
	common = slices.DeleteFunc(common, func(id string) bool { return marks[id]&old != 0 })

	// Wrong dates can end the walk before it learns that one answer descends
	// from another.
	if len(common) > 1 {
		var todo []string
		for _, id := range common {
			todo = append(todo, commits[id].Parents...)
		}
		older := make(map[string]bool)
		for len(todo) > 0 {
			id := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if older[id] {
				continue
			}
			older[id] = true
			c, err := load(id)
			if err != nil {
				return nil, err
			}
			todo = append(todo, c.Parents...)
		}
		common = slices.DeleteFunc(common, func(id string) bool { return older[id] })
	}
	slices.SortFunc(common, newest)
	return common, nil
}
