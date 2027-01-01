package testutil

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Result holds the captured output and exit status of a command run.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Env is an isolated test workspace for running Grove and real Git side by side.
type Env struct {
	T        *testing.T
	Dir      string
	GroveBin string

	extraEnv map[string]string
	baseEnv  []string
}

var (
	buildOnce sync.Once
	builtBin  string
	buildErr  error
)

// Main runs a package's tests, then removes the grove binary built for them.
func Main(m *testing.M) {
	code := m.Run()
	if builtBin != "" {
		_ = os.RemoveAll(filepath.Dir(builtBin))
	}
	os.Exit(code)
}

// New creates a fresh temporary workspace with isolated Git configuration.
func New(t *testing.T) *Env {
	t.Helper()

	bin, err := groveBinary()
	if err != nil {
		t.Fatalf("build grove binary: %v", err)
	}

	workDir := t.TempDir()
	homeDir := t.TempDir()
	emptyGitConfig := filepath.Join(homeDir, "gitconfig")
	if err := os.WriteFile(emptyGitConfig, nil, 0o600); err != nil {
		t.Fatalf("create isolated gitconfig: %v", err)
	}

	baseEnv := isolatedEnv(homeDir, emptyGitConfig)

	return &Env{
		T:        t,
		Dir:      workDir,
		GroveBin: bin,
		extraEnv: make(map[string]string),
		baseEnv:  baseEnv,
	}
}

// SetEnv sets an environment variable for subsequent Grove and Git runs.
func (e *Env) SetEnv(key, value string) {
	e.extraEnv[key] = value
}

// RunGrove executes Grove in e.Dir and returns its output and exit code.
func (e *Env) RunGrove(args ...string) Result {
	e.T.Helper()
	return e.RunGroveIn(e.Dir, args...)
}

// RunGroveIn executes Grove in dir and returns its output and exit code.
func (e *Env) RunGroveIn(dir string, args ...string) Result {
	e.T.Helper()
	return e.runCmd(dir, e.GroveBin, args...)
}

// MustRunGrove executes Grove in e.Dir and fails the test if it exits non-zero.
func (e *Env) MustRunGrove(args ...string) Result {
	e.T.Helper()
	res := e.RunGrove(args...)
	if res.ExitCode != 0 {
		e.T.Fatalf("grove %v failed (exit %d)\nstdout: %s\nstderr: %s", args, res.ExitCode, res.Stdout, res.Stderr)
	}
	return res
}

// RunGit executes real Git in e.Dir with isolated configuration.
func (e *Env) RunGit(args ...string) Result {
	e.T.Helper()
	return e.RunGitIn(e.Dir, args...)
}

// RunGitIn executes real Git in dir with isolated configuration.
func (e *Env) RunGitIn(dir string, args ...string) Result {
	e.T.Helper()
	return e.runCmd(dir, "git", args...)
}

// MustRunGit executes real Git in e.Dir and fails the test if it exits non-zero.
func (e *Env) MustRunGit(args ...string) Result {
	e.T.Helper()
	res := e.RunGit(args...)
	if res.ExitCode != 0 {
		e.T.Fatalf("git %v failed (exit %d)\nstdout: %s\nstderr: %s", args, res.ExitCode, res.Stdout, res.Stderr)
	}
	return res
}

// WriteFile writes data to a path relative to e.Dir, creating parent directories.
func (e *Env) WriteFile(relPath string, data []byte) {
	e.T.Helper()
	full := filepath.Join(e.Dir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		e.T.Fatalf("mkdir for %s: %v", relPath, err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		e.T.Fatalf("write %s: %v", relPath, err)
	}
}

// ReadFile reads a file relative to e.Dir.
func (e *Env) ReadFile(relPath string) []byte {
	e.T.Helper()
	full := filepath.Join(e.Dir, filepath.FromSlash(relPath))
	data, err := os.ReadFile(full)
	if err != nil {
		e.T.Fatalf("read %s: %v", relPath, err)
	}
	return data
}

func (e *Env) runCmd(dir, name string, args ...string) Result {
	e.T.Helper()

	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = e.mergedEnv()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			e.T.Fatalf("run %s %v: %v", name, args, err)
		}
	}

	return Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
	}
}

func (e *Env) mergedEnv() []string {
	out := make([]string, 0, len(e.baseEnv)+len(e.extraEnv))
	for _, kv := range e.baseEnv {
		key, _, ok := strings.Cut(kv, "=")
		if ok && hasEnvKey(e.extraEnv, key) {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range e.extraEnv {
		out = append(out, k+"="+v)
	}
	return out
}

func hasEnvKey(m map[string]string, key string) bool {
	if _, ok := m[key]; ok {
		return true
	}
	if runtime.GOOS == "windows" {
		for k := range m {
			if strings.EqualFold(k, key) {
				return true
			}
		}
	}
	return false
}

func isolatedEnv(homeDir, gitConfigPath string) []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "GIT_") || strings.HasPrefix(upper, "GROVE_") {
			continue
		}
		switch upper {
		case "HOME", "USERPROFILE", "XDG_CONFIG_HOME":
			continue
		}
		env = append(env, kv)
	}

	env = append(env,
		"HOME="+homeDir,
		"USERPROFILE="+homeDir,
		"XDG_CONFIG_HOME="+homeDir,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+gitConfigPath,
		"GIT_TERMINAL_PROMPT=0",
	)
	return env
}

func groveBinary() (string, error) {
	buildOnce.Do(func() {
		root, err := moduleRoot()
		if err != nil {
			buildErr = err
			return
		}

		dir, err := os.MkdirTemp("", "grove-test-bin-*")
		if err != nil {
			buildErr = fmt.Errorf("create temp dir for grove binary: %w", err)
			return
		}

		binName := "grove"
		if runtime.GOOS == "windows" {
			binName += ".exe"
		}
		outPath := filepath.Join(dir, binName)

		args := []string{"build"}
		if raceEnabled {
			args = append(args, "-race")
		}
		args = append(args, "-o", outPath, "./cmd/grove")
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			buildErr = fmt.Errorf("go build ./cmd/grove: %w: %s", err, strings.TrimSpace(stderr.String()))
			return
		}

		builtBin = outPath
	})

	return builtBin, buildErr
}

func moduleRoot() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("could not determine testutil source path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..")), nil
}
