package worktree_test

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/worktree"
)

// entry describes a staged file whose content was data.
func entry(t *testing.T, path, data string) index.Entry {
	t.Helper()
	id, err := object.Hash(object.TypeBlob, []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return index.Entry{Mode: object.ModeFile, ID: id, Path: path}
}

// put writes a file holding data and returns the entry that staging it gives.
func put(t *testing.T, top, path, data string) index.Entry {
	t.Helper()
	full := filepath.Join(top, filepath.FromSlash(path))
	writeData(t, full, data)
	info, err := os.Lstat(full)
	if err != nil {
		t.Fatal(err)
	}
	e := entry(t, path, data)
	e.Size, e.MTime = info.Size(), info.ModTime().UnixNano()
	return e
}

func compare(t *testing.T, top string, committed, staged []index.Entry, ignore string) worktree.Status {
	t.Helper()
	ig := worktree.Ignore{}
	if ignore != "" {
		ig = readIgnore(t, ignore, io.Discard)
	}
	st, err := worktree.Compare(top, committed, staged, ig, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestCompareThreeSnapshots(t *testing.T) {
	top := t.TempDir()
	same := put(t, top, "same", "1")
	edited := put(t, top, "edited", "old") // staged as "old", then changed
	writeData(t, filepath.Join(top, "edited"), "newer")
	added := put(t, top, "added", "2")
	both := put(t, top, "both", "staged")
	writeData(t, filepath.Join(top, "both"), "changed again")
	gone := entry(t, "gone", "3")             // staged, not on disk
	unknown := put(t, top, "unknown", "four") // no recorded size or time
	unknown.Size, unknown.MTime = 0, 0

	committed := []index.Entry{
		entry(t, "both", "committed"), edited, gone,
		entry(t, "removed", "5"), same, unknown,
	}
	staged := []index.Entry{added, both, edited, gone, same, unknown}

	st := compare(t, top, committed, staged, "")
	want := []worktree.Change{
		{Path: "added", Staged: 'A', Unstaged: ' '},
		{Path: "both", Staged: 'M', Unstaged: 'M'},
		{Path: "edited", Staged: ' ', Unstaged: 'M'},
		{Path: "gone", Staged: ' ', Unstaged: 'D'},
		{Path: "removed", Staged: 'D', Unstaged: ' '},
	}
	if !slices.Equal(st.Changes, want) {
		t.Fatalf("changes:\ngot  %+v\nwant %+v", st.Changes, want)
	}
	if len(st.Untracked) != 0 {
		t.Fatalf("untracked: %v", st.Untracked)
	}
	// Lists handed over out of order give the same answer.
	slices.Reverse(committed)
	slices.Reverse(staged)
	if got := compare(t, top, committed, staged, "").Changes; !slices.Equal(got, want) {
		t.Fatalf("reversed lists: %+v", got)
	}
}

func TestCompareUntrackedFoldersAndIgnoredFiles(t *testing.T) {
	top := t.TempDir()
	staged := []index.Entry{put(t, top, "src/kept", "k"), put(t, top, "secret.env", "tracked")}
	for _, p := range []string{"a", "new/x", "new/deeper/y", "src/more/z", "src/loose", "b.env", "logs/l", "hollow/h.env"} {
		put(t, top, p, "u")
	}
	if err := os.MkdirAll(filepath.Join(top, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	st := compare(t, top, staged, staged, "*.env\nlogs/\n")
	want := []string{"a", "new/", "src/loose", "src/more/"}
	if !slices.Equal(st.Untracked, want) || len(st.Changes) != 0 {
		t.Fatalf("untracked %v, changes %+v; want %v", st.Untracked, st.Changes, want)
	}
}

func TestCompareExecutableBit(t *testing.T) {
	top := t.TempDir()
	e := put(t, top, "run", "x")
	if err := os.Chmod(filepath.Join(top, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	listed := e
	listed.Mode = object.ModeExec

	// Windows cannot tell, so the listed mode stands there.
	wantPlain := 1
	if runtime.GOOS == "windows" {
		wantPlain = 0
	}
	if st := compare(t, top, []index.Entry{e}, []index.Entry{e}, ""); len(st.Changes) != wantPlain {
		t.Fatalf("listed 100644: %+v", st.Changes)
	}
	if st := compare(t, top, []index.Entry{listed}, []index.Entry{listed}, ""); len(st.Changes) != 0 {
		t.Fatalf("listed 100755: %+v", st.Changes)
	}
}

func TestCompareAFileThatBecameAFolder(t *testing.T) {
	top := t.TempDir()
	e := entry(t, "x", "was a file")
	put(t, top, "x/y", "inside")
	st := compare(t, top, []index.Entry{e}, []index.Entry{e}, "")
	want := []worktree.Change{{Path: "x", Staged: ' ', Unstaged: 'D'}}
	if !slices.Equal(st.Changes, want) || !slices.Equal(st.Untracked, []string{"x/"}) {
		t.Fatalf("changes %+v, untracked %v", st.Changes, st.Untracked)
	}
}

func writeData(t *testing.T, path, data string) {
	t.Helper()
	writeFile(t, path) // makes the folders
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Where letter case matters, a name that differs only in case is another file,
// even if it is a hard link to a listed one.
func TestCompareHardLinkThatDiffersInCaseIsUntracked(t *testing.T) {
	top := t.TempDir()
	e := put(t, top, "a.txt", "x")
	if err := os.Link(filepath.Join(top, "a.txt"), filepath.Join(top, "A.txt")); err != nil {
		t.Skipf("no second name for the file: %v", err)
	}
	st := compare(t, top, []index.Entry{e}, []index.Entry{e}, "")
	if !slices.Equal(st.Untracked, []string{"A.txt"}) || len(st.Changes) != 0 {
		t.Fatalf("untracked %v, changes %+v", st.Untracked, st.Changes)
	}
}

// A list from Linux can hold two names that differ only in case.
func TestCompareIsTheSameEveryTime(t *testing.T) {
	top := t.TempDir()
	put(t, top, "A.txt", "one")
	staged := []index.Entry{entry(t, "A.TXT", "two"), entry(t, "a.txt", "one")}
	first := compare(t, top, nil, staged, "")
	for range 30 {
		st := compare(t, top, nil, staged, "")
		if !slices.Equal(st.Changes, first.Changes) || !slices.Equal(st.Untracked, first.Untracked) {
			t.Fatalf("got %+v, then %+v", first, st)
		}
	}
}

func TestCompareDoesNotFollowAFolderThatBecameALink(t *testing.T) {
	top, outside := t.TempDir(), t.TempDir()
	e := put(t, top, "dir/a.txt", "x")
	writeData(t, filepath.Join(outside, "a.txt"), "x")
	if err := os.RemoveAll(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	linkDir(t, outside, filepath.Join(top, "dir"))

	st := compare(t, top, []index.Entry{e}, []index.Entry{e}, "")
	want := []worktree.Change{{Path: "dir/a.txt", Staged: ' ', Unstaged: 'T'}}
	if !slices.Equal(st.Changes, want) {
		t.Fatalf("changes %+v", st.Changes)
	}
}

func linkDir(t *testing.T, target, link string) {
	t.Helper()
	var err error
	if runtime.GOOS == "windows" {
		err = exec.Command("cmd", "/c", "mklink", "/J", link, target).Run()
	} else {
		err = os.Symlink(target, link)
	}
	if err != nil {
		t.Fatalf("link %s: %v", link, err)
	}
}

func TestCompareLinkedFolderThatDiffersInCase(t *testing.T) {
	top := t.TempDir()
	e := put(t, top, "dir/a.txt", "x")
	if err := os.Rename(filepath.Join(top, "dir"), filepath.Join(top, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(top, "moved"), filepath.Join(top, "DIR")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("DIR", filepath.Join(top, "dir")); err != nil {
		t.Skipf("letter case is ignored here, or no symlinks: %v", err)
	}

	st := compare(t, top, []index.Entry{e}, []index.Entry{e}, "")
	want := []worktree.Change{{Path: "dir/a.txt", Staged: ' ', Unstaged: 'T'}}
	if !slices.Equal(st.Changes, want) || !slices.Equal(st.Untracked, []string{"DIR/"}) {
		t.Fatalf("changes %+v, untracked %v", st.Changes, st.Untracked)
	}
}
