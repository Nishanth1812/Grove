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
	code, stdout, stderr := runCLI(t, "init")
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
