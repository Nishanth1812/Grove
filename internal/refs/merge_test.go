package refs_test

import (
	"os"
	"reflect"
	"testing"

	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/refs"
)

func TestMergeRecords(t *testing.T) {
	r := newRepo(t)
	if _, merging, err := refs.ReadMerge(r); merging || err != nil {
		t.Fatalf("before any merge: %v %v", merging, err)
	}
	m := refs.Merge{Theirs: idA, Ours: idB, Name: "side", Message: "Merge branch 'side'"}
	must(t, refs.BeginMerge(r, m))
	if got, merging, err := refs.ReadMerge(r); !merging || err != nil || got != m {
		t.Errorf("read back %+v %v %v", got, merging, err)
	}
	conflicts := []merge.Conflict{{Path: "a b/c d", Code: "UU"}, {Path: "new\nline", Code: "DU"}}
	must(t, refs.WriteConflicts(r, conflicts))
	if got, err := refs.ReadConflicts(r); err != nil || !reflect.DeepEqual(got, conflicts) {
		t.Errorf("conflicts read back %q %v", got, err)
	}
	must(t, refs.WriteConflicts(r, nil))
	if got, err := refs.ReadConflicts(r); err != nil || got != nil {
		t.Errorf("after clearing: %q %v", got, err)
	}
	must(t, refs.EndMerge(r))
	must(t, refs.EndMerge(r)) // nothing to remove is fine
	if _, merging, err := refs.ReadMerge(r); merging || err != nil {
		t.Errorf("after the merge: %v %v", merging, err)
	}

	for _, bad := range []refs.Merge{{Theirs: "no", Ours: idB}, {Theirs: idA, Ours: idB, Name: "a\nb"}} {
		if err := refs.BeginMerge(r, bad); err == nil {
			t.Errorf("BeginMerge(%+v): expected an error", bad)
		}
	}
	for file, data := range map[string]string{"MERGE_HEAD": idA + "\n", "MERGE_CONFLICTS": "nonsense\x00"} {
		must(t, os.WriteFile(r.Path(file), []byte(data), 0o644))
		_, _, errMerge := refs.ReadMerge(r)
		_, errConflicts := refs.ReadConflicts(r)
		if errMerge == nil && errConflicts == nil {
			t.Errorf("damaged %s was accepted", file)
		}
		must(t, os.Remove(r.Path(file)))
	}
}
