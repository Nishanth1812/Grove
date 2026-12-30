package main

import (
	"encoding/base64"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

// statusJSON reads "status --json" back, refusing fields it does not know.
func statusJSON(t *testing.T, e *testutil.Env) (got statusReport) {
	t.Helper()
	readJSON(t, output(e, "status", "--json"), &got)
	return got
}

func readJSON(t *testing.T, text string, into any) {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
}

// asShort writes a report the way "status --short" does.
func asShort(r statusReport) string {
	var out strings.Builder
	letter := func(s string) string {
		if s == "" {
			return " "
		}
		return s
	}
	for _, f := range r.Files {
		out.WriteString(letter(f.Staged) + letter(f.Unstaged) + " " + quotePath(f.Path, true) + "\n")
	}
	for _, f := range r.Untracked {
		out.WriteString("?? " + quotePath(f.Path, true) + "\n")
	}
	return out.String()
}

func TestStatusJSON(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	setCommitIdentity(e, "1700000000 +0530")
	if got := output(e, "status", "--json"); got != `{"branch":"main","head":"","merging":"","unfinished":"","files":[],"untracked":[]}` {
		t.Errorf("empty repository: %s", got)
	}

	names := []string{"with space", "it's", "a&b", "ünïcode", "gone", "kept"}
	if runtime.GOOS != "windows" {
		names = append(names, "<&>", `say "hi"`, `back\slash`, "new\nline")
	}
	for _, name := range names {
		e.WriteFile(name, []byte("1\n"))
	}
	e.MustRunGrove("add", ".")
	e.MustRunGrove("commit", "-m", "one")
	for _, name := range names {
		e.WriteFile(name, []byte("changed\n"))
	}
	e.MustRunGrove("add", "with space")
	e.MustRunGrove("rm", "--cached", "gone")
	e.WriteFile("untracked file", []byte("u\n"))

	got := statusJSON(t, e)
	if want := e.MustRunGrove("status", "--short").Stdout; asShort(got) != want {
		t.Errorf("json says\n%s\nshort says\n%s", asShort(got), want)
	}
	if got.Branch != "main" || got.Head != output(e, "rev-parse", "HEAD") {
		t.Errorf("branch %q head %q", got.Branch, got.Head)
	}
	for _, f := range slices.Concat(got.Untracked, []jsonName{got.Files[0].jsonName}) {
		if f.PathBytes != nil {
			t.Errorf("%q has pathBytes", f.Path)
		}
	}

	e.MustRunGrove("add", ".")
	e.MustRunGrove("commit", "-m", "two")
	e.MustRunGrove("checkout", output(e, "rev-parse", "HEAD"))
	if got := statusJSON(t, e); got.Branch != "" || got.Head == "" || len(got.Files) != 0 {
		t.Errorf("detached: %+v", got)
	}
}

func TestStatusJSONDuringAMerge(t *testing.T) {
	t.Parallel()
	p := conflicted(t)
	got := statusJSON(t, p.grove)
	if want := p.grove.MustRunGrove("status", "--short").Stdout; asShort(got) != want {
		t.Errorf("json says\n%s\nshort says\n%s", asShort(got), want)
	}
	if got.Merging != "side" || got.Unfinished != "" {
		t.Errorf("merging %q unfinished %q", got.Merging, got.Unfinished)
	}
	p.grove.WriteFile(".grove/CHECKOUT", []byte(output(p.grove, "rev-parse", "side")+"\n"))
	res := p.grove.MustRunGrove("status", "--json")
	var cut statusReport
	readJSON(t, res.Stdout, &cut)
	if cut.Unfinished != "merge" || !strings.Contains(res.Stderr, "cut short") {
		t.Errorf("unfinished %q, stderr %q", cut.Unfinished, res.Stderr)
	}
}

// A name that is not UTF-8 cannot be a JSON string, so its bytes come too.
func TestJSONNames(t *testing.T) {
	if got := newJSONName("plain"); got.Path != "plain" || got.PathBytes != nil {
		t.Errorf("plain: %+v", got)
	}
	got := newJSONName("bad\xff")
	text, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `"pathBytes":"` + base64.StdEncoding.EncodeToString([]byte("bad\xff")) + `"`
	if !strings.Contains(string(text), want) {
		t.Errorf("%s lacks %s", text, want)
	}
}

func TestLogJSONMatchesGit(t *testing.T) {
	t.Parallel()
	p := sides(t, map[string]string{"f": poem}, map[string]string{"f": "ONE\n" + poem}, map[string]string{"g": "g\n"})
	p.run("merge", "side")
	p.write("h", "h\n")
	p.add(".")
	p.commit("subject \"quoted\" <&>\n\nsecond paragraph")

	var got []commitReport
	readJSON(t, output(p.grove, "log", "--json"), &got)
	var lines []string
	for _, c := range got {
		lines = append(lines, strings.Join([]string{c.ID, strings.Join(c.Parents, " "), c.Author.Name, c.Author.Email, c.Author.Date, c.Message}, "\x00"))
	}
	want := strings.Split(p.git.MustRunGit("log", "--date-order", "--format=%H%x00%P%x00%an%x00%ae%x00%aI%x00%B%x01").Stdout, "\x01\n")
	if want = want[:len(want)-1]; !slices.Equal(lines, want) {
		t.Errorf("log:\ngrove %q\ngit   %q", lines, want)
	}
	// The first commit has no parents, and says so with an empty list.
	if text := output(p.grove, "log", "--json", got[len(got)-1].ID); !strings.Contains(text, `"parents":[]`) {
		t.Errorf("first commit: %s", text)
	}
}

func TestJSONMistakes(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	for _, args := range [][]string{
		{"status", "--json", "--short"},
		{"status", "--jsonx"},
		{"log", "--json", "a", "b"},
		{"log", "a", "--json"},
		{"log", "--json"}, // nothing committed yet
	} {
		if res := e.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %q: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}
}

func TestLogFlags(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	if res := e.RunGrove("log", "--json", "--help"); res.ExitCode != 0 || !strings.Contains(res.Stdout, "grove log [--json] [<rev>]") {
		t.Errorf("help: exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
	for _, args := range [][]string{{"log", "--json", "--unknown"}, {"log", "--unknown"}, {"log", ""}, {"log", "--json", "--json"}} {
		if res := e.RunGrove(args...); res.ExitCode == 0 || !strings.Contains(res.Stderr, "usage:") {
			t.Errorf("grove %q: exit=%d stderr=%q", args, res.ExitCode, res.Stderr)
		}
	}
}
