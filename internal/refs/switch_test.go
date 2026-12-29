package refs_test

import (
	"os"
	"testing"

	"github.com/Nishanth1812/grove/internal/refs"
)

func TestSwitchRecord(t *testing.T) {
	r := newRepo(t)
	check := func(want string) {
		t.Helper()
		if got, err := refs.PendingSwitch(r); err != nil || got != want {
			t.Fatalf("PendingSwitch = %q, %v; want %q", got, err, want)
		}
	}
	check("")
	must(t, refs.EndSwitch(r)) // nothing to remove is fine
	must(t, refs.BeginSwitch(r, idA))
	check(idA)
	if err := refs.BeginSwitch(r, "nope"); err == nil {
		t.Error("recorded something that is no commit ID")
	}
	check(idA)
	must(t, refs.EndSwitch(r))
	check("")

	for _, damaged := range []func(){
		func() { must(t, os.WriteFile(r.Path("CHECKOUT"), []byte("half"), 0o644)) },
		func() { must(t, os.Remove(r.Path("CHECKOUT"))); must(t, os.Mkdir(r.Path("CHECKOUT"), 0o755)) },
	} {
		damaged()
		if got, err := refs.PendingSwitch(r); err == nil {
			t.Errorf("PendingSwitch = %q for a damaged record", got)
		}
	}
}
