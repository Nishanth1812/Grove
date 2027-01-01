package oplog_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/oplog"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

var (
	id1 = strings.Repeat("1", 40)
	id2 = strings.Repeat("2", 40)
)

func newRepo(t *testing.T) *repo.Repo {
	t.Helper()
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, ".grove"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &repo.Repo{WorkTree: top, GroveDir: filepath.Join(top, ".grove")}
}

// full uses every kind of line, with names that need quoting.
func full() oplog.Record {
	return oplog.Record{
		N: 1, Status: oplog.Done, Command: "commit -m \"two\\nlines\"", Time: 1700000000,
		Before: oplog.State{Branch: "main", Branches: map[string]string{}, Index: id1},
		After: oplog.State{
			ID:       id2,
			Branches: map[string]string{"main": id1, "a/é": id2},
			Index:    id2,
			Merge:    &refs.Merge{Theirs: id1, Ours: id2, Name: "side", Message: "Merge branch 'side'"},
			Conflicts: []merge.Conflict{
				{Path: "a file \"x\"", Code: "UU"},
				{Path: "b/c", Code: "DU"},
			},
		},
		Files: []oplog.File{
			{Path: "added file", After: oplog.Version{Mode: "100644", ID: id1}},
			{Path: "d/gone", Before: oplog.Version{Mode: "100755", ID: id2}},
		},
	}
}

func TestRecordReadsBackAsWritten(t *testing.T) {
	r := newRepo(t)
	want := full()
	if err := oplog.Write(r, want); err != nil {
		t.Fatal(err)
	}
	got, err := oplog.Read(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestNumbersAndRemove(t *testing.T) {
	r := newRepo(t)
	if got, err := oplog.Numbers(r); err != nil || len(got) != 0 {
		t.Fatalf("with no records: %v %v", got, err)
	}
	for _, n := range []int{2, 10, 1} {
		rec := full()
		rec.N = n
		if err := oplog.Write(r, rec); err != nil {
			t.Fatal(err)
		}
	}
	// A temporary file left by a crash is not a record.
	if err := os.WriteFile(r.Path("undo", ".tmp-1"), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := oplog.Numbers(r); err != nil || !slices.Equal(got, []int{1, 2, 10}) {
		t.Fatalf("got %v %v", got, err)
	}
	if err := oplog.Remove(r, 2); err != nil {
		t.Fatal(err)
	}
	if got, err := oplog.Numbers(r); err != nil || !slices.Equal(got, []int{1, 10}) {
		t.Fatalf("after removing: %v %v", got, err)
	}
}

// Records are read back and acted on, so nothing in them is taken on trust.
func TestDamagedRecordsAreRefused(t *testing.T) {
	r := newRepo(t)
	if err := oplog.Write(r, full()); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(r.Path("undo", "1"))
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string][2]string{
		"another version":     {"grove-undo 1\n", "grove-undo 2\n"},
		"unknown status":      {"status done", "status maybe"},
		"not an ID":           {"before index " + id1, "before index 123"},
		"path outside":        {`"added file"`, `"../outside"`},
		"absolute path":       {`"added file"`, `"/etc/x"`},
		"repository folder":   {`"added file"`, `".grove/config"`},
		"git folder":          {`"added file"`, `"a/.GIT/x"`},
		"bad mode":            {"100755 " + id2, "160000 " + id2},
		"bad branch name":     {`after branch "main"`, `after branch "../x"`},
		"unterminated quote":  {`"added file"`, `"added file`},
		"control characters":  {`command "`, `command "\x1b[2J`},
		"not UTF-8":           {`command "`, `command "\x9b`},
		"unknown line":        {"status done\n", "status done\nsurprise\n"},
		"cut off":             {`"d/gone"` + "\n", `"d/go`},
		"missing final state": {"after index " + id2 + "\n", ""},
	} {
		text := strings.Replace(string(good), change[0], change[1], 1)
		if text == string(good) {
			t.Fatalf("%s: nothing was changed", name)
		}
		if err := os.WriteFile(r.Path("undo", "1"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := oplog.Read(r, 1); err == nil {
			t.Errorf("%s: read without an error", name)
		}
	}
}

// An open record has no state after the command yet.
func TestOpenRecordNeedsNoAfterState(t *testing.T) {
	r := newRepo(t)
	rec := full()
	rec.Status, rec.After = oplog.Open, oplog.State{}
	if err := oplog.Write(r, rec); err != nil {
		t.Fatal(err)
	}
	got, err := oplog.Read(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := got.Status; got != oplog.Open {
		t.Errorf("%+v", got)
	}
}

func TestStrictStructuralValidation(t *testing.T) {
	r := newRepo(t)
	if err := oplog.Write(r, full()); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(r.Path("undo", "1"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"duplicate before index and no after index": strings.Replace(
			strings.Replace(string(good), "before index "+id1+"\n", "before index "+id1+"\nbefore index "+id1+"\n", 1),
			"after index "+id2+"\n", "", 1,
		),
		"missing before head":    strings.Replace(string(good), "before head \"main\" -\n", "", 1),
		"missing after head":     strings.Replace(string(good), "after head \"\" "+id2+"\n", "", 1),
		"missing command":        strings.Replace(string(good), "command \"commit -m \\\"two\\\\nlines\\\"\"\n", "", 1),
		"missing time":           strings.Replace(string(good), "time 1700000000\n", "", 1),
		"duplicate status":       strings.Replace(string(good), "status done\n", "status done\nstatus done\n", 1),
		"duplicate file":         strings.Replace(string(good), "file - - 100644 "+id1+" \"added file\"\n", "file - - 100644 "+id1+" \"added file\"\nfile - - 100644 "+id1+" \"added file\"\n", 1),
		"conflict without merge": strings.Replace(string(good), "after merge "+id1+" "+id2+" \"side\" \"Merge branch 'side'\"\n", "", 1),
		"open with after lines":  strings.Replace(string(good), "status done\n", "status open\n", 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if content == string(good) {
				t.Fatalf("%s: mutation produced identical record", name)
			}
			if err := os.WriteFile(r.Path("undo", "1"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := oplog.Read(r, 1); err == nil {
				t.Fatalf("%s: expected parse error", name)
			}
		})
	}
}

func TestLatestNumber(t *testing.T) {
	r := newRepo(t)
	if n, err := oplog.LatestNumber(r); err != nil || n != 0 {
		t.Fatalf("empty: got %d, %v", n, err)
	}
	for _, num := range []int{3, 12, 7} {
		rec := full()
		rec.N = num
		if err := oplog.Write(r, rec); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := oplog.LatestNumber(r); err != nil || n != 12 {
		t.Fatalf("got %d, %v; want 12", n, err)
	}
}
