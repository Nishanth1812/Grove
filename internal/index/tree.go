package index

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/object"
)

// ReadTree lists every file in a tree and its subtrees, in path order.
func ReadTree(objectsDir, treeID string) ([]Entry, error) {
	entries, err := readTree(objectsDir, treeID, "")
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	return entries, nil
}

func readTree(objectsDir, treeID, prefix string) ([]Entry, error) {
	obj, err := object.Read(objectsDir, treeID)
	if err != nil {
		return nil, err
	}
	if obj.Type != object.TypeTree {
		return nil, fmt.Errorf("object %s is a %s, not a tree", obj.ID, obj.Type)
	}
	children, err := object.DecodeTree(obj.Data)
	if err != nil {
		return nil, fmt.Errorf("tree %s: %w", treeID, err)
	}

	var entries []Entry
	for _, c := range children {
		if c.Mode != object.ModeDir {
			entries = append(entries, Entry{Mode: c.Mode, ID: c.ID, Path: prefix + c.Name})
			continue
		}
		inside, err := readTree(objectsDir, c.ID, prefix+c.Name+"/")
		if err != nil {
			return nil, err
		}
		entries = append(entries, inside...)
	}
	return entries, nil
}
