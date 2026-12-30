package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// everything is all that is on disk at dir, repository folders included, with
// the time each file was last written.
func everything(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			got[path] = "folder"
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		got[path] = fmt.Sprintf("%d %q", info.ModTime().UnixNano(), data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// listedAsGit is what a preview should have listed, worked out from how Git's
// merge of the same came out. before is the commit it started from.
func listedAsGit(p pair, before string, stopped bool) []string {
	words := map[string]string{"UU": "both modified", "AA": "both added", "DU": "deleted by us", "UD": "deleted by them"}
	kinds := map[byte]string{'M': "modified:", 'A': "new:", 'D': "deleted:"}
	byPath := map[string]string{}
	line := func(kind, path string) { byPath[path] = fmt.Sprintf("  %-11s%s", kind, quotePath(path, false)) }
	if stopped {
		for _, entry := range strings.Split(p.git.MustRunGit("status", "--porcelain", "--no-renames", "-z").Stdout, "\x00") {
			if entry == "" {
				continue
			}
			code, path := entry[:2], entry[3:]
			if word := words[code]; word != "" {
				line("CONFLICT:", path)
				byPath[path] += " (" + word + ")"
			} else {
				line(kinds[code[0]], path)
			}
		}
	} else {
		fields := strings.Split(p.git.MustRunGit("diff", "--name-status", "--no-renames", "-z", before, "HEAD").Stdout, "\x00")
		for i := 0; i+1 < len(fields); i += 2 {
			line(kinds[fields[i][0]], fields[i+1])
		}
	}
	var lines []string
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		lines = append(lines, byPath[path])
	}
	if len(lines) == 0 {
		lines = []string{"  no files would change"}
	}
	return lines
}

// previewMatchesGit previews the merge of side into main, and compares what it
// said with what Git then does.
func previewMatchesGit(t *testing.T, p pair, header string) {
	t.Helper()
	before := strings.TrimSpace(p.git.MustRunGit("rev-parse", "HEAD").Stdout)
	disk := everything(t, p.grove.Dir)
	res := p.grove.RunGrove("merge", "--preview", "side")
	if now := everything(t, p.grove.Dir); !maps.Equal(now, disk) {
		t.Errorf("the preview changed the disk")
	}
	git := p.git.RunGit("merge", "side")
	stopped := git.ExitCode != 0

	got := strings.Split(strings.TrimSuffix(res.Stdout, "\n"), "\n")
	want := append([]string{header}, listedAsGit(p, before, stopped)...)
	if !slices.Equal(got, want) {
		t.Errorf("preview:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if (res.ExitCode != 0) != stopped {
		t.Errorf("exit = %d (%s), Git's merge stopped: %t", res.ExitCode, res.Stderr, stopped)
	}
	if stopped && !strings.Contains(res.Stderr, "would stop") {
		t.Errorf("stderr = %q", res.Stderr)
	}
}

func TestMergePreviewMatchesGit(t *testing.T) {
	t.Parallel()
	for name, c := range cleanMerges {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			header := "Would merge side into main"
			if c.main == nil {
				header = "Would fast-forward main to side"
			}
			previewMatchesGit(t, sides(t, c.base, c.main, c.side), header)
		})
	}
	t.Run("conflicts", func(t *testing.T) {
		t.Parallel()
		previewMatchesGit(t, sides(t, conflictBase, conflictMain, conflictSide), "Would merge side into main")
	})
	// Two common ancestors that disagree, so the starting point of the merge is
	// itself worked out, from contents that are stored nowhere.
	t.Run("two ancestors", func(t *testing.T) {
		t.Parallel()
		p := sides(t, map[string]string{"f": poem}, map[string]string{"f": "mine\n" + poem}, map[string]string{"f": "theirs\n" + poem})
		p.run("branch", "old")
		cross := func(on, other, resolved, second string) {
			p.run("checkout", on)
			p.grove.RunGrove("merge", other)
			p.git.RunGit("merge", other)
			p.write("f", resolved)
			p.commitAt(second, "resolved on "+on)
		}
		cross("main", "side", "X\n"+poem, "04")
		cross("side", "old", "Y\n"+poem, "05")
		p.run("checkout", "main")
		if got := len(strings.Fields(p.git.MustRunGit("merge-base", "--all", "main", "side").Stdout)); got != 2 {
			t.Fatalf("this history has %d common ancestors, want 2", got)
		}
		previewMatchesGit(t, p, "Would merge side into main")
	})
}

func TestMergePreviewSaysWhatWouldStopIt(t *testing.T) {
	t.Parallel()
	change := map[string]string{"f": "F\n"}
	for name, c := range map[string]struct {
		prepare func(p pair)
		want    string // in stderr
	}{
		"uncommitted change":   {func(p pair) { p.write("a", "edited\n") }, "a changed and not committed"},
		"staged change":        {func(p pair) { p.write("a", "edited\n"); p.add("a") }, "a changed and not committed"},
		"untracked in the way": {func(p pair) { p.write("new", "mine\n") }, "new has changes or is untracked"},
		"unfinished switch": {func(p pair) {
			p.grove.WriteFile(".grove/CHECKOUT", []byte(output(p.grove, "rev-parse", "side")+"\n"))
		}, "unfinished"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := sides(t, map[string]string{"a": "a\n", "f": "f\n"}, nil, map[string]string{"f": change["f"], "new": "n\n"})
			c.prepare(p)
			disk := everything(t, p.grove.Dir)
			res := p.grove.RunGrove("merge", "--preview", "side")
			if res.ExitCode == 0 || !strings.Contains(res.Stderr, c.want) {
				t.Errorf("exit = %d, stderr = %q, want %q", res.ExitCode, res.Stderr, c.want)
			}
			if !strings.Contains(res.Stdout, "  modified:  f\n") {
				t.Errorf("it does not list what would change: %q", res.Stdout)
			}
			if now := everything(t, p.grove.Dir); !maps.Equal(now, disk) {
				t.Errorf("the preview changed the disk")
			}
		})
	}
}

func TestMergePreviewOfNothingAndMistakes(t *testing.T) {
	t.Parallel()
	p := sides(t, map[string]string{"a": "a\n"}, map[string]string{"a": "A\n"}, map[string]string{"a": "A\n"})
	if got := output(p.grove, "merge", "--preview", "side"); got != "Would merge side into main\n  no files would change" {
		t.Errorf("same change on both sides: %q", got)
	}
	if got := output(p.grove, "merge", "--preview", "main"); got != "Already up to date." {
		t.Errorf("already merged: %q", got)
	}
	for _, args := range [][]string{
		{"merge", "--preview"},
		{"merge", "--preview", ""},
		{"merge", "--preview", "--abort"},
		{"merge", "--preview", "side", "main"},
		{"merge", "side", "--preview"},
		{"merge", "--preview", "nothing"},
	} {
		if res := p.grove.RunGrove(args...); res.ExitCode == 0 || res.Stdout != "" {
			t.Errorf("grove %q: exit=%d stdout=%q", args, res.ExitCode, res.Stdout)
		}
	}
	empty := initEnv(t)
	if res := empty.RunGrove("merge", "--preview", "main"); res.ExitCode == 0 {
		t.Error("a preview before the first commit worked")
	}
}

func TestMergePreviewRefusesAsMergeDoes(t *testing.T) {
	t.Parallel()
	refuses := func(t *testing.T, p pair, name, stdout, stderr string) {
		t.Helper()
		disk := everything(t, p.grove.Dir)
		res := p.grove.RunGrove("merge", "--preview", name)
		if res.ExitCode == 0 || !strings.Contains(res.Stdout, stdout) || !strings.Contains(res.Stderr, stderr) {
			t.Errorf("merge --preview %s: exit=%d stdout=%q stderr=%q", name, res.ExitCode, res.Stdout, res.Stderr)
		}
		if now := everything(t, p.grove.Dir); !maps.Equal(now, disk) {
			t.Errorf("the preview changed the disk")
		}
		if res := p.grove.RunGrove("merge", name); res.ExitCode == 0 {
			t.Errorf("merge %s worked, so the preview was wrong to refuse", name)
		}
	}
	t.Run("another command holds the lock", func(t *testing.T) {
		t.Parallel()
		p := sides(t, map[string]string{"f": "f\n"}, nil, map[string]string{"f": "F\n"})
		p.grove.WriteFile(".grove/lock", nil)
		refuses(t, p, "side", "modified:  f", "locked")
		refuses(t, p, "main", "Already up to date.", "locked")
	})
	t.Run("a damaged undo record", func(t *testing.T) {
		t.Parallel()
		p := sides(t, map[string]string{"f": "f\n"}, nil, map[string]string{"f": "F\n"})
		p.grove.WriteFile(".grove/undo/999", []byte("damaged\n"))
		refuses(t, p, "side", "modified:  f", "damaged undo record")
	})
	t.Run("merged already, but a merge is in progress", func(t *testing.T) {
		t.Parallel()
		refuses(t, conflicted(t), "main", "Already up to date.", "unfinished")
	})
	t.Run("merged already, but an undo was cut short", func(t *testing.T) {
		t.Parallel()
		p := sides(t, map[string]string{"f": "f\n"}, nil, map[string]string{"f": "F\n"})
		p.grove.WriteFile(".grove/CHECKOUT", []byte("undo 1\n"))
		refuses(t, p, "main", "Already up to date.", "unfinished")
	})
	t.Run("a record left by a merge that HEAD moved away from", func(t *testing.T) {
		t.Parallel()
		p := conflicted(t)
		base := output(p.grove, "merge-base", "main", "side")
		p.grove.WriteFile(".grove/refs/heads/main", []byte(base+"\n"))
		refuses(t, p, "side", "Would fast-forward", "the next grove merge only says so")
	})
	t.Run("a damaged object where the combined file would go", func(t *testing.T) {
		t.Parallel()
		p := sides(t, map[string]string{"f": poem}, map[string]string{"f": "ONE\n" + poem}, map[string]string{"f": poem + "eight\n"})
		p.grove.WriteFile("probe", []byte("ONE\n"+poem+"eight\n"))
		id := output(p.grove, "hash-object", "probe")
		if err := os.Remove(filepath.Join(p.grove.Dir, "probe")); err != nil {
			t.Fatal(err)
		}
		p.grove.WriteFile(".grove/objects/"+id[:2]+"/"+id[2:], []byte("damaged"))
		refuses(t, p, "side", "modified:  f", "corrupt")
	})
}

// combining is a history whose merge of side combines one file without conflicts.
func combining(t *testing.T) (p pair, combined string) {
	t.Helper()
	p = sides(t, map[string]string{"f": poem}, map[string]string{"f": "ONE\n" + poem}, map[string]string{"f": poem + "eight\n"})
	p.grove.WriteFile("probe", []byte("ONE\n"+poem+"eight\n"))
	combined = output(p.grove, "hash-object", "probe")
	if err := os.Remove(filepath.Join(p.grove.Dir, "probe")); err != nil {
		t.Fatal(err)
	}
	return p, combined
}

// A crash can leave an empty file where an object goes. The merge writes over
// it, so it is no reason to refuse.
func TestMergePreviewOverAnEmptyObjectFile(t *testing.T) {
	t.Parallel()
	p, id := combining(t)
	p.grove.WriteFile(".grove/objects/"+id[:2]+"/"+id[2:], nil)
	if got := output(p.grove, "merge", "--preview", "side"); got != "Would merge side into main\n  modified:  f" {
		t.Errorf("preview: %q", got)
	}
	p.grove.MustRunGrove("merge", "side")
}

// Without a name or a date for the commit, merge must stop before it writes,
// not after.
func TestMergeWithNobodyToCommitAs(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(p pair){
		"no name": func(p pair) {
			p.grove.SetEnv("GROVE_AUTHOR_NAME", "")
			p.grove.WriteFile(".grove/config", []byte("[core]\n\trepositoryformatversion = 0\n"))
		},
		"a date that is not one": func(p pair) { p.grove.SetEnv("GROVE_AUTHOR_DATE", "yesterday") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, _ := combining(t)
			spoil(p)
			before := snapshot(t, p.grove.Dir)
			for _, args := range [][]string{{"merge", "--preview", "side"}, {"merge", "side"}} {
				res := p.grove.RunGrove(args...)
				if res.ExitCode == 0 || !strings.Contains(res.Stderr, "the merge commit could not be made") {
					t.Errorf("grove %q: exit=%d stderr=%q", args, res.ExitCode, res.Stderr)
				}
			}
			if now := snapshot(t, p.grove.Dir); !maps.Equal(now, before) {
				t.Errorf("merge changed files before it failed: %v", now)
			}
			assertNoMerge(t, p.grove)
		})
	}
	// Moving forward makes no commit, so it needs neither.
	t.Run("fast-forward", func(t *testing.T) {
		t.Parallel()
		p := sides(t, map[string]string{"f": "f\n"}, nil, map[string]string{"f": "F\n"})
		p.grove.SetEnv("GROVE_AUTHOR_DATE", "yesterday")
		p.grove.MustRunGrove("merge", "--preview", "side")
		p.grove.MustRunGrove("merge", "side")
	})
}

func TestMergePreviewDetachedWithoutAStagingList(t *testing.T) {
	t.Parallel()
	p := sides(t, map[string]string{"a": "a\n"}, map[string]string{"a": "A\n"}, map[string]string{"b": "b\n"})
	p.grove.MustRunGrove("checkout", output(p.grove, "rev-parse", "HEAD"))
	if err := os.Remove(filepath.Join(p.grove.Dir, ".grove", "grove-index")); err != nil {
		t.Fatal(err)
	}
	disk := everything(t, p.grove.Dir)
	if got := output(p.grove, "merge", "--preview", "side"); got != "Would merge side into HEAD\n  new:       b" {
		t.Errorf("preview: %q", got)
	}
	if now := everything(t, p.grove.Dir); !maps.Equal(now, disk) {
		t.Errorf("the preview changed the disk")
	}
}
