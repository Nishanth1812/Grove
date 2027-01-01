package worktree_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/worktree"
)

func paths(entries []index.Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Path)
	}
	return out
}

func TestPlanSwitchTouchesOnlyWhatDiffers(t *testing.T) {
	from := []index.Entry{entry(t, "changed", "1"), entry(t, "gone", "g"), entry(t, "runs", "r"), entry(t, "same", "s")}
	to := []index.Entry{entry(t, "added", "a"), entry(t, "changed", "2"), entry(t, "runs", "r"), entry(t, "same", "s")}
	to[2].Mode = "100755"

	s, err := worktree.PlanSwitch(from, to, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(s.Write); !slices.Equal(got, []string{"added", "changed", "runs"}) {
		t.Errorf("write %q", got)
	}
	if got := paths(s.Delete); !slices.Equal(got, []string{"gone"}) {
		t.Errorf("delete %q", got)
	}
}

func TestPlanSwitchRefusesNamesTheDiskCannotHoldApart(t *testing.T) {
	for _, to := range [][]string{
		{"a.txt", "A.txt"},
		{"Dir/x", "dir/y"},
		{"Dir/x", "dir"},
		{"a/B/c", "a/b"},
	} {
		var entries []index.Entry
		for _, p := range to {
			entries = append(entries, entry(t, p, p))
		}
		if _, err := worktree.PlanSwitch(nil, entries, true); err == nil {
			t.Errorf("%q accepted where case is ignored", to)
		}
		if _, err := worktree.PlanSwitch(nil, entries, false); err != nil {
			t.Errorf("%q refused where case matters: %v", to, err)
		}
	}
	// A rename that only changes case is not a clash.
	s, err := worktree.PlanSwitch([]index.Entry{entry(t, "Name", "n")}, []index.Entry{entry(t, "name", "n")}, true)
	if err != nil || len(s.Write) != 1 || len(s.Delete) != 1 {
		t.Errorf("case rename: %+v, %v", s, err)
	}
}

func TestPlanSwitchRefusesNamesWindowsCannotWrite(t *testing.T) {
	for _, name := range []string{"dot.", "space ", "d./x", "a?b", "a:b", "a\tb", `q"q`} {
		_, err := worktree.PlanSwitch(nil, []index.Entry{entry(t, name, "x")}, false)
		if refused := err != nil; refused != (runtime.GOOS == "windows") {
			t.Errorf("%q: refused=%v (%v)", name, refused, err)
		}
	}
}

// stored is put without the file: a version the object store holds.
func stored(t *testing.T, objects, path, data string) index.Entry {
	t.Helper()
	if _, err := object.Write(objects, object.TypeBlob, []byte(data)); err != nil {
		t.Fatal(err)
	}
	return entry(t, path, data)
}

func TestSwitchCheck(t *testing.T) {
	for _, c := range []struct {
		name     string
		from, to map[string]string // path to content, as committed
		disk     map[string]string // the folder; nil means as from
		refused  bool
	}{
		{"clean", map[string]string{"a": "1", "gone": "g"}, map[string]string{"a": "2", "new/b": "b"}, nil, false},
		{"other files are left alone", map[string]string{"a": "1"}, map[string]string{"a": "2"}, map[string]string{"a": "1", "mine": "m"}, false},
		{"edited file to overwrite", map[string]string{"a": "1"}, map[string]string{"a": "2"}, map[string]string{"a": "edit"}, true},
		{"edited file to delete", map[string]string{"a": "1"}, map[string]string{}, map[string]string{"a": "edit"}, true},
		{"untracked file in the way", map[string]string{}, map[string]string{"a": "2"}, map[string]string{"a": "mine"}, true},
		{"even one with the same content", map[string]string{}, map[string]string{"a": "2"}, map[string]string{"a": "2"}, true},
		{"untracked file where a folder goes", map[string]string{}, map[string]string{"d/a": "2"}, map[string]string{"d": "mine"}, true},
		{"tracked file becomes a folder", map[string]string{"d": "1"}, map[string]string{"d/a": "2"}, nil, false},
		{"tracked folder becomes a file", map[string]string{"d/e/a": "1"}, map[string]string{"d": "2"}, nil, false},
		{"untracked file in a folder that becomes a file", map[string]string{"d/a": "1"}, map[string]string{"d": "2"}, map[string]string{"d/a": "1", "d/mine": "m"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			top, objects := t.TempDir(), t.TempDir()
			var from, to []index.Entry
			for path, data := range c.from {
				from = append(from, stored(t, objects, path, data))
			}
			for path, data := range c.to {
				to = append(to, stored(t, objects, path, data))
			}
			disk := c.disk
			if disk == nil {
				disk = c.from
			}
			for path, data := range disk {
				writeData(t, filepath.Join(top, filepath.FromSlash(path)), data)
			}
			s, err := worktree.PlanSwitch(from, to, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Check(top, objects, from, false); (err != nil) != c.refused {
				t.Fatalf("Check = %v, refused should be %v", err, c.refused)
			}
		})
	}
}

func TestSwitchCheckAfterAnInterruption(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	from := []index.Entry{stored(t, objects, "a", "old"), stored(t, objects, "d", "old")}
	to := []index.Entry{stored(t, objects, "a", "new"), stored(t, objects, "d/x", "new")}
	s, err := worktree.PlanSwitch(from, to, false)
	if err != nil {
		t.Fatal(err)
	}
	known := append(slices.Clone(from), to...)
	// Half done: a already holds the new version and d is already a folder.
	writeData(t, filepath.Join(top, "a"), "new")
	writeData(t, filepath.Join(top, "d", "x"), "new")
	if err := s.Check(top, objects, known, false); err != nil {
		t.Fatalf("either version should do: %v", err)
	}
	writeData(t, filepath.Join(top, "a"), "edit")
	if err := s.Check(top, objects, known, false); err == nil {
		t.Fatal("an edit made meanwhile would be lost")
	}
}

func TestSwitchCheckRefusesALinkedFolderAndAMissingObject(t *testing.T) {
	top, objects, outside := t.TempDir(), t.TempDir(), t.TempDir()
	linkDir(t, outside, filepath.Join(top, "d"))
	s, err := worktree.PlanSwitch(nil, []index.Entry{stored(t, objects, "d/x", "x")}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(top, objects, nil, false); err == nil {
		t.Error("would write through a link")
	}
	s, err = worktree.PlanSwitch(nil, []index.Entry{entry(t, "x", "never stored")}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(top, objects, nil, false); err == nil {
		t.Error("would start a switch it cannot finish")
	}
}

// folder returns every file under top with its content.
func folder(t *testing.T, top string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(top, path)
		found[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestSwitchApply(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	tmp := filepath.Join(t.TempDir(), "tmp")
	files := func(content map[string]string) []index.Entry {
		var out []index.Entry
		for _, path := range slices.Sorted(maps.Keys(content)) {
			out = append(out, stored(t, objects, path, content[path]))
		}
		return out
	}
	one := map[string]string{"same": "s", "changed": "1", "Name": "n", "file": "f", "folder/deep/a": "a", "only/one": "o"}
	two := map[string]string{"same": "s", "changed": "2", "name": "n", "file/inside": "i", "folder": "now a file", "new/er/b": "b"}
	for path, data := range one {
		writeData(t, filepath.Join(top, filepath.FromSlash(path)), data)
	}
	writeData(t, filepath.Join(top, "untracked"), "mine")

	for _, step := range []struct{ from, to map[string]string }{{one, two}, {two, one}} {
		s, err := worktree.PlanSwitch(files(step.from), files(step.to), false)
		if err != nil {
			t.Fatal(err)
		}
		// Twice, as when a run that was cut short is run again.
		for range 2 {
			written, err := s.Apply(top, objects, tmp)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range written {
				info, err := os.Lstat(filepath.Join(top, filepath.FromSlash(e.Path)))
				if err != nil || info.Size() != e.Size || info.ModTime().UnixNano() != e.MTime {
					t.Errorf("%s: entry %+v does not describe the file: %v", e.Path, e, err)
				}
			}
			want := maps.Clone(step.to)
			want["untracked"] = "mine"
			if got := folder(t, top); !maps.Equal(got, want) {
				t.Fatalf("folder holds %q, want %q", got, want)
			}
		}
		if _, err := os.Lstat(filepath.Join(top, "only")); step.to["only/one"] == "" && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("an emptied folder is left: %v", err)
		}
	}
}

func TestSwitchApplyExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot tell whether a file is executable")
	}
	top, objects := t.TempDir(), t.TempDir()
	to := []index.Entry{stored(t, objects, "run", "r")}
	to[0].Mode = object.ModeExec
	s, err := worktree.PlanSwitch(nil, to, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(top, objects, filepath.Join(t.TempDir(), "tmp")); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(top, "run")); err != nil || info.Mode()&0o100 == 0 {
		t.Fatalf("not executable: %v %v", info.Mode(), err)
	}
}

// Windows also opens a long name by a short one such as LONGFI~1. A commit
// that holds both must still end up with two files.
func TestSwitchKeepsShortLookingNamesApart(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	want := map[string]string{}
	var to []index.Entry
	for _, path := range []string{ // in path order
		"a.html", "a5fab~1.htm",
		"d/longfoldername/x~1", "d/longfo~1/y",
		"longfi~1.txt", "longfilename.txt",
		"longfo~1", "longfoldername/a",
		"résumé long name.txt", "rsumlo~1.txt",
		// Short enough to be short names, but not real ones, so they get their own.
		"p1/a b~1", "p1/ab~1~1",
		"p2/.a~1", "p2/a~1~1",
		"p3/a é~1", "p3/a~1~1",
		"p4/a b~1/f", "p4/ab~1~1/f",
		"p5/.a~1/x", "p5/a~1~1/y",
	} {
		to = append(to, stored(t, objects, path, path))
		want[path] = path
	}
	slices.SortFunc(to, func(a, b index.Entry) int { return strings.Compare(a.Path, b.Path) })
	s, err := worktree.PlanSwitch(nil, to, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(top, objects, nil, true); err != nil {
		t.Fatal(err)
	}
	written, err := s.Apply(top, objects, filepath.Join(t.TempDir(), "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if got := folder(t, top); !maps.Equal(got, want) {
		t.Fatalf("folder holds %q", got)
	}
	if len(written) != len(to) {
		t.Fatalf("%d entries for %d files", len(written), len(to))
	}
}

// A short name for something already there, which could be .grove itself, must
// not be written through.
func TestSwitchCheckRefusesAShortNameOfSomethingElse(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	writeData(t, filepath.Join(top, "longfoldername", "keep"), "k")
	if _, err := os.Lstat(filepath.Join(top, "LONGFO~1")); err != nil {
		t.Skip("this disk makes no short names")
	}
	s, err := worktree.PlanSwitch(nil, []index.Entry{stored(t, objects, "LONGFO~1/x", "x")}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(top, objects, nil, false); err == nil {
		t.Fatal("would write into a folder of another name")
	}
}

func TestSwitchApplyReplacesAReadOnlyFile(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	from := []index.Entry{stored(t, objects, "a", "old")}
	to := []index.Entry{stored(t, objects, "a", "new")}
	writeData(t, filepath.Join(top, "a"), "old")
	if err := os.Chmod(filepath.Join(top, "a"), 0o444); err != nil {
		t.Fatal(err)
	}
	s, err := worktree.PlanSwitch(from, to, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(top, objects, filepath.Join(t.TempDir(), "tmp")); err != nil {
		t.Fatal(err)
	}
	if got := folder(t, top); got["a"] != "new" {
		t.Fatalf("folder holds %q", got)
	}
}

func TestSwitchCheckWhereCaseIsIgnored(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	if !worktree.FoldsCase(filepath.Join(mkdir(t, top, "probe"))) {
		t.Skip("this disk tells letter cases apart")
	}
	from := []index.Entry{stored(t, objects, "Name", "n")}
	to := []index.Entry{stored(t, objects, "name", "n")}
	writeData(t, filepath.Join(top, "Name"), "n")
	s, err := worktree.PlanSwitch(from, to, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(top, objects, from, true); err != nil {
		t.Fatalf("a change of letter case: %v", err)
	}
	writeData(t, filepath.Join(top, "Name"), "edit")
	if err := s.Check(top, objects, from, true); err == nil {
		t.Fatal("an edit would be lost")
	}
}

func TestFoldsCaseAsksTheDisk(t *testing.T) {
	top := t.TempDir()
	lower := worktree.FoldsCase(mkdir(t, top, "lower"))
	if upper := worktree.FoldsCase(mkdir(t, top, "UPPER")); upper != lower {
		t.Fatalf("lower says %v, UPPER says %v", lower, upper)
	}
}

func TestSwitchRefusesALinkWhereItWouldDeleteAndAnObjectThatIsNoFile(t *testing.T) {
	top, objects, outside := t.TempDir(), t.TempDir(), t.TempDir()
	linkDir(t, outside, filepath.Join(top, "d"))
	writeData(t, filepath.Join(outside, "x"), "x")
	s, err := worktree.PlanSwitch([]index.Entry{stored(t, objects, "d/x", "x")}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(top, objects, []index.Entry{stored(t, objects, "d/x", "x")}, false); err == nil {
		t.Error("would delete through a link")
	}

	tree, err := object.Write(objects, object.TypeTree, nil)
	if err != nil {
		t.Fatal(err)
	}
	bad := worktree.Switch{Write: []index.Entry{{Mode: object.ModeFile, ID: tree, Path: "t"}}}
	tmp := filepath.Join(t.TempDir(), "tmp")
	if _, err := bad.Apply(top, objects, tmp); err == nil {
		t.Error("wrote a tree as a file")
	}
}

func mkdir(t *testing.T, top, name string) string {
	t.Helper()
	dir := filepath.Join(top, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A switch from a short name to the long one it now stands for, or back, can be
// cut short after the files are in place. It must still finish or undo.
func TestSwitchBetweenAShortNameAndItsLongOne(t *testing.T) {
	for short, long := range map[string]string{"longfi~1.txt": "longfilename.txt", "longfo~1/x": "longfoldername/x"} {
		top, objects := t.TempDir(), t.TempDir()
		tmp := filepath.Join(t.TempDir(), "tmp")
		a := []index.Entry{stored(t, objects, short, "short")}
		b := []index.Entry{stored(t, objects, long, "long")}
		known := slices.Concat(a, b)
		do := func(what string, from, to []index.Entry) {
			t.Helper()
			s, err := worktree.PlanSwitch(from, to, true)
			if err == nil {
				err = s.Check(top, objects, known, true)
			}
			if err == nil {
				_, err = s.Apply(top, objects, tmp)
			}
			if err != nil {
				t.Fatalf("%s, %s: %v", short, what, err)
			}
			want := map[string]string{to[0].Path: "short"}
			if to[0].Path == long {
				want = map[string]string{long: "long"}
			}
			if got := folder(t, top); !maps.Equal(got, want) {
				t.Fatalf("%s, %s: folder holds %q", short, what, got)
			}
		}
		writeData(t, filepath.Join(top, filepath.FromSlash(short)), "short")
		do("to the long name", a, b)
		do("finishing that again", a, b)
		do("back", b, a)
		do("finishing that again", b, a)
		do("there once more", a, b)
		do("undoing from there", b, a)
	}
}

func TestPlanSwitchRefusesNamesTooLongOrNotText(t *testing.T) {
	for _, c := range []struct {
		path    string
		refused bool
	}{
		{"new/" + strings.Repeat("x", 256), true},
		{strings.Repeat("x", 256) + "/f", true},
		{"new/" + strings.Repeat("x", 255), false},
		{strings.Repeat("\u65e5", 100), runtime.GOOS != "windows"}, // 300 bytes, 100 characters
		{"caf\xe9", runtime.GOOS == "windows" || runtime.GOOS == "darwin"},
	} {
		_, err := worktree.PlanSwitch(nil, []index.Entry{{Mode: object.ModeFile, ID: strings.Repeat("0", 40), Path: c.path}}, false)
		if (err != nil) != c.refused {
			t.Errorf("%.20q: %v, refused should be %v", c.path, err, c.refused)
		}
	}
}

func TestApplyThatFailsLeavesAReadOnlyFileReadOnly(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows has to clear read-only to replace a file")
	}
	top, objects := t.TempDir(), t.TempDir()
	full := filepath.Join(top, "a")
	writeData(t, full, "old")
	if err := os.Chmod(full, 0o444); err != nil {
		t.Fatal(err)
	}
	// A file that is held open cannot be replaced.
	f, err := os.Open(full)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	s := worktree.Switch{Write: []index.Entry{stored(t, objects, "a", "new")}}
	if _, err := s.Apply(top, objects, filepath.Join(t.TempDir(), "tmp")); err == nil {
		t.Fatal("expected the write to fail")
	}
	info, err := os.Lstat(full)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o200 != 0 {
		t.Errorf("mode is %v, want read-only", info.Mode())
	}
}

// With Keep set, what would be lost is handed over instead of refused.
func TestCheckHandsOverWhatItWouldOverwrite(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	writeData(t, filepath.Join(top, "written"), "mine 1")
	writeData(t, filepath.Join(top, "deleted"), "mine 2")
	writeData(t, filepath.Join(top, "clean"), "old")
	writeData(t, filepath.Join(top, "way"), "mine 3")
	old := stored(t, objects, "clean", "old")
	s := worktree.Switch{
		Write:  []index.Entry{stored(t, objects, "written", "new"), stored(t, objects, "clean", "new")},
		Delete: []index.Entry{stored(t, objects, "deleted", "old")},
	}
	kept := map[string]string{}
	s.Keep = func(path string, data []byte) error {
		kept[path] = string(data)
		return nil
	}
	if err := s.Check(top, objects, []index.Entry{old}, false); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"written": "mine 1", "deleted": "mine 2"}; !maps.Equal(kept, want) {
		t.Errorf("kept %q, want %q", kept, want)
	}

	s.Keep = func(string, []byte) error { return errors.New("disk full") }
	if err := s.Check(top, objects, []index.Entry{old}, false); err == nil {
		t.Error("a file that could not be kept must stop the switch")
	}
	// Something in the way that the switch does not touch is still refused.
	s = worktree.Switch{Write: []index.Entry{stored(t, objects, "way/inside", "x")}, Keep: func(string, []byte) error { return nil }}
	if err := s.Check(top, objects, nil, false); err == nil {
		t.Error("a file in the way of a folder must be refused")
	}
}

// Files are read several at a time, but the refusal, and what Keep is given,
// are in the order of the paths, as if they were read one by one.
func TestSwitchCheckReportsTheFirstPathInOrder(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	var s worktree.Switch
	for i := range 40 {
		name := fmt.Sprintf("f%02d", i)
		writeData(t, filepath.Join(top, name), "mine")
		s.Write = append(s.Write, stored(t, objects, name, "new"))
	}
	writeData(t, filepath.Join(top, "way"), "mine") // in the way of the last path
	s.Write = append(s.Write, stored(t, objects, "way/inside", "x"))

	for range 20 {
		if err := s.Check(top, objects, nil, false); err == nil || !strings.HasPrefix(err.Error(), "f00 ") {
			t.Fatalf("err = %v, want f00 refused", err)
		}
	}
	var kept []string
	s.Keep = func(path string, _ []byte) error {
		kept = append(kept, path)
		return nil
	}
	if err := s.Check(top, objects, nil, false); err == nil || !strings.HasPrefix(err.Error(), "way ") {
		t.Fatalf("err = %v, want way refused", err)
	}
	if len(kept) != 40 || !slices.IsSorted(kept) {
		t.Errorf("kept %q, want the 40 files before it, in order", kept)
	}
}

func TestSwitchApplyDetectsConcurrentEditAfterCheck(t *testing.T) {
	top, objects := t.TempDir(), t.TempDir()
	from := []index.Entry{stored(t, objects, "a", "old"), stored(t, objects, "del", "bye")}
	to := []index.Entry{stored(t, objects, "a", "new"), stored(t, objects, "created", "fresh")}
	writeData(t, filepath.Join(top, "a"), "old")
	writeData(t, filepath.Join(top, "del"), "bye")

	// Concurrent modification before overwrite.
	s, err := worktree.PlanSwitch(from, to, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(top, objects, from, false); err != nil {
		t.Fatal(err)
	}
	writeData(t, filepath.Join(top, "a"), "concurrent user edit")
	if _, err := s.Apply(top, objects, filepath.Join(t.TempDir(), "tmp")); err == nil {
		t.Fatal("Apply overwrote a file modified after Check")
	}
	if got := folder(t, top)["a"]; got != "concurrent user edit" {
		t.Fatalf("concurrent edit lost: got %q", got)
	}

	// Concurrent creation of an untracked file at a target write path.
	writeData(t, filepath.Join(top, "a"), "old")
	writeData(t, filepath.Join(top, "del"), "bye")
	s, err = worktree.PlanSwitch(from, to, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(top, objects, from, false); err != nil {
		t.Fatal(err)
	}
	writeData(t, filepath.Join(top, "created"), "untracked appeared")
	if _, err := s.Apply(top, objects, filepath.Join(t.TempDir(), "tmp")); err == nil {
		t.Fatal("Apply overwrote a file created after Check")
	}
	if got := folder(t, top)["created"]; got != "untracked appeared" {
		t.Fatalf("created file lost: got %q", got)
	}
}
