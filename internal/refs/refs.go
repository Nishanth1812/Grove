// Package refs reads and writes HEAD and branch files.
package refs

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
)

const (
	symbolicPrefix = "ref: "
	headsPrefix    = "refs/heads/"
)

var (
	ErrNoCommits         = errors.New("no commits yet")
	ErrBranchExists      = errors.New("branch already exists")
	ErrInvalidBranchName = errors.New("invalid branch name")
	ErrUnknownRevision   = errors.New("unknown revision")
)

// Head is what .grove/HEAD points at.
type Head struct {
	Branch string // empty when HEAD is detached
	ID     string // empty before the branch's first commit
}

// ReadHead reads HEAD and, when it names a branch, that branch's commit ID.
func ReadHead(r *repo.Repo) (Head, error) {
	data, err := os.ReadFile(r.Path("HEAD"))
	if err != nil {
		return Head{}, fmt.Errorf("read HEAD: %w", err)
	}
	line := strings.TrimRight(string(data), "\r\n")

	target, symbolic := strings.CutPrefix(line, symbolicPrefix)
	if !symbolic {
		if !isID(line) {
			return Head{}, errors.New("HEAD is damaged: expected a branch or a commit ID")
		}
		return Head{ID: line}, nil
	}

	name, ok := strings.CutPrefix(target, headsPrefix)
	if !ok || ValidateBranchName(name) != nil {
		return Head{}, errors.New("HEAD is damaged: it does not name a valid branch")
	}
	id, err := ReadBranch(r, name)
	if err != nil {
		return Head{}, err
	}
	return Head{Branch: name, ID: id}, nil
}

// UpdateHead records id as the new tip: on the current branch, or in HEAD
// itself when detached. The caller holds the repository lock.
func UpdateHead(r *repo.Repo, head Head, id string) error {
	if head.Branch == "" {
		return writeRef(r, r.Path("HEAD"), id)
	}
	return writeRef(r, branchPath(r, head.Branch), id)
}

// SetHead points HEAD at head.Branch, or straight at the commit head.ID when no
// branch is named. The caller holds the repository lock.
func SetHead(r *repo.Repo, head Head) error {
	if head.Branch == "" {
		return writeRef(r, r.Path("HEAD"), head.ID)
	}
	if err := ValidateBranchName(head.Branch); err != nil {
		return err
	}
	return replace(r, r.Path("HEAD"), symbolicPrefix+headsPrefix+head.Branch)
}

// ReadBranch returns the commit ID of a branch, or "" if there is no such branch.
func ReadBranch(r *repo.Repo, name string) (string, error) {
	if err := ValidateBranchName(name); err != nil {
		return "", err
	}
	path := branchPath(r, name)
	// Before looking at the file, so that nothing is asked of a linked folder.
	if err := checkRefFolders(r, path); errors.Is(err, ErrBranchExists) {
		return "", nil // a shorter branch name is a file where this needs a folder
	} else if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	// ENOTDIR: a shorter branch name is a file where this one needs a folder.
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || (err == nil && info.IsDir()) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read branch %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("branch %s is not a regular file", name)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read branch %s: %w", name, err)
	}
	id := strings.TrimRight(string(data), "\r\n")
	if !isID(id) {
		return "", fmt.Errorf("branch %s is damaged: expected a commit ID", name)
	}
	return id, nil
}

// CreateBranch adds a branch at id. The caller holds the repository lock.
func CreateBranch(r *repo.Repo, name, id string) error {
	if err := CheckNewBranch(r, name); err != nil {
		return err
	}
	return writeRef(r, branchPath(r, name), id)
}

// DeleteBranch removes a branch, and the folders its name left empty. The
// caller holds the repository lock.
func DeleteBranch(r *repo.Repo, name string) error {
	if err := ValidateBranchName(name); err != nil {
		return err
	}
	path := branchPath(r, name)
	if err := checkRefFolders(r, path); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete branch %s: %w", name, err)
	}
	for dir := filepath.Dir(path); dir != r.Path("refs", "heads"); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			break // not empty
		}
	}
	return nil
}

// CheckNewBranch refuses a name that no new branch can have.
func CheckNewBranch(r *repo.Repo, name string) error {
	if err := ValidateBranchName(name); err != nil {
		return err
	}
	// No system holds a longer file name, and looking under a folder that does
	// not exist yet would not say so.
	for _, part := range strings.Split(name, "/") {
		if len(part) > 255 {
			return fmt.Errorf("branch name is too long: %.40s...", name)
		}
	}
	path := branchPath(r, name)
	// Checked first: looking at path itself would pass through a linked parent.
	if err := checkRefFolders(r, path); err != nil {
		return err
	}
	// A folder with no files in it is left over from a failed write, not a branch.
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil: // such as a name too long for the disk
		return err
	case !info.IsDir() || removeEmptyDirs(path) != nil:
		return fmt.Errorf("%w: %s (or branches under %s/)", ErrBranchExists, name, name)
	}
	return nil
}

// checkRefFolders requires every existing folder between .grove and path to be
// a real one, so a link cannot lead a write or delete outside the repository.
func checkRefFolders(r *repo.Repo, path string) error {
	rel, err := filepath.Rel(r.GroveDir, filepath.Dir(path))
	if err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	dir := r.GroveDir
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil
		case err != nil:
			return fmt.Errorf("check %s: %w", dir, err)
		case info.Mode().IsRegular():
			return fmt.Errorf("%w: %s is a branch, so nothing can be created under it", ErrBranchExists, dir)
		case !info.IsDir():
			return fmt.Errorf("refusing to use %s: it is a link, not a folder", dir)
		}
	}
	return nil
}

// removeEmptyDirs removes dir and the empty folders under it, without
// following links. Stray temporary files left by interrupted ref writes are
// cleaned up; any real file or link stops removal.
func removeEmptyDirs(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		if e.IsDir() {
			_ = removeEmptyDirs(full)
		} else if e.Type().IsRegular() && strings.HasPrefix(e.Name(), ".tmp-") {
			_ = os.Remove(full)
		}
	}
	return os.Remove(dir)
}

// ActualBranchName returns how an existing branch matching name is spelled on
// disk (handling case-folding file systems where parent folders may already
// exist in another letter case).
func ActualBranchName(r *repo.Repo, name string) (string, error) {
	names, err := ListBranches(r)
	if err != nil {
		return "", err
	}
	if slices.Contains(names, name) {
		return name, nil
	}
	if i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, name) }); i >= 0 {
		return names[i], nil
	}
	return name, nil
}

// ListBranches returns all branch names in byte order.
func ListBranches(r *repo.Repo) ([]string, error) {
	root := r.Path("refs", "heads")
	var names []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		// Skips temporary files left behind by a crash.
		if name := filepath.ToSlash(rel); ValidateBranchName(name) == nil {
			names = append(names, name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list branches: %w", err)
	}
	slices.Sort(names)
	return names, nil
}

// ValidateBranchName applies Git's branch naming rules, plus Grove's path
// safety rules to each slash-separated part.
func ValidateBranchName(name string) error {
	bad := name == "HEAD" || name == "@" ||
		strings.HasPrefix(name, "-") ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") ||
		strings.ContainsAny(name, ` ~^:?*["<>|`) || strings.ContainsFunc(name, unicode.IsControl)
	for _, part := range strings.Split(name, "/") {
		// Windows drops trailing dots and ignores case, so check each part that way.
		bad = bad || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") ||
			strings.HasSuffix(strings.ToLower(part), ".lock") ||
			object.ValidateEntryName(part) != nil
	}
	if bad {
		return fmt.Errorf("%w: %q", ErrInvalidBranchName, name)
	}
	return nil
}

// Resolve turns HEAD, a full ID, a branch name or a unique short ID into a full
// object ID, trying them in that order. As in Git, a branch cannot take over a
// full ID.
func Resolve(r *repo.Repo, rev string) (string, error) {
	if rev == "HEAD" {
		head, err := ReadHead(r)
		if err != nil {
			return "", err
		}
		if head.ID == "" {
			return "", ErrNoCommits
		}
		return head.ID, nil
	}

	if _, err := hex.DecodeString(rev); (err != nil || len(rev) != 40) && ValidateBranchName(rev) == nil {
		id, err := ReadBranch(r, rev)
		if err != nil || id != "" {
			return id, err
		}
	}

	id, err := object.Resolve(r.Path("objects"), rev)
	if errors.Is(err, object.ErrNotFound) || errors.Is(err, object.ErrInvalidID) {
		return "", fmt.Errorf("%w: %q not found", ErrUnknownRevision, rev)
	}
	return id, err
}

func branchPath(r *repo.Repo, name string) string {
	return r.Path("refs", "heads", filepath.FromSlash(name))
}

func isID(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == 40 && s == strings.ToLower(s)
}

// writeRef replaces a ref file with a commit ID.
func writeRef(r *repo.Repo, path, id string) error {
	if !isID(id) {
		return fmt.Errorf("write ref: %q is not a commit ID", id)
	}
	return replace(r, path, id)
}

// replace writes one line to a ref file through a temporary file and a rename,
// so a crash leaves either the old line or the new one.
func replace(r *repo.Repo, path, line string) error {
	if err := checkRefFolders(r, path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("write ref: %w", err)
	}
	if err := repo.WriteFileAtomic(path, []byte(line+"\n")); err != nil {
		return fmt.Errorf("write ref: %w", err)
	}
	return nil
}
