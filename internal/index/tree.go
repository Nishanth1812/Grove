package index

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Nishanth1812/grove/internal/object"
)

// ReadTree lists every file in a tree and its subtrees, in path order.
func ReadTree(objectsDir, treeID string) ([]Entry, error) {
	children, err := readChildren(objectsDir, treeID)
	if err != nil {
		return nil, err
	}
	entries, err := readTree(objectsDir, children, "")
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	return entries, nil
}

// readChildren returns what one tree lists.
func readChildren(objectsDir, treeID string) ([]object.TreeEntry, error) {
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
	return children, nil
}

// readTree lists every file among children, the entries of the tree at prefix.
func readTree(objectsDir string, children []object.TreeEntry, prefix string) ([]Entry, error) {
	// The trees of the folders here are read several at a time, and their errors
	// kept until each is reached, so that the first in order is reported.
	var folders []object.TreeEntry
	for _, c := range children {
		if c.Mode == object.ModeDir {
			folders = append(folders, c)
		}
	}
	below := make([][]object.TreeEntry, len(folders))
	errs := make([]error, len(folders))
	_ = object.Each(len(folders), func(i int) error {
		below[i], errs[i] = readChildren(objectsDir, folders[i].ID)
		return nil
	})

	var entries []Entry
	next := 0 // of the folders
	for _, c := range children {
		if c.Mode != object.ModeDir {
			entries = append(entries, Entry{Mode: c.Mode, ID: c.ID, Path: prefix + c.Name})
			continue
		}
		if errs[next] != nil {
			return nil, errs[next]
		}
		inside, err := readTree(objectsDir, below[next], prefix+c.Name+"/")
		next++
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
	type encodedTree struct {
		data []byte
	}
	var trees []encodedTree
	folders := make(map[string]string) // the tree ID of each listed folder, by "a/b/"
	rootID, err := buildTree(entries, "", func(prefix string, data []byte) (string, error) {
		id, err := object.Hash(object.TypeTree, data)
		if err != nil {
			return "", err
		}
		folders[prefix] = id
		trees = append(trees, encodedTree{data: data})
		return id, nil
	})
	if err != nil {
		return "", err
	}
	held := heldBlobs(objectsDir, entries, base, folders)
	// Deduplicate blob IDs so repeated blobs (such as empty files) are only
	// checked once per WriteTree call, preserving the first path for errors.
	seenBlob := make(map[string]bool, len(entries))
	toCheck := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if !seenBlob[e.ID] {
			seenBlob[e.ID] = true
			toCheck = append(toCheck, e)
		}
	}
	// The list is untrusted: every blob must be there, intact and a blob.
	err = object.Each(len(toCheck), func(i int) error {
		e := toCheck[i]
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
	// Write trees deepest-first (already ordered by buildTree). object.Write
	// verifies existing tree files and repairs any damaged copy on disk.
	for _, t := range trees {
		if _, err := object.Write(objectsDir, object.TypeTree, t.data); err != nil {
			return "", err
		}
	}
	return rootID, nil
}

// heldBlobs returns blobs among entries that the tree base is known to hold. A
// folder whose tree would be the same as in base holds all it did and is not
// read, so only changed folders cost anything. A blob missed here, or under a
// tree that cannot be read, is read in full by the caller.
func heldBlobs(objectsDir string, entries []Entry, base string, folders map[string]string) map[string]bool {
	held := make(map[string]bool)
	if base == "" {
		return held
	}
	var look func(treeID, prefix string)
	look = func(treeID, prefix string) {
		if folders[prefix] == treeID {
			i, _ := slices.BinarySearchFunc(entries, prefix, func(e Entry, p string) int { return strings.Compare(e.Path, p) })
			for ; i < len(entries) && strings.HasPrefix(entries[i].Path, prefix); i++ {
				held[entries[i].ID] = true
			}
			return
		}
		children, err := readChildren(objectsDir, treeID)
		if err != nil {
			return
		}
		for _, c := range children {
			if c.Mode != object.ModeDir {
				held[c.ID] = true
			} else if sub := prefix + c.Name + "/"; folders[sub] != "" {
				look(c.ID, sub)
			}
		}
	}
	look(base, "")
	return held
}

// buildTree encodes the trees for the entries under prefix, deepest first, and
// hands each to store, which returns its ID.
func buildTree(entries []Entry, prefix string, store func(prefix string, data []byte) (string, error)) (string, error) {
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
		id, err := buildTree(entries[i:end], sub, store)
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
	return store(prefix, data)
}

// TreeDiff describes one file that differs between two trees.
type TreeDiff struct {
	Path   string
	HasOld bool
	Old    Entry
	HasNew bool
	New    Entry
}

// DiffTrees compares two trees recursively, skipping identical subtrees without
// reading them, and returns the differing files in path order.
func DiffTrees(objectsDir, fromTree, toTree string) ([]TreeDiff, error) {
	if fromTree == toTree {
		return nil, nil
	}
	var diffs []TreeDiff
	if err := diffTrees(objectsDir, fromTree, toTree, "", &diffs); err != nil {
		return nil, err
	}
	slices.SortFunc(diffs, func(a, b TreeDiff) int { return strings.Compare(a.Path, b.Path) })
	return diffs, nil
}

func diffTrees(objectsDir, fromTree, toTree, prefix string, out *[]TreeDiff) error {
	if fromTree == toTree {
		return nil
	}
	var a, b []object.TreeEntry
	var err error
	if fromTree != "" {
		if a, err = readChildren(objectsDir, fromTree); err != nil {
			return err
		}
	}
	if toTree != "" {
		if b, err = readChildren(objectsDir, toTree); err != nil {
			return err
		}
	}
	// Sort both by plain name so matching entries pair up even when one side is
	// a file and the other is a directory (Git tree sort appends "/" to dirs).
	byName := func(x, y object.TreeEntry) int { return strings.Compare(x.Name, y.Name) }
	slices.SortFunc(a, byName)
	slices.SortFunc(b, byName)

	expandSide := func(treeID, subPrefix string, isNew bool) error {
		children, err := readChildren(objectsDir, treeID)
		if err != nil {
			return err
		}
		entries, err := readTree(objectsDir, children, subPrefix)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if isNew {
				*out = append(*out, TreeDiff{Path: e.Path, HasNew: true, New: e})
			} else {
				*out = append(*out, TreeDiff{Path: e.Path, HasOld: true, Old: e})
			}
		}
		return nil
	}

	i, j := 0, 0
	for i < len(a) || j < len(b) {
		var cmp int
		switch {
		case i >= len(a):
			cmp = 1
		case j >= len(b):
			cmp = -1
		default:
			cmp = strings.Compare(a[i].Name, b[j].Name)
		}
		switch {
		case cmp < 0:
			c := a[i]
			i++
			p := prefix + c.Name
			if c.Mode == object.ModeDir {
				if err := expandSide(c.ID, p+"/", false); err != nil {
					return err
				}
			} else {
				*out = append(*out, TreeDiff{Path: p, HasOld: true, Old: Entry{Mode: c.Mode, ID: c.ID, Path: p}})
			}
		case cmp > 0:
			c := b[j]
			j++
			p := prefix + c.Name
			if c.Mode == object.ModeDir {
				if err := expandSide(c.ID, p+"/", true); err != nil {
					return err
				}
			} else {
				*out = append(*out, TreeDiff{Path: p, HasNew: true, New: Entry{Mode: c.Mode, ID: c.ID, Path: p}})
			}
		default:
			ca, cb := a[i], b[j]
			i, j = i+1, j+1
			if ca.Mode == cb.Mode && ca.ID == cb.ID {
				continue // identical file or identical subtree: skip!
			}
			p := prefix + ca.Name
			switch {
			case ca.Mode == object.ModeDir && cb.Mode == object.ModeDir:
				if err := diffTrees(objectsDir, ca.ID, cb.ID, p+"/", out); err != nil {
					return err
				}
			case ca.Mode == object.ModeDir:
				if err := expandSide(ca.ID, p+"/", false); err != nil {
					return err
				}
				*out = append(*out, TreeDiff{Path: p, HasNew: true, New: Entry{Mode: cb.Mode, ID: cb.ID, Path: p}})
			case cb.Mode == object.ModeDir:
				*out = append(*out, TreeDiff{Path: p, HasOld: true, Old: Entry{Mode: ca.Mode, ID: ca.ID, Path: p}})
				if err := expandSide(cb.ID, p+"/", true); err != nil {
					return err
				}
			default:
				*out = append(*out, TreeDiff{
					Path:   p,
					HasOld: true,
					Old:    Entry{Mode: ca.Mode, ID: ca.ID, Path: p},
					HasNew: true,
					New:    Entry{Mode: cb.Mode, ID: cb.ID, Path: p},
				})
			}
		}
	}
	return nil
}
