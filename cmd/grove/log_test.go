package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

// writes keeps what each write was given.
type writes []string

func (w *writes) Write(p []byte) (int, error) {
	*w = append(*w, string(p))
	return len(p), nil
}

type closedPipe struct{}

func (closedPipe) Write([]byte) (int, error) { return 0, errors.New("the pipe is closed") }

// log gathers its output, but the newest commit is shown at once, what was
// found comes before the error that ends it, and a closed pipe is no failure.
func TestLogWritesInTime(t *testing.T) {
	dir := t.TempDir()
	r, err := repo.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	parent := strings.Repeat("1", 40) // missing, so log ends in an error
	for i, message := range []string{"one", "two", "three"} {
		data := fmt.Sprintf("tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nparent %s\nauthor T <t@e> %d +0000\ncommitter T <t@e> %[2]d +0000\n\n%s\n", parent, i+1, message)
		if parent, err = object.Write(r.Path("objects"), object.TypeCommit, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := refs.UpdateHead(r, refs.Head{Branch: "main"}, parent); err != nil {
		t.Fatal(err)
	}

	var out writes
	app := &cli{cwd: dir, stdin: strings.NewReader(""), stdout: &out, stderr: &out}
	if code := app.run([]string{"log"}); code != 1 {
		t.Fatalf("exit %d, want 1: %q", code, out)
	}
	if !strings.HasPrefix(out[0], "commit "+parent+"\n") || !strings.HasSuffix(out[0], "    three\n") {
		t.Errorf("first write = %q, want the whole newest commit", out[0])
	}
	all := strings.Join(out, "")
	two, one, failed := strings.Index(all, "    two\n"), strings.Index(all, "    one\n"), strings.Index(all, "grove: ")
	if two < 0 || one < two || failed < one {
		t.Errorf("want every commit and then the error:\n%s", all)
	}
	if len(out) > 3 {
		t.Errorf("%d writes for three commits: %q", len(out), out)
	}

	var stderr writes
	app = &cli{cwd: dir, stdin: strings.NewReader(""), stdout: closedPipe{}, stderr: &stderr}
	if code := app.run([]string{"log"}); code != 1 || !strings.Contains(strings.Join(stderr, ""), strings.Repeat("1", 40)) {
		t.Errorf("exit %d, %q: want only the missing commit reported", code, stderr)
	}
}

func TestLogExitsZeroOnClosedRealPipe(t *testing.T) {
	dir := t.TempDir()
	r, err := repo.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	parent := ""
	for i := range 20 {
		var pLine string
		if parent != "" {
			pLine = "parent " + parent + "\n"
		}
		data := fmt.Sprintf("tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\n%sauthor T <t@e> %d +0000\ncommitter T <t@e> %[2]d +0000\n\ncommit %d\n", pLine, i+1, i)
		if parent, err = object.Write(r.Path("objects"), object.TypeCommit, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := refs.UpdateHead(r, refs.Head{Branch: "main"}, parent); err != nil {
		t.Fatal(err)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = pr.Close()
	defer pw.Close()
	var stderr writes
	app := &cli{cwd: dir, stdin: strings.NewReader(""), stdout: pw, stderr: &stderr}
	if code := app.run([]string{"log"}); code != 0 || len(stderr) != 0 {
		t.Fatalf("closed real pipe: exit=%d stderr=%q", code, stderr)
	}
}
