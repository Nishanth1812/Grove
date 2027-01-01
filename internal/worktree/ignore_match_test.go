package worktree

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Matching skips the regular expression where plain text settles the answer, so
// it has to agree with the expression for every pattern and name.
func TestIgnoreMatchAgreesWithTheExpression(t *testing.T) {
	// "\u212a" is the Kelvin sign and "\u017f" a long s: without letter case
	// they equal k and s.
	parts := []string{"a", "A", "b", "k", "K", "s", "S", ".", "-", "~", "log", "LOG", "é", "É", "\u212a", "\u017f"}
	globParts := append([]string{"*", "*", "*", "?", "[ab]", "[!a]", "[A-Z]", "[]a]", "[[:digit:]]", "]", `\*`, `\a`, `\[`}, parts...)
	nameParts := append([]string{"*", "[", "]", "1", " ", "\n", "\xff"}, parts...)

	rng := rand.New(rand.NewSource(1))
	join := func(from []string) string {
		var b strings.Builder
		for range 1 + rng.Intn(4) {
			b.WriteString(from[rng.Intn(len(from))])
		}
		return b.String()
	}
	globs := []string{"a", "*", "**", "*.log", "a*", "a*log", "a*a", "*a*", "build_[0-9]_?.out", "k*", "*s", "\u212a*", "*é"}
	names := []string{"a", "A", "aa", "a.log", "A.LOG", "k", "\u212a", "s", "\u017f", "build_1_x.out", "é.log", "x\xff.log"}
	for range 600 {
		globs = append(globs, join(globParts))
		names = append(names, join(nameParts))
	}

	dir := t.TempDir()
	for _, glob := range globs {
		expr, err := compile(glob)
		if err != nil {
			t.Fatalf("%q: %v", glob, err)
		}
		for _, slash := range []string{"", "/"} {
			if err := os.WriteFile(filepath.Join(dir, IgnoreFile), []byte(glob+slash+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			ig, err := ReadIgnore(dir, os.Stderr)
			if err != nil || len(ig.patterns) != 1 {
				t.Fatalf("%q: %v, %d patterns", glob, err, len(ig.patterns))
			}
			for _, name := range names {
				for _, isDir := range []bool{false, true} {
					want := (slash == "" || isDir) && expr.MatchString(name)
					if got := ig.match(name, isDir); got != want {
						t.Fatalf("pattern %q, name %q, folder %v: got %v, want %v", glob+slash, name, isDir, got, want)
					}
				}
			}
		}
	}
}
