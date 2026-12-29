package worktree_test

import (
	"path/filepath"
	"runtime"
	"slices"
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
