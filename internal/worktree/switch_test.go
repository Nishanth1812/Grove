package worktree_test

import (
	"runtime"
	"slices"
	"testing"

	"github.com/Nishanth1812/grove/internal/index"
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
