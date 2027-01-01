package object

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

const (
	ModeFile = "100644"
	ModeExec = "100755"
	ModeDir  = "40000"

	rawHashLen = 20
)

var (
	ErrUnsafeName  = errors.New("unsafe tree entry name")
	ErrInvalidTree = errors.New("invalid tree object")
)

// TreeEntry represents one entry inside a Git-compatible tree object.
type TreeEntry struct {
	Mode string
	Name string
	ID   string
}

// ValidMode reports whether mode is a supported Grove tree entry mode.
func ValidMode(mode string) bool {
	return mode == ModeFile || mode == ModeExec || mode == ModeDir
}

// EntryType returns the object type corresponding to a tree entry mode.
func EntryType(mode string) Type {
	if mode == ModeDir {
		return TypeTree
	}
	return TypeBlob
}

// DisplayMode returns the 6-character mode string printed by ls-tree.
func DisplayMode(mode string) string {
	if mode == ModeDir {
		return "040000"
	}
	return mode
}

// ValidateEntryName rejects tree entry names that could escape the working
// tree, touch repository metadata, or break on Windows/Unix filesystems.
func ValidateEntryName(name string) error {
	// Nearly every name is plain, and reading a long list checks each of them.
	if isPlainName(name) && !isWindowsReserved(strings.ToLower(name)) {
		return nil
	}
	return checkName(name)
}

// isPlainName reports whether name is printable ASCII holding none of what the
// full check looks for, so that only a device name can be wrong with it.
func isPlainName(name string) bool {
	if name == "" || name[0] == '.' || name[len(name)-1] == '.' {
		return false
	}
	for i := range len(name) {
		if c := name[i]; c <= ' ' || c >= 0x7f || c == '/' || c == '\\' || c == ':' || c == '~' {
			return false
		}
	}
	return true
}

// checkName is the full check behind ValidateEntryName.
func checkName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("%w: %q", ErrUnsafeName, name)
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("%w: %q", ErrUnsafeName, name)
	}
	if !filepath.IsLocal(name) {
		return fmt.Errorf("%w: %q", ErrUnsafeName, name)
	}

	// Windows silently strips trailing dots and spaces, so inspect the trimmed form.
	trimmed := strings.TrimRight(name, ". ")
	if trimmed == "" {
		return fmt.Errorf("%w: %q", ErrUnsafeName, name)
	}

	// Also see through the forms macOS and NTFS treat as .git or .grove: marks
	// that HFS+ ignores, and ":stream" after a name.
	meta, _, _ := strings.Cut(strings.Map(dropIgnorable, name), ":")
	meta = strings.ToLower(strings.TrimRight(meta, ". "))
	if meta == ".grove" || meta == ".git" || isShortAlias(meta, "grove") || isShortAlias(meta, "git") || isWindowsReserved(meta) {
		return fmt.Errorf("%w: %q", ErrUnsafeName, name)
	}

	lower := strings.ToLower(trimmed)
	if lower == ".grove" || lower == ".git" || isShortAlias(lower, "grove") || isShortAlias(lower, "git") {
		return fmt.Errorf("%w: %q", ErrUnsafeName, name)
	}

	if isWindowsReserved(lower) {
		return fmt.Errorf("%w: %q", ErrUnsafeName, name)
	}
	return nil
}

// dropIgnorable removes the code points HFS+ skips when comparing names.
func dropIgnorable(r rune) rune {
	switch {
	case r >= 0x200c && r <= 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x206a && r <= 0x206f, r == 0xfeff:
		return -1
	}
	return r
}

func isShortAlias(lower, prefix string) bool {
	rest, ok := strings.CutPrefix(lower, prefix+"~")
	if !ok {
		return false
	}
	digits, _, _ := strings.Cut(rest, ".")
	if digits == "" {
		return false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	return true
}

func isWindowsReserved(lower string) bool {
	stem, _, _ := strings.Cut(lower, ".")
	switch strings.TrimRight(stem, " ") {
	case "con", "prn", "aux", "nul", "conin$", "conout$",
		"com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9",
		"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9",
		"com¹", "com²", "com³", "lpt¹", "lpt²", "lpt³":
		return true
	}
	return false
}

func treeSortKey(e TreeEntry) string {
	if e.Mode == ModeDir {
		return e.Name + "/"
	}
	return e.Name
}

// EncodeTree validates, sorts in Git's tree order, and encodes entries into
// Git's binary tree payload ("<mode> <name>\x00<20 raw hash bytes>").
func EncodeTree(entries []TreeEntry) ([]byte, error) {
	if len(entries) == 0 {
		return nil, nil
	}

	sorted := make([]TreeEntry, len(entries))
	seen := make(map[string]struct{}, len(entries))
	totalSize := 0

	for i, e := range entries {
		if !ValidMode(e.Mode) {
			return nil, fmt.Errorf("%w: unsupported mode %q", ErrInvalidTree, e.Mode)
		}
		if err := ValidateEntryName(e.Name); err != nil {
			return nil, err
		}
		if _, dup := seen[e.Name]; dup {
			return nil, fmt.Errorf("%w: duplicate entry %q", ErrInvalidTree, e.Name)
		}
		seen[e.Name] = struct{}{}

		if len(e.ID) != fullIDLen {
			return nil, fmt.Errorf("%w: %q", ErrInvalidID, e.ID)
		}
		lowerID := strings.ToLower(e.ID)
		if !isLowerHex(lowerID) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidID, e.ID)
		}
		e.ID = lowerID
		sorted[i] = e
		totalSize += len(e.Mode) + 1 + len(e.Name) + 1 + rawHashLen
	}

	slices.SortFunc(sorted, func(a, b TreeEntry) int {
		return strings.Compare(treeSortKey(a), treeSortKey(b))
	})

	out := make([]byte, 0, totalSize)
	var rawID [rawHashLen]byte
	for _, e := range sorted {
		_, _ = hex.Decode(rawID[:], []byte(e.ID))
		out = append(out, e.Mode...)
		out = append(out, ' ')
		out = append(out, e.Name...)
		out = append(out, 0)
		out = append(out, rawID[:]...)
	}
	return out, nil
}

// DecodeTree parses Git's binary tree payload and validates every entry's
// mode, name safety, uniqueness, and 20-byte object ID.
func DecodeTree(data []byte) ([]TreeEntry, error) {
	var entries []TreeEntry
	seen := make(map[string]struct{})
	rest := data

	for len(rest) > 0 {
		sp := bytes.IndexByte(rest, ' ')
		if sp <= 0 {
			return nil, fmt.Errorf("%w: missing mode separator", ErrInvalidTree)
		}
		mode := string(rest[:sp])
		if !ValidMode(mode) {
			return nil, fmt.Errorf("%w: unsupported mode %q", ErrInvalidTree, mode)
		}
		rest = rest[sp+1:]

		nul := bytes.IndexByte(rest, 0)
		if nul < 0 {
			return nil, fmt.Errorf("%w: missing name terminator", ErrInvalidTree)
		}
		name := string(rest[:nul])
		if err := ValidateEntryName(name); err != nil {
			return nil, err
		}
		if _, dup := seen[name]; dup {
			return nil, fmt.Errorf("%w: duplicate entry %q", ErrInvalidTree, name)
		}
		seen[name] = struct{}{}
		rest = rest[nul+1:]

		if len(rest) < rawHashLen {
			return nil, fmt.Errorf("%w: truncated hash for %q", ErrInvalidTree, name)
		}
		id := hex.EncodeToString(rest[:rawHashLen])
		rest = rest[rawHashLen:]

		entries = append(entries, TreeEntry{
			Mode: mode,
			Name: name,
			ID:   id,
		})
	}

	return entries, nil
}
