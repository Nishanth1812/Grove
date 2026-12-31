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

// WriteTree stores the trees for a staging list, which must be in path order,
// and returns the root tree ID. Every listed blob has to be in objectsDir and intact.
// base is the tree being built on, or "" for none. A blob it holds was checked
// when that was committed, so it is only looked for and not read again.
func WriteTree(objectsDir string, entries []Entry, base string) (string, error) {
	held := make(map[string]bool)
	if base != "" {
		// A tree that cannot be read holds nothing, so everything is read.
		old, _ := readTree(objectsDir, base, "")
		for _, e := range old {
			held[e.ID] = true
		}
	}
	// The list is untrusted: every blob must be there, intact and a blob.
	err := object.Each(len(entries), func(i int) error {
		e := entries[i]
		if held[e.ID] && !object.Unwritten(objectsDir, e.ID) {
			return nil
		}
		typ, _, err := object.Stat(objectsDir, e.ID)
		if err != nil {
			return fmt.Errorf("staged file %s: %w", e.Path, err)
		}
		if typ != object.TypeBlob {
			return fmt.Errorf("staged file %s: object %s is a %s, not a blob", e.Path, e.ID, typ)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return writeTree(objectsDir, entries, "")
}

func writeTree(objectsDir string, entries []Entry, prefix string) (string, error) {
	var children []object.TreeEntry
	for i := 0; i < len(entries); {
		e := entries[i]
		name, _, isDir := strings.Cut(e.Path[len(prefix):], "/")
		if !isDir {
			children = append(children, object.TreeEntry{Mode: e.Mode, Name: name, ID: e.ID})
			i++
			continue
		}

		// In path order, everything inside one folder is next to each other.
		sub := prefix + name + "/"
		end := i + 1
		for end < len(entries) && strings.HasPrefix(entries[end].Path, sub) {
			end++
		}
		id, err := writeTree(objectsDir, entries[i:end], sub)
		if err != nil {
			return "", err
		}
		children = append(children, object.TreeEntry{Mode: object.ModeDir, Name: name, ID: id})
		i = end
	}

	data, err := object.EncodeTree(children)
	if err != nil {
		return "", err
	}
	return object.Write(objectsDir, object.TypeTree, data)
}
