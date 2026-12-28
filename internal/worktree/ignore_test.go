package worktree_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/worktree"
)

func readIgnore(t *testing.T, content string, warn io.Writer) worktree.Ignore {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".groveignore"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ig, err := worktree.ReadIgnore(dir, warn)
	if err != nil {
		t.Fatal(err)
	}
	return ig
}

func TestIgnoreMatchesNamesAndFolders(t *testing.T) {
	var warn bytes.Buffer
	// A byte order mark and Windows line endings must not spoil a pattern.
	ig := readIgnore(t, "\ufeff.env\r\n# a comment\r\n\r\n*.log  \r\nbuild/\r\n\\#notes\r\ntmp?\r\n", &warn)
	if warn.Len() != 0 {
		t.Fatalf("warned: %s", warn.String())
	}
	for _, c := range []struct {
		path  string
		isDir bool
		want  bool
	}{
		{".env", false, true},
		{"sub/.env", false, true},
		{"a.log", false, true},
		{"logs.log/inside.txt", false, true}, // inside an ignored folder
		{"build", true, true},
		{"build", false, false}, // a file called build
		{"build/out.bin", false, true},
		{"a/build/out.bin", false, true},
		{"#notes", false, true},
		{"tmp1", false, true},
		{"tmp12", false, false},
		{"# a comment", false, false},
		{"main.go", false, false},
		{"", true, false},
	} {
		if got := ig.Ignored(c.path, c.isDir); got != c.want {
			t.Errorf("Ignored(%q, dir=%v) = %v, want %v", c.path, c.isDir, got, c.want)
		}
	}
	foldsCase := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if got := ig.Ignored(".ENV", false); got != foldsCase {
		t.Errorf("Ignored(.ENV) = %v on %s", got, runtime.GOOS)
	}
}

func TestIgnoreEverythingStillKeepsTheTop(t *testing.T) {
	ig := readIgnore(t, "*\n", io.Discard)
	if ig.Ignored("", true) || !ig.Ignored("a", false) {
		t.Fatal("want everything but the top folder ignored")
	}
}

func TestIgnoreWarnsAboutLinesItCannotUse(t *testing.T) {
	var warn bytes.Buffer
	ig := readIgnore(t, "/dist\ndocs/*.md\n!keep.log\n[abc\nok\n", &warn)
	for _, line := range []string{"/dist", "docs/*.md", "!keep.log", "[abc"} {
		if !strings.Contains(warn.String(), line) {
			t.Errorf("no warning for %q in %q", line, warn.String())
		}
	}
	if !ig.Ignored("ok", false) || ig.Ignored("dist", true) {
		t.Fatal("usable lines should still work")
	}
}

func TestReadIgnoreMissingAndUnreadable(t *testing.T) {
	ig, err := worktree.ReadIgnore(t.TempDir(), io.Discard)
	if err != nil || ig.Ignored(".env", false) {
		t.Fatalf("no file: %v", err)
	}

	// PowerShell 5 writes UTF-16, which would silently match nothing.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".groveignore"), []byte("\xff\xfe.\x00e\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.ReadIgnore(dir, io.Discard); err == nil {
		t.Fatal("accepted a UTF-16 file")
	}

	dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".groveignore"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := worktree.ReadIgnore(dir, io.Discard); err == nil {
		t.Fatal("accepted a folder")
	}

	dir = t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("hunter2/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, ".groveignore")); err != nil {
		t.Skipf("symlinks not permitted: %v", err)
	}
	var warn bytes.Buffer
	if _, err := worktree.ReadIgnore(dir, &warn); err == nil || strings.Contains(err.Error()+warn.String(), "hunter2") {
		t.Fatalf("followed a link: %v %s", err, warn.String())
	}
}

// Every line either works or is warned about.
func TestIgnoreWarnsRatherThanSilentlyMatchingNothing(t *testing.T) {
	var warn bytes.Buffer
	ig := readIgnore(t, "/\n", &warn)
	if !strings.Contains(warn.String(), `"/"`) {
		t.Errorf("no warning for a lone slash: %q", warn.String())
	}

	warn.Reset()
	ig = readIgnore(t, "[Z-a]\n", &warn) // valid only until letter case is folded
	if !ig.Ignored("a", false) && !strings.Contains(warn.String(), "[Z-a]") {
		t.Errorf("silently ignores nothing")
	}
}
