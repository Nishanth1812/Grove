package repo

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DirName          = ".grove"
	FormatVersion    = 0
	DefaultBranch    = "main"
	DefaultUserName  = "Grove User"
	DefaultUserEmail = "user@example.com"
)

var (
	ErrNotRepository = errors.New("not a Grove repository")
	ErrAlreadyExists = errors.New("grove repository already exists")
)

// Repo represents an open Grove repository on disk.
type Repo struct {
	WorkTree string
	GroveDir string
}

// Config holds the parsed settings from .grove/config.
type Config struct {
	FormatVersion int
	UserName      string
	UserEmail     string
}

// Path joins elements relative to the .grove directory.
func (r *Repo) Path(elem ...string) string {
	parts := make([]string, 0, len(elem)+1)
	parts = append(parts, r.GroveDir)
	parts = append(parts, elem...)
	return filepath.Join(parts...)
}

// Init creates a new Grove repository inside dir.
// It creates dir if needed, refuses without modifying anything if .grove
// already exists, and moves the completed .grove directory into place
// atomically so an interrupted run leaves no half-made repository.
func Init(dir string) (*Repo, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve path %q: %w", dir, err)
	}

	if info, err := os.Stat(absDir); err == nil {
		if !info.IsDir() {
			return nil, fmt.Errorf("target path %q is not a directory", absDir)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(absDir, 0o755); err != nil {
			return nil, fmt.Errorf("create directory %q: %w", absDir, err)
		}
	} else {
		return nil, fmt.Errorf("inspect directory %q: %w", absDir, err)
	}

	groveDir := filepath.Join(absDir, DirName)
	if _, err := os.Lstat(groveDir); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrAlreadyExists, groveDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("check %q: %w", groveDir, err)
	}

	// Stage the complete repository layout inside a temp directory in the same
	// parent folder so the final rename is atomic and same-filesystem.
	tmpDir, err := os.MkdirTemp(absDir, ".grove-init-*")
	if err != nil {
		return nil, fmt.Errorf("create staging directory: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	for _, sub := range []string{"objects", filepath.Join("refs", "heads")} {
		if err := os.MkdirAll(filepath.Join(tmpDir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("create %s: %w", sub, err)
		}
	}

	headContent := fmt.Sprintf("ref: refs/heads/%s\n", DefaultBranch)
	if err := os.WriteFile(filepath.Join(tmpDir, "HEAD"), []byte(headContent), 0o644); err != nil {
		return nil, fmt.Errorf("write HEAD: %w", err)
	}

	configContent := fmt.Sprintf(
		"[core]\n\trepositoryformatversion = %d\n[user]\n\tname = %s\n\temail = %s\n",
		FormatVersion,
		DefaultUserName,
		DefaultUserEmail,
	)
	if err := os.WriteFile(filepath.Join(tmpDir, "config"), []byte(configContent), 0o644); err != nil {
		return nil, fmt.Errorf("write config: %w", err)
	}

	if err := os.Rename(tmpDir, groveDir); err != nil {
		if _, statErr := os.Lstat(groveDir); statErr == nil {
			return nil, fmt.Errorf("%w: %s", ErrAlreadyExists, groveDir)
		}
		return nil, fmt.Errorf("finalize %s: %w", groveDir, err)
	}
	cleanup = false

	return &Repo{
		WorkTree: absDir,
		GroveDir: groveDir,
	}, nil
}

// Open finds the nearest Grove repository at or above startDir and validates
// its configuration and format version.
func Open(startDir string) (*Repo, error) {
	absStart, err := filepath.Abs(startDir)
	if err != nil {
		return nil, fmt.Errorf("resolve path %q: %w", startDir, err)
	}

	info, err := os.Stat(absStart)
	if err != nil {
		return nil, fmt.Errorf("inspect %q: %w", absStart, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("path %q is not a directory", absStart)
	}

	dir := absStart
	for {
		candidate := filepath.Join(dir, DirName)
		if cInfo, err := os.Stat(candidate); err == nil && cInfo.IsDir() {
			r := &Repo{
				WorkTree: dir,
				GroveDir: candidate,
			}
			if err := r.validate(); err != nil {
				return nil, err
			}
			return r, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, ErrNotRepository
		}
		dir = parent
	}
}

// Config reads and parses .grove/config.
func (r *Repo) Config() (Config, error) {
	data, err := os.ReadFile(r.Path("config"))
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	return parseConfig(data)
}

func (r *Repo) validate() error {
	if _, err := os.Stat(r.Path("HEAD")); err != nil {
		return fmt.Errorf("invalid Grove repository at %s: missing HEAD", r.GroveDir)
	}

	cfg, err := r.Config()
	if err != nil {
		return fmt.Errorf("invalid Grove repository at %s: %w", r.GroveDir, err)
	}
	if cfg.FormatVersion != FormatVersion {
		return fmt.Errorf("unsupported repository format version %d (supported: %d)", cfg.FormatVersion, FormatVersion)
	}
	return nil
}

func parseConfig(data []byte) (Config, error) {
	var cfg Config
	var section string
	hasVersion := false

	scanner := bufio.NewScanner(bytes.NewReader(data))
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}

		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if section == "" {
				return Config{}, fmt.Errorf("config line %d: empty section name", lineNum)
			}
			continue
		}

		if section == "" {
			return Config{}, fmt.Errorf("config line %d: key outside of section", lineNum)
		}

		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return Config{}, fmt.Errorf("config line %d: expected key = value", lineNum)
		}

		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)

		switch section + "." + key {
		case "core.repositoryformatversion":
			v, err := strconv.Atoi(val)
			if err != nil {
				return Config{}, fmt.Errorf("config line %d: invalid repositoryformatversion %q", lineNum, val)
			}
			cfg.FormatVersion = v
			hasVersion = true
		case "user.name":
			cfg.UserName = val
		case "user.email":
			cfg.UserEmail = val
		}
	}

	if err := scanner.Err(); err != nil {
		return Config{}, fmt.Errorf("scan config: %w", err)
	}
	if !hasVersion {
		return Config{}, errors.New("config missing core.repositoryformatversion")
	}

	return cfg, nil
}
