package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Status reads many files at once. Every time here differs from the staging
// list's, and the changed files keep their size, so each one has to be read.
func TestStatusOfManyFilesMatchesGit(t *testing.T) {
	t.Parallel()
	p := both(t)
	const files = 200
	name := func(i int) string { return fmt.Sprintf("d%d/f%03d", i%7, i) }
	for i := range files {
		p.write(name(i), fmt.Sprintf("file %03d\n", i))
	}
	p.add(".")
	p.commit("many")
	long := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range files {
		switch i % 5 {
		case 0:
			p.write(name(i), fmt.Sprintf("FILE %03d\n", i))
		case 1:
			p.remove(name(i))
			continue
		}
		for _, env := range []string{p.grove.Dir, p.git.Dir} {
			chtimes(t, filepath.Join(env, filepath.FromSlash(name(i))), long)
		}
	}
	// sameStatus compares with Git; the count guards against both seeing nothing.
	if got := strings.Count(p.sameStatus(), "\n"); got != files/5*2 {
		t.Errorf("status listed %d changes, want %d", got, files/5*2)
	}
}
