package repo

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	DirName          = ".grove"
	FormatVersion    = 0
	DefaultBranch    = "main"
	DefaultUserName  = "Grove User"
	DefaultUserEmail = "user@example.com"

	defaultHead   = "ref: refs/heads/" + DefaultBranch + "\n"
	defaultConfig = "[core]\n\trepositoryformatversion = 0\n[user]\n\tname = " + DefaultUserName + "\n\temail = " + DefaultUserEmail + "\n"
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

	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, fmt.Errorf("prepare directory %q: %w", absDir, err)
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

	if err := os.WriteFile(filepath.Join(tmpDir, "HEAD"), []byte(defaultHead), 0o644); err != nil {
		return nil, fmt.Errorf("write HEAD: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "config"), []byte(defaultConfig), 0o644); err != nil {
		return nil, fmt.Errorf("write config: %w", err)
	}

	if err := Rename(tmpDir, groveDir); err != nil {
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
		cInfo, err := os.Lstat(candidate)
		if err == nil {
			// Walking past it would act on some outer project instead.
			if !cInfo.IsDir() {
				return nil, fmt.Errorf("invalid Grove repository: %s is not a folder", candidate)
			}
			r := &Repo{
				WorkTree: dir,
				GroveDir: candidate,
			}
			if err := r.validate(); err != nil {
				return nil, err
			}
			return r, nil
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return nil, fmt.Errorf("inspect %q: %w", candidate, err)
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
	if _, err := os.Lstat(r.Path("HEAD")); err != nil {
		return fmt.Errorf("invalid Grove repository at %s: missing HEAD", r.GroveDir)
	}
	// A link here could read or write outside the repository.
	for _, p := range []struct {
		name string
		dir  bool
	}{{"HEAD", false}, {"config", false}, {"objects", true}, {"refs", true}, {"refs/heads", true}} {
		info, err := os.Lstat(r.Path(filepath.FromSlash(p.name)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("invalid Grove repository at %s: %w", r.GroveDir, err)
		}
		if (p.dir && !info.IsDir()) || (!p.dir && !info.Mode().IsRegular()) {
			return fmt.Errorf("invalid Grove repository at %s: %s is a link or the wrong kind of file", r.GroveDir, p.name)
		}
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

	// Strip one leading UTF-8 BOM, as Git does.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	rest := string(data)
	for lineNum := 1; rest != ""; lineNum++ {
		var raw string
		raw, rest, _ = strings.Cut(rest, "\n")
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}

		if line[0] == '[' {
			end := closingBracket(line)
			if end < 0 {
				return Config{}, fmt.Errorf("config line %d: bad section header", lineNum)
			}
			section = strings.ToLower(strings.TrimSpace(line[1:end]))
			if section == "" {
				return Config{}, fmt.Errorf("config line %d: empty section name", lineNum)
			}
			// A setting may follow the header on the same line.
			line = strings.TrimSpace(line[end+1:])
			if line == "" || line[0] == '#' || line[0] == ';' {
				continue
			}
		}

		if section == "" {
			return Config{}, fmt.Errorf("config line %d: key outside of section", lineNum)
		}

		key, val, ok := strings.Cut(line, "=")
		if !ok { // a key on its own means true
			key, _, _ = strings.Cut(key, "#")
			key, _, _ = strings.Cut(key, ";")
			val = "true"
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if !validKey(key) {
			return Config{}, fmt.Errorf("config line %d: expected key = value", lineNum)
		}
		if !ok && section == "user" && (key == "name" || key == "email") {
			return Config{}, fmt.Errorf("config line %d: user.%s needs a value", lineNum, key)
		}
		text := val
		val, err := configValue(text)
		// A backslash at the end of a line carries the value on to the next.
		for errors.Is(err, errLineGoesOn) {
			var next string
			next, rest, _ = strings.Cut(rest, "\n")
			lineNum++
			text = strings.TrimSuffix(strings.TrimRight(text, " \t\r"), `\`) + next
			val, err = configValue(text)
		}
		if err != nil {
			return Config{}, fmt.Errorf("config line %d: %w", lineNum, err)
		}

		switch section {
		case "core":
			if key == "repositoryformatversion" {
				v, err := strconv.Atoi(val)
				if err != nil {
					return Config{}, fmt.Errorf("config line %d: invalid repositoryformatversion %q", lineNum, val)
				}
				cfg.FormatVersion = v
				hasVersion = true
			}
		case "user":
			switch key {
			case "name":
				cfg.UserName = val
			case "email":
				cfg.UserEmail = val
			}
		}
	}

	if !hasVersion {
		return Config{}, errors.New("config missing core.repositoryformatversion")
	}

	return cfg, nil
}

// closingBracket finds the ] ending a section header, past any quoted name and
// before any comment, or returns -1.
func closingBracket(line string) int {
	quoted := false
	for i := 1; i < len(line); i++ {
		switch {
		case line[i] == '\\':
			i++
		case line[i] == '"':
			quoted = !quoted
		case line[i] == ']' && !quoted:
			return i
		}
	}
	return -1
}

func validKey(key string) bool {
	return key != "" && !strings.ContainsFunc(key, func(r rune) bool {
		return !(r == '-' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

var errLineGoesOn = errors.New("the value goes on to the next line")

// configValue reads the text after "=" as Git does: # and ; start a comment,
// double quotes keep spaces and comment characters, and a backslash escapes.
func configValue(s string) (string, error) {
	var out []byte
	quoted := false
	end := 0 // how much to keep: unquoted spaces at the end are dropped
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			quoted = !quoted
			end = len(out)
			continue
		case c == '\\':
			i++
			if i == len(s) {
				return "", errLineGoesOn
			}
			const from, to = `"\ntb`, "\"\\\n\t\b"
			k := strings.IndexByte(from, s[i])
			if k < 0 {
				return "", errors.New("unsupported backslash escape")
			}
			c = to[k]
		case !quoted && (c == '#' || c == ';'):
			return string(out[:end]), nil
		case !quoted && (c == ' ' || c == '\t'):
			out = append(out, c)
			continue
		}
		out = append(out, c)
		end = len(out)
	}
	if quoted {
		return "", errors.New("missing closing quote")
	}
	return string(out[:end]), nil
}
