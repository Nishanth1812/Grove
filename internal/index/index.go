// Package index reads and writes the staging list, .grove/grove-index: what
// goes into the next commit.
//
// Format version 1 is a version line followed by one line per file, sorted by
// path:
//
//	<mode> <blob ID> <size> <modified, Unix nanoseconds> "<path>"
//
// Format version 2 appends an integrity trailer after the entries so that
// truncation (even at a line boundary) or corruption is detected:
//
//	end <entry count> <sha1 hex of header and entry lines>
//
// Paths are relative to the top of the project, use forward slashes and are
// quoted as Go strings, so any file name fits on one line.
package index

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/repo"
)

// FileName is the staging list's name inside .grove. It is not "index", which
// real Git would read as its own when a test renames .grove to .git.
const FileName = "grove-index"

const (
	headerV1 = "grove-index 1"
	headerV2 = "grove-index 2"
)

// Entry is one staged file. Size and MTime describe the file when it was added;
// MTime is 0 when there is no time to trust, and then Size means nothing.
type Entry struct {
	Mode  string
	ID    string
	Size  int64
	MTime int64
	Path  string
}

// Read loads the staging list. A missing file gives an os.ErrNotExist error.
// The list is untrusted, so every line and path is validated.
func Read(file string) ([]Entry, error) {
	info, err := os.Lstat(file)
	if err != nil {
		return nil, fmt.Errorf("read staging list: %w", err)
	}
	// A linked list could show another file's contents in the errors below.
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("staging list %s is not a regular file", file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read staging list: %w", err)
	}
	entries, err := parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("damaged staging list %s: %w", file, err)
	}
	// A file changed in the same instant the list was written can keep the
	// recorded size and time. Forgetting such times makes status read the file,
	// and keeps doing so after the list is written again.
	written := info.ModTime().UnixNano()
	for i := range entries {
		if entries[i].MTime >= written {
			entries[i].MTime = 0
		}
	}
	return entries, nil
}

func parse(data string) ([]Entry, error) {
	lines := strings.Split(data, "\n")
	var v2 bool
	switch lines[0] {
	case headerV1:
		v2 = false
	case headerV2:
		v2 = true
	default:
		return nil, fmt.Errorf("unsupported version line %q", lines[0])
	}
	if len(lines) < 2 || lines[len(lines)-1] != "" {
		return nil, errors.New("the file is cut off")
	}

	entryLines := lines[1 : len(lines)-1]
	if v2 {
		if len(entryLines) == 0 {
			return nil, errors.New("missing integrity trailer")
		}
		trailer := entryLines[len(entryLines)-1]
		entryLines = entryLines[:len(entryLines)-1]
		rest, ok := strings.CutPrefix(trailer, "end ")
		if !ok {
			return nil, errors.New("missing integrity trailer")
		}
		countStr, sumStr, ok := strings.Cut(rest, " ")
		if !ok || strings.Contains(sumStr, " ") {
			return nil, fmt.Errorf("bad integrity trailer %q", trailer)
		}
		count, err := strconv.Atoi(countStr)
		if err != nil || count != len(entryLines) || strconv.Itoa(count) != countStr {
			return nil, fmt.Errorf("entry count mismatch: trailer says %q, got %d", countStr, len(entryLines))
		}
		bodyLen := len(data) - len(trailer) - 1
		sum := sha1.Sum([]byte(data[:bodyLen]))
		if hex.EncodeToString(sum[:]) != sumStr {
			return nil, errors.New("checksum mismatch")
		}
	}

	entries := make([]Entry, 0, len(entryLines))
	for _, line := range entryLines {
		// Cut by hand, as SplitN allocates for every line.
		var fields [5]string
		ok := true
		rest := line
		for i := range 4 {
			var found bool
			fields[i], rest, found = strings.Cut(rest, " ")
			ok = ok && found
		}
		if fields[4] = rest; !ok || !strings.HasPrefix(rest, `"`) {
			return nil, fmt.Errorf("bad line %q", line)
		}
		size, sizeErr := strconv.ParseInt(fields[2], 10, 64)
		mtime, timeErr := strconv.ParseInt(fields[3], 10, 64)
		path, pathErr := strconv.Unquote(fields[4])
		if err := errors.Join(sizeErr, timeErr, pathErr); err != nil {
			return nil, fmt.Errorf("bad line %q: %w", line, err)
		}
		entries = append(entries, Entry{Mode: fields[0], ID: fields[1], Size: size, MTime: mtime, Path: path})
	}
	return entries, check(entries)
}

// check reports whether entries, in path order, describe a real set of files.
func check(entries []Entry) error {
	files := make(map[string]bool, len(entries))
	for i, e := range entries {
		if e.Mode != object.ModeFile && e.Mode != object.ModeExec {
			return fmt.Errorf("unsupported mode %q for %q", e.Mode, e.Path)
		}
		if len(e.ID) != 40 || strings.Trim(e.ID, "0123456789abcdef") != "" {
			return fmt.Errorf("invalid object ID %q for %q", e.ID, e.Path)
		}
		if e.Size < 0 {
			return fmt.Errorf("negative size for %q", e.Path)
		}
		end := 0 // just past the folders above part
		for part := range strings.SplitSeq(e.Path, "/") {
			if err := object.ValidateEntryName(part); err != nil {
				return fmt.Errorf("path %q: %w", e.Path, err)
			}
			// A slice of the path, so that a long list costs no allocation here.
			if end > 0 && files[e.Path[:end-1]] {
				return fmt.Errorf("%q is listed as a file and as a folder", e.Path[:end-1])
			}
			end += len(part) + 1
		}
		if i > 0 && e.Path <= entries[i-1].Path {
			return fmt.Errorf("%q is repeated or out of order", e.Path)
		}
		files[e.Path] = true
	}
	return nil
}

func encodeV1(sorted []Entry) []byte {
	out := []byte(headerV1 + "\n")
	for _, e := range sorted {
		out = fmt.Appendf(out, "%s %s %d %d %s\n", e.Mode, e.ID, e.Size, e.MTime, strconv.Quote(e.Path))
	}
	return out
}

func encodeV2(sorted []Entry) []byte {
	out := []byte(headerV2 + "\n")
	for _, e := range sorted {
		out = fmt.Appendf(out, "%s %s %d %d %s\n", e.Mode, e.ID, e.Size, e.MTime, strconv.Quote(e.Path))
	}
	sum := sha1.Sum(out)
	return fmt.Appendf(out, "end %d %s\n", len(sorted), hex.EncodeToString(sum[:]))
}

// existingV1 reports whether file already exists on disk in format version 1,
// so existing repositories are not upgraded automatically. Any error other than
// os.ErrNotExist is returned so a transient failure cannot trigger an upgrade.
func existingV1(file string) (bool, error) {
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	var buf [len(headerV1) + 1]byte
	n, err := f.Read(buf[:])
	if err != nil && !errors.Is(err, os.ErrNotExist) && n == 0 {
		return false, err
	}
	return string(buf[:n]) == headerV1+"\n", nil
}

// Encode gives a list, in path order, without the sizes and times of its files,
// so that equal lists are equal byte for byte. Decode reads it back.
func Encode(entries []Entry) []byte {
	plain := slices.Clone(entries)
	for i := range plain {
		plain[i].Size, plain[i].MTime = 0, 0
	}
	return encodeV1(plain)
}

// Decode reads and checks a list made by Encode.
func Decode(data []byte) ([]Entry, error) {
	return parse(string(data))
}

// Write replaces the staging list through a temporary file and a rename, so a
// crash leaves either the old list or the new one. New lists use format version
// 2 with an integrity trailer; existing version 1 lists keep version 1.
func Write(file string, entries []Entry) error {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	if err := check(sorted); err != nil {
		return fmt.Errorf("write staging list: %w", err)
	}

	v1, err := existingV1(file)
	if err != nil {
		return fmt.Errorf("write staging list: %w", err)
	}
	var out []byte
	if v1 {
		out = encodeV1(sorted)
	} else {
		out = encodeV2(sorted)
	}
	if err := repo.WriteFileAtomic(file, out); err != nil {
		return fmt.Errorf("write staging list: %w", err)
	}
	return nil
}
