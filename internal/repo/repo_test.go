package repo_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/refs"
	"github.com/Nishanth1812/grove/internal/repo"
	"github.com/Nishanth1812/grove/internal/testutil"
)

func TestInitCreatesExactLayout(t *testing.T) {
	dir := t.TempDir()

	r, err := repo.Init(dir)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if r.WorkTree != dir {
		t.Fatalf("WorkTree = %q, want %q", r.WorkTree, dir)
	}
	if r.GroveDir != filepath.Join(dir, ".grove") {
		t.Fatalf("GroveDir = %q, want %q", r.GroveDir, filepath.Join(dir, ".grove"))
	}

	// Ensure no leftover staging directories remain in the work tree.
	topEntries := dirNames(t, dir)
	if len(topEntries) != 1 || topEntries[0] != ".grove" {
		t.Fatalf("top-level entries = %v, want [.grove]", topEntries)
	}

	// Check exact top-level layout inside .grove.
	groveEntries := dirNames(t, r.GroveDir)
	wantEntries := []string{"HEAD", "config", "objects", "refs"}
	if strings.Join(groveEntries, ",") != strings.Join(wantEntries, ",") {
		t.Fatalf(".grove entries = %v, want %v", groveEntries, wantEntries)
	}

	// objects and refs/heads must exist and start empty.
	for _, emptyDir := range []string{"objects", filepath.Join("refs", "heads")} {
		names := dirNames(t, r.Path(emptyDir))
		if len(names) != 0 {
			t.Errorf("%s should be empty, got %v", emptyDir, names)
		}
	}

	// HEAD must hold the exact branch ref line.
	headBytes, err := os.ReadFile(r.Path("HEAD"))
	if err != nil {
		t.Fatalf("read HEAD: %v", err)
	}
	if got, want := string(headBytes), "ref: refs/heads/main\n"; got != want {
		t.Fatalf("HEAD = %q, want %q", got, want)
	}

	// Config must parse cleanly with the expected format version and defaults.
	cfg, err := r.Config()
	if err != nil {
		t.Fatalf("Config failed: %v", err)
	}
	if cfg.FormatVersion != repo.FormatVersion {
		t.Errorf("FormatVersion = %d, want %d", cfg.FormatVersion, repo.FormatVersion)
	}
	if cfg.UserName != repo.DefaultUserName || cfg.UserEmail != repo.DefaultUserEmail {
		t.Errorf("unexpected default user: %+v", cfg)
	}
}

func TestInitCreatesMissingDirectory(t *testing.T) {
	target := filepath.Join(t.TempDir(), "nested", "project")

	r, err := repo.Init(target)
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if _, err := os.Stat(r.Path("HEAD")); err != nil {
		t.Fatalf("expected HEAD in created repo: %v", err)
	}
}

func TestInitRefusesExistingAndTouchesNothing(t *testing.T) {
	dir := t.TempDir()

	r, err := repo.Init(dir)
	if err != nil {
		t.Fatalf("first Init failed: %v", err)
	}

	// Modify HEAD and add a custom marker file to confirm a second init touches nothing.
	customHead := "ref: refs/heads/custom\n"
	if err := os.WriteFile(r.Path("HEAD"), []byte(customHead), 0o644); err != nil {
		t.Fatalf("write custom HEAD: %v", err)
	}
	markerPath := r.Path("objects", "keep-me")
	if err := os.WriteFile(markerPath, []byte("untouched"), 0o644); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	_, err = repo.Init(dir)
	if !errors.Is(err, repo.ErrAlreadyExists) {
		t.Fatalf("second Init error = %v, want ErrAlreadyExists", err)
	}

	gotHead, err := os.ReadFile(r.Path("HEAD"))
	if err != nil {
		t.Fatalf("read HEAD: %v", err)
	}
	if string(gotHead) != customHead {
		t.Fatalf("HEAD was modified: got %q, want %q", string(gotHead), customHead)
	}

	gotMarker, err := os.ReadFile(markerPath)
	if err != nil || string(gotMarker) != "untouched" {
		t.Fatalf("marker file was altered: err=%v content=%q", err, string(gotMarker))
	}

	if entries := dirNames(t, dir); len(entries) != 1 || entries[0] != ".grove" {
		t.Fatalf("unexpected entries left after failed Init: %v", entries)
	}
}

func TestInitRejectsFileTarget(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, []byte("hi"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if _, err := repo.Init(filePath); err == nil {
		t.Fatal("expected Init to fail when target is a regular file")
	}
}

func TestOpenDiscovery(t *testing.T) {
	t.Run("three levels deep", func(t *testing.T) {
		root := t.TempDir()
		if _, err := repo.Init(root); err != nil {
			t.Fatalf("Init failed: %v", err)
		}

		deep := filepath.Join(root, "a", "b", "c")
		if err := os.MkdirAll(deep, 0o755); err != nil {
			t.Fatalf("mkdir deep: %v", err)
		}

		found, err := repo.Open(deep)
		if err != nil {
			t.Fatalf("Open from deep dir failed: %v", err)
		}
		if found.WorkTree != root {
			t.Fatalf("WorkTree = %q, want %q", found.WorkTree, root)
		}
	})

	t.Run("nested repo finds nearest", func(t *testing.T) {
		outer := t.TempDir()
		if _, err := repo.Init(outer); err != nil {
			t.Fatalf("Init outer failed: %v", err)
		}

		inner := filepath.Join(outer, "sub", "inner")
		if _, err := repo.Init(inner); err != nil {
			t.Fatalf("Init inner failed: %v", err)
		}

		deepInner := filepath.Join(inner, "pkg", "mod")
		if err := os.MkdirAll(deepInner, 0o755); err != nil {
			t.Fatalf("mkdir deepInner: %v", err)
		}

		gotInner, err := repo.Open(deepInner)
		if err != nil {
			t.Fatalf("Open inside inner failed: %v", err)
		}
		if gotInner.WorkTree != inner {
			t.Fatalf("WorkTree = %q, want inner %q", gotInner.WorkTree, inner)
		}

		gotOuter, err := repo.Open(filepath.Join(outer, "sub"))
		if err != nil {
			t.Fatalf("Open inside outer/sub failed: %v", err)
		}
		if gotOuter.WorkTree != outer {
			t.Fatalf("WorkTree = %q, want outer %q", gotOuter.WorkTree, outer)
		}
	})

	t.Run("outside any repository", func(t *testing.T) {
		_, err := repo.Open(t.TempDir())
		if !errors.Is(err, repo.ErrNotRepository) {
			t.Fatalf("Open error = %v, want ErrNotRepository", err)
		}
	})
}

func TestOpenValidatesFormatVersionAndConfig(t *testing.T) {
	t.Run("unsupported format version", func(t *testing.T) {
		dir := t.TempDir()
		r, err := repo.Init(dir)
		if err != nil {
			t.Fatalf("Init failed: %v", err)
		}

		badConfig := "[core]\n\trepositoryformatversion = 99\n[user]\n\tname = Test\n\temail = test@example.com\n"
		if err := os.WriteFile(r.Path("config"), []byte(badConfig), 0o644); err != nil {
			t.Fatalf("write config: %v", err)
		}

		_, err = repo.Open(dir)
		if err == nil || !strings.Contains(err.Error(), "unsupported repository format version") {
			t.Fatalf("expected unsupported format version error, got: %v", err)
		}
	})

	t.Run("key outside section rejected", func(t *testing.T) {
		dir := t.TempDir()
		r, err := repo.Init(dir)
		if err != nil {
			t.Fatalf("Init failed: %v", err)
		}

		badConfig := "repositoryformatversion = 0\n"
		if err := os.WriteFile(r.Path("config"), []byte(badConfig), 0o644); err != nil {
			t.Fatalf("write config: %v", err)
		}

		if _, err := repo.Open(dir); err == nil {
			t.Fatal("expected Open to fail on config key outside section")
		}
	})

	t.Run("missing HEAD rejected", func(t *testing.T) {
		dir := t.TempDir()
		r, err := repo.Init(dir)
		if err != nil {
			t.Fatalf("Init failed: %v", err)
		}
		if err := os.Remove(r.Path("HEAD")); err != nil {
			t.Fatalf("remove HEAD: %v", err)
		}

		if _, err := repo.Open(dir); err == nil {
			t.Fatal("expected Open to fail when HEAD is missing")
		}
	})
}

func TestInitCompatibleWithRealGit(t *testing.T) {
	env := testutil.New(t)
	env.MustRunGrove("init")

	if err := os.Rename(filepath.Join(env.Dir, ".grove"), filepath.Join(env.Dir, ".git")); err != nil {
		t.Fatalf("rename .grove to .git: %v", err)
	}

	gitDir := strings.TrimSpace(env.MustRunGit("rev-parse", "--git-dir").Stdout)
	if gitDir != ".git" {
		t.Fatalf("git rev-parse --git-dir = %q, want .git", gitDir)
	}

	head := strings.TrimSpace(env.MustRunGit("symbolic-ref", "HEAD").Stdout)
	if head != "refs/heads/main" {
		t.Fatalf("git symbolic-ref HEAD = %q, want refs/heads/main", head)
	}

	ver := strings.TrimSpace(env.MustRunGit("config", "--local", "core.repositoryformatversion").Stdout)
	if ver != "0" {
		t.Fatalf("git repositoryformatversion = %q, want 0", ver)
	}

	name := strings.TrimSpace(env.MustRunGit("config", "--local", "user.name").Stdout)
	if name != repo.DefaultUserName {
		t.Fatalf("git user.name = %q, want %q", name, repo.DefaultUserName)
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	sort.Strings(names)
	return names
}

func linkDir(t *testing.T, target, path string) {
	t.Helper()
	var err error
	if runtime.GOOS == "windows" {
		err = exec.Command("cmd", "/c", "mklink", "/J", path, target).Run()
	} else {
		err = os.Symlink(target, path)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenRefusesLinksInsideGrove(t *testing.T) {
	for _, name := range []string{".", "objects", "refs/heads"} {
		t.Run(name, func(t *testing.T) {
			r, err := repo.Init(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := r.Path(filepath.FromSlash(name))
			outside := filepath.Join(t.TempDir(), "moved")
			if err := os.Rename(path, outside); err != nil {
				t.Fatal(err)
			}
			linkDir(t, outside, path)
			if _, err := repo.Open(r.WorkTree); err == nil {
				t.Fatal("opened a repository with a linked folder")
			}
		})
	}
	t.Run("config", func(t *testing.T) {
		r, err := repo.Init(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "c")
		os.WriteFile(outside, []byte("[core]\n\trepositoryformatversion = 0\n"), 0o644)
		os.Remove(r.Path("config"))
		if err := os.Symlink(outside, r.Path("config")); err != nil {
			t.Skip(err)
		}
		if _, err := repo.Open(r.WorkTree); err == nil {
			t.Fatal("read a linked config")
		}
	})
}

func TestOpenStopsAtAGroveThatIsNotAFolder(t *testing.T) {
	outer := t.TempDir()
	if _, err := repo.Init(outer); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(outer, "inner")
	os.Mkdir(inner, 0o755)
	os.WriteFile(filepath.Join(inner, ".grove"), []byte("x"), 0o644)
	if r, err := repo.Open(inner); err == nil {
		t.Fatalf("opened %s", r.WorkTree)
	}
}

func TestLinksInsideGroveAreNotFollowed(t *testing.T) {
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// An object folder that leads outside is not written into.
	id, err := object.Hash(object.TypeBlob, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	linkDir(t, outside, r.Path("objects", id[:2]))
	if _, err := object.Write(r.Path("objects"), object.TypeBlob, []byte("x")); err == nil {
		t.Error("wrote an object through a linked folder")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Errorf("outside folder holds %v, %v", entries, err)
	}
	// A linked folder of branches is not listed.
	away := t.TempDir()
	if err := os.WriteFile(filepath.Join(away, "theirs"), []byte(strings.Repeat("a", 40)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkDir(t, away, r.Path("refs", "heads", "linked"))
	if names, err := refs.ListBranches(r); err != nil || len(names) != 0 {
		t.Errorf("branches %v, %v", names, err)
	}
	// The same answer whether or not the file is there, so nothing outside shows.
	for _, name := range []string{"linked/theirs", "linked/missing"} {
		if id, err := refs.ReadBranch(r, name); err == nil {
			t.Errorf("ReadBranch(%q) = %q, want a refusal", name, id)
		}
	}
	// An object name is not looked up through the linked folder either.
	if err := os.WriteFile(filepath.Join(outside, id[2:]), []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, rev := range []string{id, id[:8]} {
		if got, err := object.Resolve(r.Path("objects"), rev); err == nil {
			t.Errorf("Resolve(%q) = %q through a link", rev, got)
		}
	}
}

func TestConfigReadsGitSyntax(t *testing.T) {
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(s string) { os.WriteFile(r.Path("config"), []byte(s), 0o644) }
	write("[core] # see [0]\n\tbare\n\trepositoryformatversion = 0 # c\n[user]\n\tname = \"Jane  Doe\" ; me\n\temail = j@e.com   # x\n")
	cfg, err := r.Config()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UserName != "Jane  Doe" || cfg.UserEmail != "j@e.com" {
		t.Fatalf("got %q %q", cfg.UserName, cfg.UserEmail)
	}
	for _, bad := range []string{"[core]\n\trepositoryformatversion = \"0\n", "[core]\n\tnot a key\n\trepositoryformatversion = 0\n", "[core] not a key\n\trepositoryformatversion = 0\n", "[core]\n\trepositoryformatversion = 0\n[user]\n\tname\n"} {
		write(bad)
		if _, err := r.Config(); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Git lets a setting follow its section header, and a value run on to the next
// line after a backslash.
func TestConfigReadsSettingsOnTheHeaderAndLongLines(t *testing.T) {
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ config, name, email string }{
		{"[core] repositoryformatversion = 0\n[user] name = A\n[user]email=a@b # c\n", "A", "a@b"},
		{"[core]\n\trepositoryformatversion = 0\n[user]\n\tname = Jane \\\n  Doe\n\temail = j@\\\r\ne.com\r\n", "Jane   Doe", "j@e.com"},
		{"[core]\n\trepositoryformatversion = 0\n[user]\n\tname = \"a; \\\n#b\" ; c \\\n\temail = x\\\\\n", "a; #b", "x\\"},
		{"[core]\n\trepositoryformatversion = 0\n[user]\n\tname = end\\", "end", ""},
	} {
		if err := os.WriteFile(r.Path("config"), []byte(c.config), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := r.Config()
		if err != nil || cfg.UserName != c.name || cfg.UserEmail != c.email {
			t.Errorf("%q: name %q, email %q, %v", c.config, cfg.UserName, cfg.UserEmail, err)
		}
	}
}

func TestConfigAcceptsUTF8BOM(t *testing.T) {
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(r.Path("config"))
	if err != nil {
		t.Fatal(err)
	}
	withBOM := append([]byte{0xef, 0xbb, 0xbf}, raw...)
	if err := os.WriteFile(r.Path("config"), withBOM, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Open(r.WorkTree); err != nil {
		t.Fatalf("Open rejected UTF-8 BOM config: %v", err)
	}
}
