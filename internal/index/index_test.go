package index_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	if !strings.HasPrefix(string(data), "grove-index 1\n") || strings.Count(string(data), "\n") != 4 {
		t.Fatalf("want a version line and one line per file:\n%s", data)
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
		"newer version":       "grove-index 2\n" + line("a"),
		"cut off":             "grove-index 1\n100644 " + id + " 6 0 \"a\"",
		"missing field":       "grove-index 1\n100644 " + id + " 6 \"a\"\n",
		"folder mode":         "grove-index 1\n40000 " + id + " 6 0 \"a\"\n",
		"short ID":            "grove-index 1\n100644 ce01 6 0 \"a\"\n",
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
