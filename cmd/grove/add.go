package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Nishanth1812/grove/internal/index"
	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/worktree"
)

func runAdd(c *cli, args []string) error {
	const usage = "usage: grove add <path>..."
	args, ok := pathArgs(args)
	if !ok {
		return errors.New(usage)
	}

	r, err := repo.Open(c.cwd)
	if err != nil {
		return err
	}
	unlock, err := lockForChange(r)
	if err != nil {
		return err
	}
	defer unlock()
	finish, err := c.startRecord(r, "add", args)
	if err != nil {
		return err
	}
	defer finish()

	entries, err := loadIndex(r)
	if err != nil {
		return err
	}
	ignore, err := worktree.ReadIgnore(r.WorkTree, c.stderr)
	if err != nil {
		return err
	}
	// Arguments may repeat or overlap, so deleted paths are looked up in the
	// list as it was before any of them.
	before := entries
	paths := make([]string, len(before))
	for i, e := range before {
		paths[i] = e.Path
	}
	tracked := worktree.NewListed(paths)
	listed := func(rel string) bool {
		return slices.ContainsFunc(before, func(e index.Entry) bool { return under(e.Path, rel) })
	}
	foldCase := worktree.FoldsCase(r.GroveDir)
	loc := worktree.NewLocator(r.WorkTree)
	// Every argument is checked before anything is stored, and the list is
	// rebuilt once, however many there are.
	var targets []target
	var files []string
	explicit := make(map[string]bool)
	knownInfo := make(map[string]os.FileInfo)
	for _, arg := range args {
		rel, info, err := loc.Locate(c.resolvePath(arg))
		if err != nil {
			return err
		}
		if info != nil && ignore.Ignored(rel, info.IsDir()) && !tracked.Has(r.WorkTree, rel, info) {
			return fmt.Errorf("%s is ignored by %s; remove or change that line to add it", arg, worktree.IgnoreFile)
		}
		switch {
		case info == nil:
			if !listed(rel) {
				// The list may spell a file or folder as it was before a change of letter case.
				typed, err := worktree.Rel(r.WorkTree, c.resolvePath(arg))
				if err != nil {
					return err
				}
				rel = filepath.ToSlash(typed)
				if !listed(rel) {
					if foldCase {
						if match, ok := matchListedFolded(before, rel); ok {
							rel = match
						}
					}
					if !listed(rel) {
						return fmt.Errorf("%s did not match any files; grove status lists what can be added", arg)
					}
				}
			}
		case info.IsDir():
			found, err := worktree.Files(r.WorkTree, rel, ignore, tracked, c.stderr)
			if err != nil {
				return err
			}
			for _, f := range found {
				files = append(files, f.Path)
			}
		case info.Mode().IsRegular():
			files = append(files, rel)
			explicit[rel] = true
			knownInfo[rel] = info
		default:
			return fmt.Errorf("%s is not a regular file or folder", arg)
		}
		targets = append(targets, target{rel, info != nil, info != nil && info.IsDir()})
	}
	slices.Sort(files)
	conflicts, err := refs.ReadConflicts(r)
	if err != nil {
		return err
	}
	conflictPaths := make(map[string]bool, len(conflicts))
	for _, k := range conflicts {
		if foldCase {
			conflictPaths[strings.ToLower(k.Path)] = true
		} else {
			conflictPaths[k.Path] = true
		}
	}
	if entries, err = stageFiles(r, entries, targets, slices.Compact(files), stageOpts{
		loc:           loc,
		foldCase:      foldCase,
		explicit:      explicit,
		knownInfo:     knownInfo,
		conflictPaths: conflictPaths,
	}, c.stderr); err != nil {
		return err
	}
	if err := index.Write(r.Path(index.FileName), entries); err != nil {
		return err
	}
	return resolve(r, func(path string, fold func(string) string) bool {
		// A link or special file in its place was left as it was staged, so
		// nothing has been settled.
		_, info, err := loc.Locate(filepath.Join(r.WorkTree, filepath.FromSlash(path)))
		if err != nil || (info != nil && !info.Mode().IsRegular() && !info.IsDir()) {
			return false
		}
		return slices.ContainsFunc(targets, func(t target) bool { return under(fold(path), fold(t.rel)) })
	})
}

// matchListedFolded finds the unique listed spelling matching a deleted file or
// folder path on a case-folding disk, splitting by path component so Unicode
// case-folding length differences never slice mid-character.
func matchListedFolded(entries []index.Entry, rel string) (string, bool) {
	relParts := strings.Split(rel, "/")
	var match string
	for _, e := range entries {
		eParts := strings.Split(e.Path, "/")
		if len(eParts) < len(relParts) {
			continue
		}
		ok := true
		for i, rp := range relParts {
			if !strings.EqualFold(eParts[i], rp) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		candidate := strings.Join(eParts[:len(relParts)], "/")
		if match == "" {
			match = candidate
		} else if match != candidate {
			return "", false // ambiguous across multiple spellings
		}
	}
	return match, match != ""
}

// resolve takes the paths that done picks off the list of conflicts, once the
// staging list holds what the user settled on. done is given each path, and a
// function that levels letter case if the disk ignores it.
func resolve(r *repo.Repo, done func(path string, fold func(string) string) bool) error {
	conflicts, err := refs.ReadConflicts(r)
	if err != nil || len(conflicts) == 0 {
		return err
	}
	fold := func(s string) string { return s }
	if worktree.FoldsCase(r.GroveDir) {
		fold = strings.ToLower
	}
	return refs.WriteConflicts(r, slices.DeleteFunc(conflicts, func(k merge.Conflict) bool { return done(k.Path, fold) }))
}

// pathArgs returns the paths in args. Before "--" none may look like a flag.
func pathArgs(args []string) ([]string, bool) {
	paths := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--" {
			paths = append(paths, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") {
			return nil, false
		}
		paths = append(paths, arg)
	}
	return paths, len(paths) > 0 && !slices.Contains(paths, "")
}

// target is one argument of add.
type target struct {
	rel    string
	onDisk bool
	isDir  bool
}

type stageOpts struct {
	loc           *worktree.Locator
	foldCase      bool
	explicit      map[string]bool
	knownInfo     map[string]os.FileInfo
	conflictPaths map[string]bool
}

// stage replaces whatever was listed at or under the targets with files, storing
// their blobs. If something is on disk at a target, listed files that are now
// its parent folders go too. A file that is new or changed and looks risky is
// named in warn.
func stage(r *repo.Repo, entries []index.Entry, targets []target, files []string, warn io.Writer) ([]index.Entry, error) {
	return stageFiles(r, entries, targets, files, stageOpts{
		loc:      worktree.NewLocator(r.WorkTree),
		foldCase: worktree.FoldsCase(r.GroveDir),
	}, warn)
}

func stageFiles(r *repo.Repo, entries []index.Entry, targets []target, files []string, opts stageOpts, warn io.Writer) ([]index.Entry, error) {
	if opts.loc == nil {
		opts.loc = worktree.NewLocator(r.WorkTree)
	}
	rels := make(map[string]bool, len(targets))
	parents := make(map[string]bool) // of targets that are on disk
	for _, t := range targets {
		rels[t.rel] = true
		for i := range len(t.rel) {
			if t.onDisk && t.rel[i] == '/' {
				parents[t.rel[:i]] = true
			}
		}
	}
	full := func(rel string) string { return filepath.Join(r.WorkTree, filepath.FromSlash(rel)) }
	// same reports whether two spellings open the same file or folder.
	same := func(a, b string) bool {
		x, errA := os.Lstat(full(a))
		y, errB := os.Lstat(full(b))
		return errA == nil && errB == nil && os.SameFile(x, y)
	}
	folders := make(map[string]string) // targets that are folders, by lower-case path
	for _, t := range targets {
		if t.isDir {
			folders[strings.ToLower(t.rel)] = t.rel
		}
	}
	// replaced reports whether path is a target or lies inside one, however the
	// folder is spelled where the disk ignores letter case.
	replaced := func(path string) bool {
		if rels[""] || rels[path] {
			return true
		}
		for i := range len(path) {
			if path[i] != '/' {
				continue
			}
			if dir, ok := folders[strings.ToLower(path[:i])]; rels[path[:i]] || ok && same(path[:i], dir) {
				return true
			}
		}
		return false
	}

	// keeps reports whether path leads to a link or a special file, itself or at
	// a folder on the way. Grove cannot store those, so what was staged stays
	// rather than become a deletion. Nothing past a link is looked at.
	keeps := func(path string) bool {
		for i := range len(path) + 1 {
			if i < len(path) && path[i] != '/' {
				continue
			}
			info, err := os.Lstat(full(path[:i]))
			if err != nil || info.Mode().IsRegular() {
				return false
			}
			if !info.IsDir() {
				return true
			}
		}
		return false
	}

	old := make(map[string]index.Entry, len(entries))
	folded := make(map[string]index.Entry, len(entries)) // by lower-case path
	spellings := make(map[string]int, len(entries))      // listed paths per lower-case path
	var kept []index.Entry
	for _, e := range entries {
		old[e.Path] = e
		folded[strings.ToLower(e.Path)] = e
		spellings[strings.ToLower(e.Path)]++
		if parents[e.Path] {
			continue
		}
		if replaced(e.Path) && !keeps(e.Path) {
			continue
		}
		kept = append(kept, e)
	}

	started := time.Now()
	added := make(map[string]string, len(files)) // lower-case path to path
	addedDirs := maps.Clone(folders)             // the same for their folders
	exact := make(map[string]bool, len(files))
	type stored struct {
		info    os.FileInfo
		id      string
		size    int64
		risk    string
		markers bool
	}
	done := make([]stored, len(files))
	err := object.Each(len(files), func(i int) error {
		f := files[i]
		// Reuse already-fetched FileInfo when available; otherwise stat before
		// reading so a change made meanwhile shows up later.
		info, okInfo := opts.knownInfo[f]
		if !okInfo {
			var err error
			info, err = os.Lstat(full(f))
			if err != nil {
				return err
			}
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is no longer a regular file", f)
		}
		inConflict := opts.conflictPaths[f] || (opts.foldCase && opts.conflictPaths[strings.ToLower(f)])
		// Explicitly named files and conflicted files are always hashed so
		// preserved-mtime edits and untouched conflict markers are not missed.
		if !opts.explicit[f] && !inConflict {
			if p, ok := old[f]; ok && p.MTime != 0 && p.MTime == info.ModTime().UnixNano() && p.Size == info.Size() && !object.Unwritten(r.Path("objects"), p.ID) {
				done[i] = stored{info, p.ID, p.Size, "", false} // no warning was due for what is already staged
				return nil
			}
		}
		scanner := newRiskScanner(f, inConflict)
		id, size, err := object.WriteBlob(r.Path("objects"), full(f), scanner)
		if err != nil {
			return fmt.Errorf("store %s: %w", f, err)
		}
		done[i] = stored{info, id, size, scanner.reason(), inConflict && scanner.hasConflictMarkers()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, f := range files {
		info, id := done[i].info, done[i].id
		mode := worktree.FileMode(info.Mode())
		// Windows cannot tell whether a file is executable.
		prev, ok := old[f]
		if !ok {
			prev, ok = folded[strings.ToLower(f)]
			// With two spellings already listed, a third would make three
			// files of one. Stage it as one of the two.
			if spellings[strings.ToLower(f)] > 1 && same(prev.Path, f) {
				f = prev.Path
			}
		}
		if ok && runtime.GOOS == "windows" {
			mode = prev.Mode
		}
		// Said once, not on every add of what this very file already had staged.
		if why := done[i].risk; why != "" && !(ok && prev.ID == id && (prev.Path == f || same(prev.Path, f))) {
			hint := "grove rm --cached takes it off the list"
			if ok {
				hint = "grove undo reverses this"
			}
			fmt.Fprintf(warn, "warning: %s %s; it is staged all the same (%s)\n", quotePath(f, true), why, hint)
		}
		if done[i].markers {
			fmt.Fprintf(warn, "warning: %s still contains conflict markers; it is staged all the same (grove undo reverses this)\n", quotePath(f, true))
		}
		added[strings.ToLower(f)] = f
		for i := range len(f) {
			if f[i] == '/' {
				addedDirs[strings.ToLower(f[:i])] = f[:i]
			}
		}
		exact[f] = true
		mtime := info.ModTime().UnixNano()
		// Changed while this add ran: do not trust the time, read it again.
		if !info.ModTime().Before(started) {
			mtime = 0
		}
		kept = append(kept, index.Entry{Mode: mode, ID: id, Size: done[i].size, MTime: mtime, Path: f})
	}

	// Two listed spellings that differ only in case are two files, even where the
	// disk can hold only one. Keep the one that was not added.
	for _, e := range entries {
		f, ok := added[strings.ToLower(e.Path)]
		if !ok || exact[e.Path] || !replaced(e.Path) || parents[e.Path] {
			continue
		}
		if _, listed := old[f]; !listed {
			continue
		}
		if keeps(e.Path) { // already kept above
			continue
		}
		if info, err := os.Lstat(full(e.Path)); err == nil && info.Mode().IsRegular() {
			kept = append(kept, e)
		}
	}

	kept = slices.DeleteFunc(kept, func(e index.Entry) bool {
		if exact[e.Path] {
			return false
		}
		// Where case is ignored, an old spelling can name what is now a folder,
		// or lie inside what is now a file. The list cannot hold both.
		if dir, ok := addedDirs[strings.ToLower(e.Path)]; ok && same(e.Path, dir) {
			return true
		}
		for i := range len(e.Path) {
			if e.Path[i] != '/' {
				continue
			}
			if f, ok := added[strings.ToLower(e.Path[:i])]; ok && same(e.Path[:i], f) {
				return true
			}
		}
		// The old spelling of a file whose name only changed letter case. If both
		// spellings were already listed, they are two files and both stay.
		f, ok := added[strings.ToLower(e.Path)]
		if !ok {
			return false
		}
		if _, listed := old[f]; listed {
			return false
		}
		spelled, info, err := opts.loc.Locate(full(e.Path))
		return err == nil && info != nil && spelled == f
	})
	if opts.foldCase {
		if err := worktree.NewCaseClash(entries, kept); err != nil {
			return nil, fmt.Errorf("%w (stage the whole renamed folder to avoid a collision)", err)
		}
	}
	return kept, nil
}

// under reports whether path is rel or lies inside it. "" holds everything.
func under(path, rel string) bool {
	return rel == "" || path == rel || strings.HasPrefix(path, rel+"/")
}

// loadIndex reads the staging list. A repository that has none yet gets the
// files of its current commit, so that the next commit drops nothing.
func loadIndex(r *repo.Repo) ([]index.Entry, error) {
	entries, err := index.Read(r.Path(index.FileName))
	if !errors.Is(err, os.ErrNotExist) {
		return entries, err
	}
	head, err := refs.ReadHead(r)
	if err != nil || head.ID == "" {
		return nil, err
	}
	commit, err := readCommit(r, head.ID)
	if err != nil {
		return nil, err
	}
	return index.ReadTree(r.Path("objects"), commit.Tree)
}
