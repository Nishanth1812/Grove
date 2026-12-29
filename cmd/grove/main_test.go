package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Nishanth1812/grove/internal/testutil"
)

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	app := &cli{
		cwd:    t.TempDir(),
		stdin:  strings.NewReader(""),
		stdout: &stdout,
		stderr: &stderr,
	}
	code := app.run(args)
	return code, stdout.String(), stderr.String()
}

func TestNoArgsPrintsCommands(t *testing.T) {
	code, stdout, stderr := runCLI(t)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr: %s)", code, stderr)
	}
	if stderr != "" {
		t.Fatalf("expected empty stderr, got %q", stderr)
	}

	for _, name := range []string{"init", "hash-object", "status", "commit", "merge", "undo", "help"} {
		if !strings.Contains(stdout, name) {
			t.Errorf("expected command list to include %q, got:\n%s", name, stdout)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}} {
		code, stdout, stderr := runCLI(t, args...)
		if code != 0 {
			t.Errorf("grove %v: expected exit 0, got %d (stderr: %s)", args, code, stderr)
		}
		if stderr != "" {
			t.Errorf("grove %v: expected empty stderr, got %q", args, stderr)
		}
		if !strings.Contains(stdout, "Available commands:") {
			t.Errorf("grove %v: expected command list, got %q", args, stdout)
		}
	}
}

func TestCommandHelpAndEdgeCases(t *testing.T) {
	t.Run("help for known command matches --help flag", func(t *testing.T) {
		code1, out1, err1 := runCLI(t, "help", "init")
		code2, out2, err2 := runCLI(t, "init", "--help")
		code3, out3, err3 := runCLI(t, "init", "-h")

		if code1 != 0 || code2 != 0 || code3 != 0 {
			t.Fatalf("expected exit 0, got %d, %d, %d", code1, code2, code3)
		}
		if err1 != "" || err2 != "" || err3 != "" {
			t.Fatalf("expected empty stderr, got %q, %q, %q", err1, err2, err3)
		}
		if out1 != out2 || out1 != out3 {
			t.Fatalf("expected identical help output:\nhelp init:\n%s\ninit --help:\n%s\ninit -h:\n%s", out1, out2, out3)
		}
		if !strings.Contains(out1, "usage: grove init") {
			t.Fatalf("expected usage line, got %q", out1)
		}
	})

	t.Run("unknown command in help", func(t *testing.T) {
		code, stdout, stderr := runCLI(t, "help", "bogus")
		if code == 0 {
			t.Fatal("expected non-zero exit code")
		}
		if stdout != "" {
			t.Fatalf("expected empty stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, "bogus") {
			t.Fatalf("expected stderr to name unknown command, got %q", stderr)
		}
	})

	t.Run("too many args to help", func(t *testing.T) {
		code, stdout, _ := runCLI(t, "help", "init", "extra")
		if code == 0 {
			t.Fatal("expected non-zero exit code")
		}
		if stdout != "" {
			t.Fatalf("expected empty stdout, got %q", stdout)
		}
	})

	t.Run("extra args to --help", func(t *testing.T) {
		for _, args := range [][]string{{"--help", "extra"}, {"init", "--help", "extra"}} {
			code, stdout, _ := runCLI(t, args...)
			if code == 0 {
				t.Errorf("grove %v: expected non-zero exit code", args)
			}
			if stdout != "" {
				t.Errorf("grove %v: expected empty stdout, got %q", args, stdout)
			}
		}
	})
}

func TestUnknownCommand(t *testing.T) {
	code, stdout, stderr := runCLI(t, "frobnicate")
	if code == 0 {
		t.Fatal("expected non-zero exit code for unknown command")
	}
	if stdout != "" {
		t.Fatalf("expected empty stdout, got %q", stdout)
	}
	if !strings.Contains(stderr, "frobnicate") {
		t.Fatalf("expected stderr to name unknown command, got %q", stderr)
	}
}

func TestPlaceholderCommand(t *testing.T) {
	code, stdout, stderr := runCLI(t, "undo")
	if code == 0 {
		t.Fatal("expected non-zero exit code for unimplemented command")
	}
	if stdout != "" {
		t.Fatalf("expected empty stdout, got %q", stdout)
	}
	if !strings.Contains(stderr, "not implemented yet") {
		t.Fatalf("expected not-implemented error, got %q", stderr)
	}
}

func TestInitCommand(t *testing.T) {
	t.Run("current directory and second run fails", func(t *testing.T) {
		dir := t.TempDir()
		var stdout, stderr bytes.Buffer
		app := &cli{cwd: dir, stdin: strings.NewReader(""), stdout: &stdout, stderr: &stderr}

		if code := app.run([]string{"init"}); code != 0 {
			t.Fatalf("first init failed (exit %d): %s", code, stderr.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("expected empty stderr, got %q", stderr.String())
		}
		if !strings.Contains(stdout.String(), "Initialized empty Grove repository in") {
			t.Fatalf("unexpected stdout: %q", stdout.String())
		}

		stdout.Reset()
		stderr.Reset()
		if code := app.run([]string{"init"}); code == 0 {
			t.Fatal("expected second init to fail")
		}
		if stdout.Len() != 0 {
			t.Fatalf("expected empty stdout on failure, got %q", stdout.String())
		}
		if !strings.Contains(stderr.String(), "already exists") {
			t.Fatalf("expected already-exists error, got %q", stderr.String())
		}
	})

	t.Run("target subdirectory", func(t *testing.T) {
		code, stdout, stderr := runCLI(t, "init", "sub/myrepo")
		if code != 0 {
			t.Fatalf("init sub/myrepo failed (exit %d): %s", code, stderr)
		}
		if !strings.Contains(stdout, "myrepo") {
			t.Fatalf("expected output to mention target path, got %q", stdout)
		}
	})

	t.Run("extra arguments rejected", func(t *testing.T) {
		code, stdout, _ := runCLI(t, "init", "a", "b")
		if code == 0 {
			t.Fatal("expected non-zero exit code for extra arguments")
		}
		if stdout != "" {
			t.Fatalf("expected empty stdout, got %q", stdout)
		}
	})
}

func TestCLIBinary(t *testing.T) {
	env := testutil.New(t)

	// Sanity check: the test helper isolates real Git from host config.
	if cfg := env.MustRunGit("config", "--list"); strings.TrimSpace(cfg.Stdout) != "" {
		t.Fatalf("expected isolated git config to be empty, got:\n%s", cfg.Stdout)
	}

	okRes := env.MustRunGrove()
	if okRes.Stderr != "" {
		t.Fatalf("expected empty stderr, got %q", okRes.Stderr)
	}
	if !strings.Contains(okRes.Stdout, "Available commands:") {
		t.Fatalf("expected command list, got %q", okRes.Stdout)
	}

	errRes := env.RunGrove("does-not-exist")
	if errRes.ExitCode == 0 {
		t.Fatal("expected non-zero exit code")
	}
	if errRes.Stdout != "" {
		t.Fatalf("expected empty stdout, got %q", errRes.Stdout)
	}
	if !strings.Contains(errRes.Stderr, "does-not-exist") {
		t.Fatalf("expected stderr to name unknown command, got %q", errRes.Stderr)
	}
}

// initEnv is a new workspace with a Grove repository in it.
func initEnv(t *testing.T) *testutil.Env {
	e := testutil.New(t)
	e.MustRunGrove("init")
	return e
}

// output runs grove and returns what it printed, without the last newline.
func output(e *testutil.Env, args ...string) string {
	e.T.Helper()
	return strings.TrimSpace(e.MustRunGrove(args...).Stdout)
}

func TestHelpAndDoubleDash(t *testing.T) {
	e := initEnv(t)
	for _, args := range [][]string{{"hash-object", "-w", "-h"}, {"ls-tree", "-r", "-h"}, {"cat-file", "-p", "-h"}} {
		if got := output(e, args...); !strings.HasPrefix(got, "usage: grove "+args[0]) {
			t.Errorf("%v printed %q", args, got)
		}
	}
	e.WriteFile("-foo", []byte("f"))
	e.MustRunGrove("add", "--", "-foo")
	e.MustRunGrove("rm", "--cached", "--", "-foo")
	for _, args := range [][]string{{"add", "-x"}, {"add", "--"}, {"add", ""}, {"rm", "--cached", "-x"}} {
		if e.RunGrove(args...).ExitCode == 0 {
			t.Errorf("%q succeeded", args)
		}
	}
}

func TestInitRefusesFlags(t *testing.T) {
	e := testutil.New(t)
	for _, flag := range []string{"--bare", "-q"} {
		if res := e.RunGrove("init", flag); res.ExitCode == 0 {
			t.Errorf("init %s succeeded", flag)
		}
	}
	e.MustRunGrove("init", "./-dash")
}

func TestVersionCommand(t *testing.T) {
	for _, name := range []string{"version", "--version"} {
		code, stdout, stderr := runCLI(t, name)
		if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "grove version ") || strings.TrimSpace(stdout) == "grove version" {
			t.Errorf("%s: exit=%d stdout=%q stderr=%q", name, code, stdout, stderr)
		}
	}
	if code, stdout, _ := runCLI(t, "version", "--help"); code != 0 || !strings.Contains(stdout, "usage: grove version") {
		t.Errorf("help: exit=%d stdout=%q", code, stdout)
	}
	if code, stdout, _ := runCLI(t, "version", "extra"); code == 0 || stdout != "" {
		t.Errorf("extra argument: exit=%d stdout=%q", code, stdout)
	}
}
