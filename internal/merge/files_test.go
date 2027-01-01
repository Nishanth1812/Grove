package merge_test

import (
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/object"
)

// version is a list of files written as "path=content", with a "*" before the
// content of one that runs.
func version(t *testing.T, objects string, files ...string) []index.Entry {
	t.Helper()
	var out []index.Entry
	for _, f := range files {
		path, content, _ := strings.Cut(f, "=")
		mode := object.ModeFile
		if rest, ok := strings.CutPrefix(content, "*"); ok {
			mode, content = object.ModeExec, rest
		}
		id, err := object.Write(objects, object.TypeBlob, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, index.Entry{Mode: mode, ID: id, Path: path})
	}
	return out
}

// show writes a list of files back as version reads them.
func show(t *testing.T, objects string, entries []index.Entry) string {
	t.Helper()
	var out []string
	for _, e := range entries {
		obj, err := object.Read(objects, e.ID)
		if err != nil {
			t.Fatal(err)
		}
		mark := ""
		if e.Mode == object.ModeExec {
			mark = "*"
		}
		out = append(out, e.Path+"="+mark+string(obj.Data))
	}
	return strings.Join(out, " ")
}

func TestFiles(t *testing.T) {
	objects := t.TempDir()
	const lines, mine, theirs = "f=a\nb\nc\n", "f=A\nb\nc\n", "f=a\nb\nC\n"
	for name, c := range map[string]struct {
		base, ours, theirs []string
		folder, staged     string // staged only when it differs from folder
		conflicts          string
	}{
		"nothing changed":      {[]string{"f=1"}, []string{"f=1"}, []string{"f=1"}, "f=1", "", ""},
		"theirs changed":       {[]string{"f=1"}, []string{"f=1"}, []string{"f=2"}, "f=2", "", ""},
		"ours changed":         {[]string{"f=1"}, []string{"f=2"}, []string{"f=1"}, "f=2", "", ""},
		"theirs deleted":       {[]string{"f=1"}, []string{"f=1"}, nil, "", "", ""},
		"both deleted":         {[]string{"f=1"}, nil, nil, "", "", ""},
		"added on one side":    {nil, []string{"a=1"}, []string{"b=2"}, "a=1 b=2", "", ""},
		"added alike":          {nil, []string{"f=1"}, []string{"f=1"}, "f=1", "", ""},
		"different lines":      {[]string{lines}, []string{mine}, []string{theirs}, "f=A\nb\nC\n", "", ""},
		"we deleted":           {[]string{"f=1"}, nil, []string{"f=2"}, "f=2", "", "DU f"},
		"they deleted":         {[]string{"f=1"}, []string{"f=2"}, nil, "f=2", "", "UD f"},
		"binary":               {[]string{"f=\x001"}, []string{"f=\x002"}, []string{"f=\x003"}, "f=\x002", "", "UU f"},
		"mode from them":       {[]string{"f=1"}, []string{"f=2"}, []string{"f=*1"}, "f=*2", "", ""},
		"added with two modes": {nil, []string{"f=1"}, []string{"f=*1"}, "f=1", "", "AA f"},
		"same line": {[]string{"f=1\n"}, []string{"f=2\n"}, []string{"f=3\n"},
			"f=<<<<<<< HEAD\n2\n||||||| abc1234\n1\n=======\n3\n>>>>>>> side\n", "f=2\n", "UU f"},
		"added differently": {nil, []string{"f=2\n"}, []string{"f=3\n"},
			"f=<<<<<<< HEAD\n2\n||||||| abc1234\n=======\n3\n>>>>>>> side\n", "f=2\n", "AA f"},
		"a folder emptied by them": {[]string{"d/a=1"}, []string{"d/a=1"}, []string{"d=2"}, "d=2", "", ""},
		"JSON keys": {[]string{`f.JSON={"a":1}`}, []string{`f.JSON={"a":1,"b":2}`}, []string{`f.JSON={"a":1,"c":3}`},
			`f.JSON={"a":1,"b":2,"c":3}`, "", ""},
		"JSON keys in a file of another kind": {[]string{`f={"a":1}`}, []string{`f={"a":2}`}, []string{`f={"a":3}`},
			"f=<<<<<<< HEAD\n{\"a\":2}\n||||||| abc1234\n{\"a\":1}\n=======\n{\"a\":3}\n>>>>>>> side\n", `f={"a":2}`, "UU f"},
		"JSON key clash": {[]string{`f.json={"a":1}`}, []string{`f.json={"a":2}`}, []string{`f.json={"a":3}`},
			"f.json=<<<<<<< HEAD\n{\"a\":2}\n||||||| abc1234\n{\"a\":1}\n=======\n{\"a\":3}\n>>>>>>> side\n", `f.json={"a":2}`, "UU f.json"},
		"JSON clash that lines miss": {[]string{"f.json=[\n1,\n2,\n3\n]"}, []string{"f.json=[\n0,\n2,\n3\n]"}, []string{"f.json=[\n1,\n2,\n4\n]"},
			"f.json=[\n0,\n2,\n3\n]", "", "UU f.json"},
		"JSON added twice": {nil, []string{`f.json={"a":2}`}, []string{`f.json={"b":3}`},
			"f.json=<<<<<<< HEAD\n{\"a\":2}\n||||||| abc1234\n=======\n{\"b\":3}\n>>>>>>> side\n", `f.json={"a":2}`, "AA f.json"},
	} {
		res, err := merge.Files(merge.Blobs{Dir: objects}, version(t, objects, c.base...), version(t, objects, c.ours...), version(t, objects, c.theirs...), labels)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		staged := c.staged
		if staged == "" {
			staged = c.folder
		}
		var conflicts []string
		for _, k := range res.Conflicts {
			conflicts = append(conflicts, k.Code+" "+k.Path)
		}
		if got := show(t, objects, res.Folder); got != c.folder {
			t.Errorf("%s: folder %q, want %q", name, got, c.folder)
		}
		if got := show(t, objects, res.Staged); got != staged {
			t.Errorf("%s: staged %q, want %q", name, got, staged)
		}
		if got := strings.Join(conflicts, ","); got != c.conflicts {
			t.Errorf("%s: conflicts %q, want %q", name, got, c.conflicts)
		}
	}
}

func TestFilesRefuses(t *testing.T) {
	objects := t.TempDir()
	v := func(files ...string) []index.Entry { return version(t, objects, files...) }
	if _, err := merge.Files(merge.Blobs{Dir: objects}, nil, v("d=1"), v("d/a=2"), labels); err == nil || !strings.Contains(err.Error(), `"d"`) {
		t.Errorf("file against folder: %v", err)
	}
	gone := []index.Entry{{Mode: object.ModeFile, ID: strings.Repeat("1", 40), Path: "f"}}
	if _, err := merge.Files(merge.Blobs{Dir: objects}, v("f=1"), v("f=2"), gone, labels); err == nil {
		t.Error("missing blob: expected an error")
	}
}
