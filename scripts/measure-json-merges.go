//go:build ignore

// Replays the merges of a Git repository on the JSON files that both sides
// changed, and compares what Git and Grove make of them with what was committed.
// It only reads the repository, apart from fetching contents it lacks.
//
//	go run scripts/measure-json-merges.go [-n merges] <clone>
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/object"
)

type file struct {
	commit, path string
	ids          [4]string // base, ours, theirs, committed
}

var repo string

func git(in string, args ...string) []byte {
	cmd := exec.Command("git", append([]string{"-C", repo, "-c", "maintenance.auto=false", "-c", "gc.auto=0"}, args...)...)
	cmd.Stdin, cmd.Stderr = strings.NewReader(in), os.Stderr
	out, err := cmd.Output()
	if err != nil {
		log.Fatalf("git %s: %v", args[0], err)
	}
	return out
}

func each(n int, f func(i int)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range n {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			f(i)
		}()
	}
	wg.Wait()
}

// changed maps each JSON file modified from one commit to another to its old
// and new contents.
func changed(from, to string) map[string][2]string {
	fields := strings.Split(string(git("", "diff-tree", "-r", "-z", "--no-renames", from, to, "--", "*.json")), "\x00")
	out := map[string][2]string{}
	for i := 0; i+1 < len(fields); i += 2 {
		f := strings.Fields(fields[i]) // :mode mode old new status
		if len(f) == 5 && f[4] == "M" {
			out[fields[i+1]] = [2]string{f[2], f[3]}
		}
	}
	return out
}

func find(limit int) (merges int, files []file) {
	lines := strings.Split(strings.TrimSpace(string(git("", "rev-list", "--min-parents=2", "--max-parents=2", "--parents", "-n", strconv.Itoa(limit), "HEAD"))), "\n")
	found := make([][]file, len(lines))
	each(len(lines), func(i int) {
		c := strings.Fields(lines[i])
		if len(c) != 3 {
			return
		}
		base, err := exec.Command("git", "-C", repo, "merge-base", c[1], c[2]).Output()
		if err != nil {
			return // no shared history
		}
		b := strings.TrimSpace(string(base))
		if b == c[1] || b == c[2] {
			return
		}
		ours, theirs := changed(b, c[1]), changed(b, c[2])
		for path, o := range ours {
			if t, both := theirs[path]; both && o[1] != t[1] && !strings.ContainsRune(path, '\n') {
				found[i] = append(found[i], file{c[0], path, [4]string{o[0], o[1], t[1], ""}})
			}
		}
	})
	files = slices.Concat(found...)
	// Listing a tree fetches nothing. A file the merge deleted or moved has
	// nothing to compare with.
	each(len(files), func(i int) {
		f := &files[i]
		if entry := strings.Fields(string(git("", "ls-tree", f.commit, "--", ":(literal)"+f.path))); len(entry) > 3 && entry[1] == "blob" {
			f.ids[3] = entry[2]
		}
	})
	return len(lines), slices.DeleteFunc(files, func(f file) bool { return f.ids[3] == "" })
}

// contents reads every file named, fetching in one go those a partial clone
// left out.
func contents(files []file) map[string][]byte {
	var ids []string
	for _, f := range files {
		ids = append(ids, f.ids[:]...)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	// Ask only for what is missing, without fetching one by one to find out.
	check := exec.Command("git", "-C", repo, "cat-file", "--batch-check")
	check.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
	check.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	have, err := check.Output()
	if err != nil {
		log.Fatal(err)
	}
	var missing []string
	for line := range strings.Lines(string(have)) {
		if id, ok := strings.CutSuffix(strings.TrimSpace(line), " missing"); ok {
			missing = append(missing, id)
		}
	}
	for some := range slices.Chunk(missing, 2000) {
		git(strings.Join(some, "\n")+"\n", "-c", "fetch.negotiationAlgorithm=noop", "fetch", "-q", "origin",
			"--no-tags", "--no-write-fetch-head", "--filter=blob:none", "--stdin")
	}
	r := bufio.NewReader(bytes.NewReader(git(strings.Join(ids, "\n")+"\n", "cat-file", "--batch")))
	out := make(map[string][]byte, len(ids))
	for _, id := range ids {
		var name, kind string
		var size int
		if _, err := fmt.Fscanf(r, "%s %s %d\n", &name, &kind, &size); err != nil {
			log.Fatalf("read %s: %v", id, err)
		}
		data := make([]byte, size+1)
		if _, err := io.ReadFull(r, data); err != nil {
			log.Fatalf("read %s: %v", id, err)
		}
		out[id] = data[:size]
	}
	return out
}

// gitMerge is Git's line merge of one file.
func gitMerge(dir string, versions [3][]byte) (merged []byte, conflicted bool) {
	var names [3]string
	for i, data := range versions {
		names[i] = filepath.Join(dir, strconv.Itoa(i))
		if err := os.WriteFile(names[i], data, 0o600); err != nil {
			log.Fatal(err)
		}
	}
	out, err := exec.Command("git", "merge-file", "-q", "-p", names[1], names[0], names[2]).Output()
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() <= 0 || exit.ExitCode() > 127 {
			log.Fatalf("git merge-file failed: %v", err)
		}
		return out, true
	}
	return out, false
}

func groveMerge(path string, versions [3][]byte) (merged []byte, conflicted bool) {
	blobs := merge.Blobs{Held: map[string][]byte{}}
	var entries [3][]index.Entry
	for i, data := range versions {
		id, err := object.Hash(object.TypeBlob, data)
		if err != nil {
			log.Fatal(err)
		}
		blobs.Held[id] = data
		entries[i] = []index.Entry{{Mode: object.ModeFile, ID: id, Path: path}}
	}
	res, err := merge.Files(blobs, entries[0], entries[1], entries[2], merge.Labels{Ours: "ours", Base: "base", Theirs: "theirs"})
	if err != nil {
		log.Fatal(err)
	}
	return blobs.Held[res.Folder[0].ID], len(res.Conflicts) > 0
}

// against says how a clean result compares with what was committed.
func against(got, committed []byte) string {
	if bytes.Equal(got, committed) {
		return "identical"
	}
	decode := func(data []byte) (any, error) {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		return v, nil
	}
	a, errA := decode(got)
	b, errB := decode(committed)
	if errA == nil && errB == nil && reflect.DeepEqual(a, b) {
		return "same values"
	}
	return "different"
}

func main() {
	limit := flag.Int("n", 3000, "the newest merges to replay")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: go run scripts/measure-json-merges.go [-n merges] <clone>")
	}
	repo = flag.Arg(0)
	merges, files := find(*limit)
	data := contents(files)

	counts := map[string]int{}
	var examples []string
	var mu sync.Mutex
	temp, err := os.MkdirTemp("", "measure-json-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(temp)
	each(len(files), func(i int) {
		f := files[i]
		v := [3][]byte{data[f.ids[0]], data[f.ids[1]], data[f.ids[2]]}
		dir, err := os.MkdirTemp(temp, "")
		if err != nil {
			log.Fatal(err)
		}
		byGit, gitConflict := gitMerge(dir, v)
		byGrove, groveConflict := groveMerge(f.path, v)

		mu.Lock()
		defer mu.Unlock()
		counts["files"]++
		if !json.Valid(v[0]) || !json.Valid(v[1]) || !json.Valid(v[2]) {
			counts["not valid JSON"]++
		}
		if gitConflict {
			counts["git conflicts"]++
		} else {
			counts["git clean, "+against(byGit, data[f.ids[3]])]++
		}
		if groveConflict {
			counts["grove conflicts"]++
			if !gitConflict {
				counts["grove conflicts where git is clean"]++
			}
			return
		}
		how := against(byGrove, data[f.ids[3]])
		counts["grove clean, "+how]++
		if !gitConflict && against(byGrove, byGit) == "different" {
			counts["both clean, values differ"]++
			examples = append(examples, f.commit+" "+f.path)
		}
		if gitConflict {
			counts["grove clean where git conflicts, "+how]++
			if how == "different" {
				examples = append(examples, f.commit+" "+f.path)
			}
		}
	})
	out, err := json.Marshal(map[string]any{"repo": filepath.Base(repo), "merges": merges, "counts": counts, "examples": examples[:min(len(examples), 3)]})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(out))
}
