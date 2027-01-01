package index_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
)

const id = "ce013625030ba8dba906f756967f9e9ca394464a"

func TestWriteThenReadKeepsEveryFieldSortedByPath(t *testing.T) {
	file := filepath.Join(t.TempDir(), "grove-index")
	entries := []index.Entry{
		{Mode: object.ModeExec, ID: id, Size: 6, MTime: 1700000000123456789, Path: "foo/run.sh"},
		{Mode: object.ModeFile, ID: id, Path: "foo.txt"},
		{Mode: object.ModeFile, ID: id, Size: 1, MTime: -1, Path: "a \"b\"\nc é"},
	}

	if err := index.Write(file, entries); err != nil {
		t.Fatal(err)
	}
	got, err := index.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	want := []index.Entry{entries[2], entries[1], entries[0]}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "grove-index 2\n") || strings.Count(string(data), "\n") != 5 {
		t.Fatalf("want a version 2 line, three entries, and an integrity trailer:\n%s", data)
	}
}

func TestReadMissingList(t *testing.T) {
	_, err := index.Read(filepath.Join(t.TempDir(), "grove-index"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want not-exist", err)
	}
}

func TestEmptyList(t *testing.T) {
	file := filepath.Join(t.TempDir(), "grove-index")
	if err := index.Write(file, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := index.Read(file); err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestReadRefusesDamagedOrUnsafeLists(t *testing.T) {
	line := func(path string) string { return "100644 " + id + " 6 0 \"" + path + "\"\n" }
	cases := map[string]string{
		"empty file":          "",
		"no version":          line("a"),
		"newer version":       "grove-index 3\n" + line("a"),
		"v2 without trailer":  "grove-index 2\n" + line("a"),
		"v2 bad checksum":     "grove-index 2\n" + line("a") + "end 1 " + strings.Repeat("0", 40) + "\n",
		"v2 bad count":        "grove-index 2\n" + line("a") + "end 2 " + strings.Repeat("0", 40) + "\n",
		"cut off":             "grove-index 1\n100644 " + id + " 6 0 \"a\"",
		"missing field":       "grove-index 1\n100644 " + id + " 6 \"a\"\n",
		"folder mode":         "grove-index 1\n40000 " + id + " 6 0 \"a\"\n",
		"short ID":            "grove-index 1\n100644 ce01 6 0 \"a\"\n",
		"ID not in hex":       "grove-index 1\n100644 " + id[:20] + "g" + id[21:] + " 6 0 \"a\"\n",
		"long ID":             "grove-index 1\n100644 " + id + "0 6 0 \"a\"\n",
		"uppercase ID":        "grove-index 1\n100644 " + strings.ToUpper(id) + " 6 0 \"a\"\n",
		"negative size":       "grove-index 1\n100644 " + id + " -1 0 \"a\"\n",
		"bad time":            "grove-index 1\n100644 " + id + " 6 now \"a\"\n",
		"unquoted path":       "grove-index 1\n100644 " + id + " 6 0 a\n",
		"parent folder":       "grove-index 1\n" + line("../a"),
		"absolute path":       "grove-index 1\n" + line("/etc/passwd"),
		"empty part":          "grove-index 1\n" + line("a//b"),
		"inside .grove":       "grove-index 1\n" + line(".grove/HEAD"),
		"inside .git":         "grove-index 1\n" + line("a/.GIT/config"),
		"backslash":           "grove-index 1\n" + line(`a\\b`),
		"same path twice":     "grove-index 1\n" + line("a") + line("a"),
		"out of order":        "grove-index 1\n" + line("b") + line("a"),
		"file is also folder": "grove-index 1\n" + line("a") + line("a.txt") + line("a/b"),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "grove-index")
			if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if got, err := index.Read(file); err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("accepted %q: %+v, %v", content, got, err)
			}
		})
	}
}

func TestFailedWriteKeepsTheOldList(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "grove-index")
	old := []index.Entry{{Mode: object.ModeFile, ID: id, Path: "a"}}
	if err := index.Write(file, old); err != nil {
		t.Fatal(err)
	}

	for _, bad := range [][]index.Entry{
		{{Mode: object.ModeFile, ID: id, Path: "../a"}},
		{{Mode: object.ModeFile, ID: id, Path: "a"}, {Mode: object.ModeFile, ID: id, Path: "a"}},
		{{Mode: object.ModeFile, ID: "nope", Path: "b"}},
	} {
		if err := index.Write(file, bad); err == nil {
			t.Fatalf("wrote %+v", bad)
		}
	}
	got, err := index.Read(file)
	if err != nil || !slices.Equal(got, old) {
		t.Fatalf("old list changed: %+v, %v", got, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}

func TestWriteTreeAndReadTreeRoundTrip(t *testing.T) {
	objects := t.TempDir()
	blob, err := object.Write(objects, object.TypeBlob, []byte("hello\n"))
	if err != nil {
		t.Fatal(err)
	}
	// "a.b" sorts between "a" the folder's name and "a/" its contents.
	entries := []index.Entry{
		{Mode: object.ModeFile, ID: blob, Path: "a.b"},
		{Mode: object.ModeExec, ID: blob, Path: "a/b/c"},
		{Mode: object.ModeFile, ID: blob, Path: "a/d"},
		{Mode: object.ModeFile, ID: blob, Path: "a0"},
	}
	tree, err := index.WriteTree(objects, entries, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := index.ReadTree(objects, tree)
	if err != nil || !slices.Equal(got, entries) {
		t.Fatalf("got %+v, %v", got, err)
	}

	empty, err := index.WriteTree(objects, nil, "")
	if err != nil || empty != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatalf("empty list gave %q, %v", empty, err)
	}
	if _, err := index.ReadTree(objects, blob); err == nil {
		t.Fatal("read a blob as a tree")
	}
}

func TestWriteTreeRefusesAMissingBlob(t *testing.T) {
	_, err := index.WriteTree(t.TempDir(), []index.Entry{{Mode: object.ModeFile, ID: id, Path: "a/b"}}, "")
	if err == nil || !strings.Contains(err.Error(), "a/b") {
		t.Fatalf("err = %v", err)
	}
}

// A blob that the tree built on holds is only looked for; every other one is read.
func TestWriteTreeOnAnEarlierTree(t *testing.T) {
	objects := t.TempDir()
	store := func(data string) string {
		blob, err := object.Write(objects, object.TypeBlob, []byte(data))
		if err != nil {
			t.Fatal(err)
		}
		return blob
	}
	// replace swaps what is stored for an object, or removes it for nil.
	replace := func(id string, data []byte) {
		file := filepath.Join(objects, id[:2], id[2:])
		if err := os.Chmod(file, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		if data != nil {
			if err := os.WriteFile(file, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	held, added := store("held\n"), store("added\n")
	base, err := index.WriteTree(objects, []index.Entry{{Mode: object.ModeFile, ID: held, Path: "a"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	entries := []index.Entry{{Mode: object.ModeFile, ID: held, Path: "a"}, {Mode: object.ModeFile, ID: added, Path: "b/c"}}
	refused := func(when, base, path string) {
		t.Helper()
		if _, err := index.WriteTree(objects, entries, base); err == nil || !strings.Contains(err.Error(), "staged file "+path+":") {
			t.Errorf("%s: err = %v, want %s refused", when, err, path)
		}
	}

	replace(held, []byte("not zlib"))
	if _, err := index.WriteTree(objects, entries, base); err != nil {
		t.Errorf("a held blob was read: %v", err)
	}
	refused("no tree built on", "", "a")
	refused("the tree built on cannot be read", added, "a")
	replace(held, []byte{})
	refused("held blob empty", base, "a")
	replace(held, nil)
	refused("held blob missing", base, "a")

	store("held\n")
	replace(added, []byte("not zlib"))
	refused("new blob damaged", base, "b/c")
}

// A folder whose tree is the same as before holds all it did, so the earlier
// tree of it is not read.
func TestWriteTreeDoesNotReadUnchangedFolders(t *testing.T) {
	objects := t.TempDir()
	kept, err := object.Write(objects, object.TypeBlob, []byte("kept\n"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := object.Write(objects, object.TypeBlob, []byte("other\n"))
	if err != nil {
		t.Fatal(err)
	}
	folder, err := index.WriteTree(objects, []index.Entry{{Mode: object.ModeFile, ID: kept, Path: "e"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	entries := []index.Entry{{Mode: object.ModeFile, ID: other, Path: "a"}, {Mode: object.ModeFile, ID: kept, Path: "d/e"}}
	base, err := index.WriteTree(objects, entries, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{folder, kept} {
		file := filepath.Join(objects, id[:2], id[2:])
		if err := os.Chmod(file, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("not zlib"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// "a" changes, "d" does not.
	entries[0].ID, err = object.Write(objects, object.TypeBlob, []byte("changed\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := index.WriteTree(objects, entries, base); err != nil {
		t.Fatalf("an unchanged folder was read: %v", err)
	}
}

func TestReadRefusesALinkedList(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("hunter2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "grove-index")
	if err := os.Symlink(secret, file); err != nil {
		t.Skipf("symlinks not permitted: %v", err)
	}
	_, err := index.Read(file)
	if err == nil || errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err = %v", err)
	}
}

// A file changed in the same instant the list was written can keep its size and
// time, so such a time must not be trusted, even after a later rewrite.
func TestReadForgetsTimesThatAreNotOlderThanTheList(t *testing.T) {
	file := filepath.Join(t.TempDir(), "grove-index")
	listTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	entries := []index.Entry{
		{Mode: object.ModeFile, ID: id, Size: 1, MTime: listTime.Add(-time.Second).UnixNano(), Path: "older"},
		{Mode: object.ModeFile, ID: id, Size: 1, MTime: listTime.UnixNano(), Path: "same"},
		{Mode: object.ModeFile, ID: id, Size: 1, MTime: listTime.Add(time.Second).UnixNano(), Path: "younger"},
	}
	if err := index.Write(file, entries); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, listTime, listTime); err != nil {
		t.Fatal(err)
	}

	got, err := index.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].MTime != entries[0].MTime || got[1].MTime != 0 || got[2].MTime != 0 {
		t.Fatalf("got %+v", got)
	}
	if got[1].Size != 1 {
		t.Fatalf("size lost: %+v", got[1])
	}
}

// Trees are read several at a time, but the error is the one met first in the
// order of names: here deep in the first folder, not in the second.
func TestReadTreeReportsTheFirstBrokenFolder(t *testing.T) {
	objects := t.TempDir()
	store := func(children ...object.TreeEntry) string {
		data, err := object.EncodeTree(children)
		if err != nil {
			t.Fatal(err)
		}
		id, err := object.Write(objects, object.TypeTree, data)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	deep, shallow := strings.Repeat("1", 40), strings.Repeat("2", 40)
	first := store(object.TreeEntry{Mode: object.ModeDir, Name: "sub", ID: deep})
	root := store(object.TreeEntry{Mode: object.ModeDir, Name: "a", ID: first}, object.TreeEntry{Mode: object.ModeDir, Name: "b", ID: shallow})
	for range 20 {
		if _, err := index.ReadTree(objects, root); err == nil || !strings.Contains(err.Error(), deep) {
			t.Fatalf("err = %v, want the tree %s", err, deep)
		}
	}
}

func TestV2DetectsLineBoundaryTruncationAndPreservesExistingV1(t *testing.T) {
	file := filepath.Join(t.TempDir(), "grove-index")
	entries := []index.Entry{
		{Mode: object.ModeFile, ID: id, Size: 1, MTime: 10, Path: "a"},
		{Mode: object.ModeFile, ID: id, Size: 2, MTime: 20, Path: "b"},
	}
	if err := index.Write(file, entries); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// Removing the last complete entry line (plus trailer) must be detected.
	lines := strings.Split(string(raw), "\n")
	truncated := strings.Join(lines[:2], "\n") + "\n"
	if err := os.WriteFile(file, []byte(truncated), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Read(file); err == nil {
		t.Fatal("truncated v2 index was accepted")
	}

	// Removing only the final entry while keeping the trailer must fail count/checksum.
	withoutLast := lines[0] + "\n" + lines[1] + "\n" + lines[3] + "\n"
	if err := os.WriteFile(file, []byte(withoutLast), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Read(file); err == nil {
		t.Fatal("v2 index with missing entry was accepted")
	}

	// Existing v1 index must remain v1 on rewrite (no automatic upgrade).
	v1File := filepath.Join(t.TempDir(), "grove-index")
	v1Content := "grove-index 1\n100644 " + id + " 1 10 \"a\"\n"
	if err := os.WriteFile(v1File, []byte(v1Content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := index.Write(v1File, entries); err != nil {
		t.Fatal(err)
	}
	gotRaw, err := os.ReadFile(v1File)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(gotRaw), "grove-index 1\n") {
		t.Fatalf("existing v1 index was upgraded:\n%s", gotRaw)
	}
	got, err := index.Read(v1File)
	if err != nil || !slices.Equal(got, entries) {
		t.Fatalf("v1 roundtrip: got=%+v err=%v", got, err)
	}
}

func TestDiffTreesSkipsIdenticalSubtrees(t *testing.T) {
	objects := t.TempDir()
	b1, err := object.Write(objects, object.TypeBlob, []byte("one\n"))
	if err != nil {
		t.Fatal(err)
	}
	b2, err := object.Write(objects, object.TypeBlob, []byte("two\n"))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := object.Write(objects, object.TypeBlob, []byte("same\n"))
	if err != nil {
		t.Fatal(err)
	}
	subTree, err := index.WriteTree(objects, []index.Entry{{Mode: object.ModeFile, ID: kept, Path: "deep.txt"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	t1, err := index.WriteTree(objects, []index.Entry{
		{Mode: object.ModeFile, ID: b1, Path: "a.txt"},
		{Mode: object.ModeFile, ID: kept, Path: "unchanged/deep.txt"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	t2, err := index.WriteTree(objects, []index.Entry{
		{Mode: object.ModeFile, ID: b2, Path: "a.txt"},
		{Mode: object.ModeFile, ID: kept, Path: "unchanged/deep.txt"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	// Remove the identical subtree object from disk; DiffTrees must skip it.
	if err := os.Remove(filepath.Join(objects, subTree[:2], subTree[2:])); err != nil {
		t.Fatal(err)
	}
	diffs, err := index.DiffTrees(objects, t1, t2)
	if err != nil {
		t.Fatalf("DiffTrees failed: %v", err)
	}
	if len(diffs) != 1 || diffs[0].Path != "a.txt" || !diffs[0].HasOld || !diffs[0].HasNew || diffs[0].Old.ID != b1 || diffs[0].New.ID != b2 {
		t.Fatalf("unexpected diffs: %+v", diffs)
	}
}

func TestDiffTreesHandlesFileVsFolderSwap(t *testing.T) {
	objects := t.TempDir()
	b1, err := object.Write(objects, object.TypeBlob, []byte("file\n"))
	if err != nil {
		t.Fatal(err)
	}
	b2, err := object.Write(objects, object.TypeBlob, []byte("nested\n"))
	if err != nil {
		t.Fatal(err)
	}
	tFile, err := index.WriteTree(objects, []index.Entry{{Mode: object.ModeFile, ID: b1, Path: "x"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	tDir, err := index.WriteTree(objects, []index.Entry{{Mode: object.ModeFile, ID: b2, Path: "x/y"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := index.DiffTrees(objects, tFile, tDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 2 || diffs[0].Path != "x" || !diffs[0].HasOld || diffs[0].HasNew || diffs[1].Path != "x/y" || diffs[1].HasOld || !diffs[1].HasNew {
		t.Fatalf("file->dir diffs = %+v", diffs)
	}
	back, err := index.DiffTrees(objects, tDir, tFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 || back[0].Path != "x" || back[0].HasOld || !back[0].HasNew || back[1].Path != "x/y" || !back[1].HasOld || back[1].HasNew {
		t.Fatalf("dir->file diffs = %+v", back)
	}
}
