package main

import (
	"os"
	"strings"
	"testing"
)

const keyText = "-----BEGIN OPENSSH PRIVATE KEY-----\nnot a real one\n"

func TestRisk(t *testing.T) {
	large := make([]byte, largeFile+1)
	for _, c := range []struct {
		path  string
		data  []byte
		risky bool
	}{
		{".env", nil, true},
		{"deploy/.ENV", nil, true},
		{"id_rsa", nil, true},
		{"home/ID_RSA", nil, true},
		{"server.pem", nil, true},
		{"SERVER.PEM", nil, true},
		{"notes.txt", []byte(keyText), true},
		{"a", []byte("x\n-----BEGIN PRIVATE KEY-----\n"), true},
		{"a", []byte("-----BEGIN RSA PRIVATE KEY-----"), true},
		{"a", []byte("-----BEGIN PGP PRIVATE KEY BLOCK-----"), true},
		{"a", large, true},
		{"a", large[:largeFile], false},
		{".env.example", nil, false},
		{"id_rsa.pub", nil, false},
		{"pem", nil, false},
		{".env/readme", nil, false},
		{"a", []byte("-----BEGIN PUBLIC KEY-----"), false},
		{"a", []byte("BEGIN PRIVATE KEY"), false},
		{"a", nil, false},
	} {
		if got := risk(c.path, c.data); (got != "") != c.risky {
			t.Errorf("risk(%q, %d bytes) = %q, want risky %t", c.path, len(c.data), got, c.risky)
		}
	}
}

func TestAddWarnsAboutRiskyFiles(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	setCommitIdentity(e, "1700000000 +0530")
	risky := map[string]string{".env": "A=1\n", "sub/id_rsa": "x\n", "server.pem": "y\n", "notes": keyText}
	for path, data := range risky {
		e.WriteFile(path, []byte(data))
	}
	e.WriteFile("plain", []byte("z\n"))

	// warned gives the paths that add warned about.
	warned := func(args ...string) []string {
		t.Helper()
		var paths []string
		for _, line := range strings.Split(e.MustRunGrove(args...).Stderr, "\n") {
			if rest, ok := strings.CutPrefix(line, "warning: "); ok {
				paths = append(paths, strings.Fields(rest)[0])
			}
		}
		return paths
	}
	check := func(what string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: warned about %q, want %q", what, got, want)
		}
	}

	check("first add", warned("add", "."), ".env", "notes", "server.pem", "sub/id_rsa")
	list := output(e, "ls-files", "--stage")
	for path := range risky {
		if !strings.Contains(list, path) {
			t.Errorf("%s was not staged:\n%s", path, list)
		}
	}
	// Once said, not repeated until the file changes.
	check("adding again", warned("add", "."))
	e.MustRunGrove("commit", "-m", "one")
	check("after the commit", warned("add", ".env", "plain"))
	e.WriteFile(".env", []byte("A=2\n"))
	check("after an edit", warned("add", "."), ".env")
	e.MustRunGrove("rm", "--cached", ".env")
	check("put back", warned("add", ".env"), ".env")
}

func TestAddWarnsAboutASecondSpelling(t *testing.T) {
	t.Parallel()
	e := initEnv(t)
	e.WriteFile(".env", []byte("A=1\n"))
	e.MustRunGrove("add", ".env")
	e.WriteFile(".ENV", []byte("A=1\n"))
	if entries, err := os.ReadDir(e.Dir); err != nil || len(entries) != 3 {
		t.Skip("this disk ignores letter case")
	}
	if got := e.MustRunGrove("add", ".ENV").Stderr; !strings.Contains(got, "warning: .ENV ") {
		t.Errorf("stderr = %q", got)
	}
}
