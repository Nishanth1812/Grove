package refs_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
)

const (
	idA = "1111111111111111111111111111111111111111"
	idB = "2222222222222222222222222222222222222222"
)

func newRepo(t *testing.T) *repo.Repo {
	t.Helper()
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	return r
}

func readHead(t *testing.T, r *repo.Repo) refs.Head {
	t.Helper()
	head, err := refs.ReadHead(r)
	if err != nil {
		t.Fatalf("ReadHead failed: %v", err)
	}
	return head
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return string(data)
}

func TestHeadOnBranch(t *testing.T) {
	r := newRepo(t)

	head := readHead(t, r)
	if head.Branch != "main" || head.ID != "" {
		t.Fatalf("fresh HEAD = %+v, want unborn main", head)
	}

	must(t, refs.UpdateHead(r, head, idA))
	if got := readFile(t, r.Path("refs", "heads", "main")); got != idA+"\n" {
		t.Fatalf("branch file = %q", got)
	}

	must(t, refs.CreateBranch(r, "feature/login", idA))
	must(t, refs.UpdateHead(r, readHead(t, r), idB))

	if head := readHead(t, r); head.ID != idB {
		t.Fatalf("HEAD = %+v, want %s", head, idB)
	}
	other, err := refs.ReadBranch(r, "feature/login")
	must(t, err)
	if other != idA {
		t.Fatalf("other branch moved to %s", other)
	}
	if got := readFile(t, r.Path("HEAD")); got != "ref: refs/heads/main\n" {
		t.Fatalf("HEAD file = %q", got)
	}
}

func TestDetachedHead(t *testing.T) {
	r := newRepo(t)
	must(t, os.WriteFile(r.Path("HEAD"), []byte(idA+"\n"), 0o644))

	head := readHead(t, r)
	if head.Branch != "" || head.ID != idA {
		t.Fatalf("HEAD = %+v, want detached at %s", head, idA)
	}
	must(t, refs.UpdateHead(r, head, idB))
	if got := readFile(t, r.Path("HEAD")); got != idB+"\n" {
		t.Fatalf("HEAD file = %q", got)
	}
}

func TestDamagedRefs(t *testing.T) {
	for _, content := range []string{"", "junk\n", "ref: refs/heads/../../x\n", "ref: refs/tags/v1\n"} {
		r := newRepo(t)
		must(t, os.WriteFile(r.Path("HEAD"), []byte(content), 0o644))
		if _, err := refs.ReadHead(r); err == nil {
			t.Errorf("HEAD %q: expected an error", content)
		}
	}

	r := newRepo(t)
	must(t, os.WriteFile(r.Path("refs", "heads", "main"), []byte("junk\n"), 0o644))
	if _, err := refs.ReadHead(r); err == nil {
		t.Error("damaged branch file: expected an error")
	}
}

func TestCreateAndListBranches(t *testing.T) {
	r := newRepo(t)
	for _, name := range []string{"main", "a-b", "a/b"} {
		must(t, refs.CreateBranch(r, name, idA))
	}
	// A temporary file left by a crash is not a branch.
	must(t, os.WriteFile(r.Path("refs", "heads", ".tmp-1"), []byte(idA), 0o644))

	names, err := refs.ListBranches(r)
	must(t, err)
	if want := []string{"a-b", "a/b", "main"}; !slices.Equal(names, want) {
		t.Fatalf("branches = %v, want %v", names, want)
	}

	if err := refs.CreateBranch(r, "main", idB); !errors.Is(err, refs.ErrBranchExists) {
		t.Fatalf("duplicate: %v", err)
	}
	for _, name := range []string{"a", "main/sub", "a/b/c"} {
		if err := refs.CreateBranch(r, name, idB); !errors.Is(err, refs.ErrBranchExists) {
			t.Errorf("%q should clash with an existing branch, got %v", name, err)
		}
	}
	if got := readFile(t, r.Path("refs", "heads", "main")); got != idA+"\n" {
		t.Fatalf("refused creation changed main to %q", got)
	}
}

func TestBranchNames(t *testing.T) {
	bad := []string{"", "-x", "a b", "a..b", "a@{b", "@", "HEAD", "a~1", "a^", "a:b", "a?", "a*", "a[", `a\b`,
		"/a", "a/", "a//b", ".a", "a/.b", "a.", "a.lock", "a.lock/b", "a\tb", "..", "a/..", "nul", ".git"}
	for _, name := range bad {
		if err := refs.ValidateBranchName(name); !errors.Is(err, refs.ErrInvalidBranchName) {
			t.Errorf("%q: expected ErrInvalidBranchName, got %v", name, err)
		}
	}
	for _, name := range []string{"main", "feature/login", "v1.2", "fix-3", "ünïcode"} {
		if err := refs.ValidateBranchName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestResolve(t *testing.T) {
	r := newRepo(t)
	if _, err := refs.Resolve(r, "HEAD"); !errors.Is(err, refs.ErrNoCommits) {
		t.Fatalf("unborn HEAD: %v", err)
	}

	blob, err := object.Write(r.Path("objects"), object.TypeBlob, []byte("x"))
	must(t, err)
	must(t, refs.UpdateHead(r, readHead(t, r), idA))

	for rev, want := range map[string]string{"HEAD": idA, "main": idA, blob: blob, blob[:6]: blob} {
		got, err := refs.Resolve(r, rev)
		if err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", rev, got, err, want)
		}
	}
	for _, rev := range []string{"nope", idB, "../HEAD", ""} {
		if _, err := refs.Resolve(r, rev); !errors.Is(err, refs.ErrUnknownRevision) {
			t.Errorf("Resolve(%q): expected ErrUnknownRevision, got %v", rev, err)
		}
	}
}

func TestNamesThatBreakOtherSystems(t *testing.T) {
	for _, name := range []string{`a"b`, "a<b", "a>b", "a|b", "a./b", "foo.LOCK", "a.Lock/b"} {
		if err := refs.ValidateBranchName(name); !errors.Is(err, refs.ErrInvalidBranchName) {
			t.Errorf("%q: expected ErrInvalidBranchName, got %v", name, err)
		}
	}
}

func TestLeftoverFoldersDoNotBlockABranch(t *testing.T) {
	r := newRepo(t)
	must(t, os.MkdirAll(r.Path("refs", "heads", "sub", "x", "y"), 0o755))
	must(t, refs.CreateBranch(r, "sub", idA))
	if got := readFile(t, r.Path("refs", "heads", "sub")); got != idA+"\n" {
		t.Fatalf("branch file = %q", got)
	}
}

func TestBadIDIsNeverWritten(t *testing.T) {
	r := newRepo(t)
	must(t, refs.UpdateHead(r, readHead(t, r), idA))
	for _, id := range []string{"", "abc", "ABCDEF1111111111111111111111111111111111"} {
		if err := refs.UpdateHead(r, readHead(t, r), id); err == nil {
			t.Errorf("UpdateHead(%q): expected an error", id)
		}
		if err := refs.CreateBranch(r, "other", id); err == nil {
			t.Errorf("CreateBranch(%q): expected an error", id)
		}
	}
	if got := readFile(t, r.Path("refs", "heads", "main")); got != idA+"\n" {
		t.Fatalf("main = %q", got)
	}
}

func TestResolvePrecedenceAndAmbiguity(t *testing.T) {
	r := newRepo(t)
	blob, err := object.Write(r.Path("objects"), object.TypeBlob, []byte("x"))
	must(t, err)

	// A branch name wins over a short object ID spelled the same way. A full ID
	// always means the object, as in Git.
	for name, want := range map[string]string{blob[:6]: idA, blob: blob, strings.ToUpper(blob): blob} {
		if name != strings.ToUpper(blob) {
			must(t, refs.CreateBranch(r, name, idA))
		}
		if got, err := refs.Resolve(r, name); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
	// A full ID of a missing object is not looked up as a branch.
	must(t, refs.CreateBranch(r, idB, idA))
	if _, err := refs.Resolve(r, idB); !errors.Is(err, refs.ErrUnknownRevision) {
		t.Errorf("Resolve(missing full ID): %v", err)
	}

	// Two object files sharing a prefix.
	must(t, os.MkdirAll(r.Path("objects", "ab"), 0o755))
	for _, tail := range []string{"cd" + idA[:36], "cd" + idB[:36]} {
		must(t, os.WriteFile(r.Path("objects", "ab", tail), nil, 0o644))
	}
	if _, err := refs.Resolve(r, "abcd"); !errors.Is(err, object.ErrAmbiguousID) {
		t.Errorf("Resolve(abcd): expected ErrAmbiguousID, got %v", err)
	}
}

func TestBranchFolderClashReadsAsMissing(t *testing.T) {
	r := newRepo(t)
	must(t, refs.CreateBranch(r, "a/b", idA))
	must(t, refs.CreateBranch(r, "main", idA))
	for _, name := range []string{"a", "main/sub"} {
		if id, err := refs.ReadBranch(r, name); err != nil || id != "" {
			t.Errorf("ReadBranch(%q) = %q, %v; want no branch", name, id, err)
		}
	}
}

// linkDir makes path lead to target: a junction on Windows, which needs no
// special rights, and a symbolic link elsewhere.
func linkDir(t *testing.T, target, path string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		must(t, os.Symlink(target, path))
		return
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
}

func TestLinkedRefFoldersAreNotFollowed(t *testing.T) {
	r := newRepo(t)
	outside := t.TempDir()
	must(t, os.Mkdir(filepath.Join(outside, "empty"), 0o755))
	must(t, os.WriteFile(filepath.Join(outside, "keep"), nil, 0o644))
	linkDir(t, outside, r.Path("refs", "heads", "sub"))

	for _, name := range []string{"sub", "sub/new", "sub/empty"} {
		if err := refs.CreateBranch(r, name, idA); err == nil {
			t.Errorf("CreateBranch(%q): expected an error", name)
		}
	}
	// HEAD naming a branch behind the link is neither read nor written through.
	must(t, os.WriteFile(r.Path("HEAD"), []byte("ref: refs/heads/sub/tip\n"), 0o644))
	if head, err := refs.ReadHead(r); err == nil {
		t.Errorf("ReadHead = %+v through a link", head)
	}
	if err := refs.UpdateHead(r, refs.Head{Branch: "sub/tip"}, idA); err == nil {
		t.Error("UpdateHead: expected an error")
	}

	entries, err := os.ReadDir(outside)
	must(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"empty", "keep"}; !slices.Equal(names, want) {
		t.Fatalf("outside folder = %v, want %v", names, want)
	}
}

func TestSetHead(t *testing.T) {
	r := newRepo(t)
	must(t, refs.SetHead(r, refs.Head{Branch: "feature/x"}))
	if got := readFile(t, r.Path("HEAD")); got != "ref: refs/heads/feature/x\n" {
		t.Fatalf("HEAD = %q", got)
	}
	must(t, refs.SetHead(r, refs.Head{ID: idA}))
	if got := readFile(t, r.Path("HEAD")); got != idA+"\n" {
		t.Fatalf("HEAD = %q", got)
	}
	for _, bad := range []refs.Head{{Branch: "a..b"}, {Branch: "../x"}, {ID: "nope"}, {}} {
		if err := refs.SetHead(r, bad); err == nil {
			t.Errorf("SetHead(%+v): expected an error", bad)
		}
	}
	if got := readFile(t, r.Path("HEAD")); got != idA+"\n" {
		t.Fatalf("a refused change left HEAD as %q", got)
	}
}

// A name the disk cannot hold must be refused here, before HEAD is pointed at it.
func TestCheckNewBranchRefusesANameTooLongForTheDisk(t *testing.T) {
	r := newRepo(t)
	if err := refs.CheckNewBranch(r, strings.Repeat("x", 200)); err != nil {
		t.Errorf("200 characters: %v", err)
	}
	for _, name := range []string{strings.Repeat("x", 300), "a/" + strings.Repeat("x", 300)} {
		if err := refs.CheckNewBranch(r, name); err == nil {
			t.Errorf("%.20q...: expected an error", name)
		}
	}
}

func TestLeftoverTempFileDoesNotBlockBranchCreation(t *testing.T) {
	r := newRepo(t)
	tmpDir := r.Path("refs", "heads", "test")
	must(t, os.MkdirAll(tmpDir, 0o755))
	must(t, os.WriteFile(filepath.Join(tmpDir, ".tmp-123"), nil, 0o644))
	must(t, refs.CreateBranch(r, "test", idA))
	if got := readFile(t, r.Path("refs", "heads", "test")); got != idA+"\n" {
		t.Fatalf("branch file = %q", got)
	}
}
