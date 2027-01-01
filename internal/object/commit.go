package object

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var ErrInvalidCommit = errors.New("invalid commit object")

// Signature records who authored or committed a snapshot and when.
type Signature struct {
	Name  string
	Email string
	When  time.Time
}

// Commit represents a decoded Git-compatible commit object.
type Commit struct {
	Tree      string
	Parents   []string
	Author    Signature
	Committer Signature
	Message   string
}

// FormatTZOffset formats a timezone offset in seconds east of UTC as ±HHMM
// (for example, +0530 or -0500).
func FormatTZOffset(offsetSeconds int) string {
	sign := '+'
	if offsetSeconds < 0 {
		sign = '-'
		offsetSeconds = -offsetSeconds
	}
	totalMins := offsetSeconds / 60
	return fmt.Sprintf("%c%02d%02d", sign, totalMins/60, totalMins%60)
}

// ParseTZOffset parses a Git ±HHMM timezone offset into seconds east of UTC.
func ParseTZOffset(s string) (int, error) {
	if len(s) != 5 || (s[0] != '+' && s[0] != '-') {
		return 0, fmt.Errorf("invalid timezone offset %q", s)
	}
	// Atoi alone would take a second sign, as in "+01+5".
	if strings.Trim(s[1:], "0123456789") != "" {
		return 0, fmt.Errorf("invalid timezone offset %q", s)
	}
	hours, err1 := strconv.Atoi(s[1:3])
	mins, err2 := strconv.Atoi(s[3:5])
	if err1 != nil || err2 != nil || hours < 0 || hours > 23 || mins < 0 || mins > 59 {
		return 0, fmt.Errorf("invalid timezone offset %q", s)
	}
	offset := (hours*60 + mins) * 60
	if s[0] == '-' {
		offset = -offset
	}
	return offset, nil
}

// ParseGitDate parses Git's raw timestamp format "<unix-seconds> <±HHMM>".
func ParseGitDate(s string) (time.Time, error) {
	secStr, tzStr, ok := strings.Cut(strings.TrimSpace(s), " ")
	if !ok {
		return time.Time{}, fmt.Errorf("invalid git date %q (expected '<unix-seconds> <±HHMM>')", s)
	}
	secs, err := strconv.ParseInt(secStr, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid unix timestamp %q: %w", secStr, err)
	}
	offset, err := ParseTZOffset(strings.TrimSpace(tzStr))
	if err != nil {
		return time.Time{}, err
	}
	loc := time.FixedZone("", offset)
	return time.Unix(secs, 0).In(loc), nil
}

// EncodeCommit validates and serializes a commit into Git's exact text layout.
func EncodeCommit(c Commit) ([]byte, error) {
	treeID, err := normalizeFullID(c.Tree)
	if err != nil {
		return nil, fmt.Errorf("%w: tree %v", ErrInvalidCommit, err)
	}

	parents := make([]string, len(c.Parents))
	for i, p := range c.Parents {
		id, err := normalizeFullID(p)
		if err != nil {
			return nil, fmt.Errorf("%w: parent %v", ErrInvalidCommit, err)
		}
		parents[i] = id
	}

	authorLine, err := formatSignature(c.Author)
	if err != nil {
		return nil, fmt.Errorf("%w: author: %v", ErrInvalidCommit, err)
	}
	committerLine, err := formatSignature(c.Committer)
	if err != nil {
		return nil, fmt.Errorf("%w: committer: %v", ErrInvalidCommit, err)
	}

	var b strings.Builder
	b.WriteString("tree ")
	b.WriteString(treeID)
	b.WriteByte('\n')
	for _, p := range parents {
		b.WriteString("parent ")
		b.WriteString(p)
		b.WriteByte('\n')
	}
	b.WriteString("author ")
	b.WriteString(authorLine)
	b.WriteByte('\n')
	b.WriteString("committer ")
	b.WriteString(committerLine)
	b.WriteByte('\n')
	b.WriteByte('\n')

	if c.Message != "" {
		b.WriteString(c.Message)
		if !strings.HasSuffix(c.Message, "\n") {
			b.WriteByte('\n')
		}
	}

	return []byte(b.String()), nil
}

// DecodeCommit parses Git's commit body bytes back into a Commit struct.
func DecodeCommit(data []byte) (Commit, error) {
	headerBytes, msgBytes, ok := bytes.Cut(data, []byte("\n\n"))
	if !ok {
		return Commit{}, fmt.Errorf("%w: missing blank line before message", ErrInvalidCommit)
	}

	var c Commit
	var hasAuthor, hasCommitter bool

	rest := string(headerBytes)
	for rest != "" {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		key, val, ok := strings.Cut(line, " ")
		if !ok {
			return Commit{}, fmt.Errorf("%w: malformed header line %q", ErrInvalidCommit, line)
		}

		switch key {
		case "tree":
			if c.Tree != "" {
				return Commit{}, fmt.Errorf("%w: duplicate tree header", ErrInvalidCommit)
			}
			id, err := normalizeFullID(val)
			if err != nil {
				return Commit{}, fmt.Errorf("%w: tree %v", ErrInvalidCommit, err)
			}
			c.Tree = id
		case "parent":
			id, err := normalizeFullID(val)
			if err != nil {
				return Commit{}, fmt.Errorf("%w: parent %v", ErrInvalidCommit, err)
			}
			c.Parents = append(c.Parents, id)
		case "author":
			if hasAuthor {
				return Commit{}, fmt.Errorf("%w: duplicate author header", ErrInvalidCommit)
			}
			sig, err := parseSignature(val)
			if err != nil {
				return Commit{}, fmt.Errorf("%w: author: %v", ErrInvalidCommit, err)
			}
			c.Author = sig
			hasAuthor = true
		case "committer":
			if hasCommitter {
				return Commit{}, fmt.Errorf("%w: duplicate committer header", ErrInvalidCommit)
			}
			sig, err := parseSignature(val)
			if err != nil {
				return Commit{}, fmt.Errorf("%w: committer: %v", ErrInvalidCommit, err)
			}
			c.Committer = sig
			hasCommitter = true
		}
	}

	if c.Tree == "" {
		return Commit{}, fmt.Errorf("%w: missing tree header", ErrInvalidCommit)
	}
	if !hasAuthor {
		return Commit{}, fmt.Errorf("%w: missing author header", ErrInvalidCommit)
	}
	if !hasCommitter {
		return Commit{}, fmt.Errorf("%w: missing committer header", ErrInvalidCommit)
	}

	c.Message = string(msgBytes)
	return c, nil
}

func normalizeFullID(id string) (string, error) {
	if len(id) != fullIDLen {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	lower := strings.ToLower(id)
	if !isLowerHex(lower) {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	return lower, nil
}

func formatSignature(s Signature) (string, error) {
	name := strings.TrimSpace(s.Name)
	email := strings.TrimSpace(s.Email)
	if name == "" {
		return "", errors.New("empty name")
	}
	if email == "" {
		return "", errors.New("empty email")
	}
	if strings.ContainsAny(name, "<>\r\n\x00") || strings.ContainsAny(email, "<>\r\n\x00") {
		return "", errors.New("name or email contains forbidden characters")
	}
	_, offset := s.When.Zone()
	return fmt.Sprintf("%s <%s> %d %s", name, email, s.When.Unix(), FormatTZOffset(offset)), nil
}

func parseSignature(s string) (Signature, error) {
	lt := strings.IndexByte(s, '<')
	gt := strings.IndexByte(s, '>')
	if lt <= 0 || gt <= lt+1 || s[lt-1] != ' ' {
		return Signature{}, fmt.Errorf("malformed identity %q", s)
	}

	name := s[:lt-1]
	email := s[lt+1 : gt]
	datePart := s[gt+1:]
	if !strings.HasPrefix(datePart, " ") {
		return Signature{}, fmt.Errorf("missing date in %q", s)
	}

	when, err := ParseGitDate(datePart[1:])
	if err != nil {
		return Signature{}, err
	}

	return Signature{
		Name:  name,
		Email: email,
		When:  when,
	}, nil
}
