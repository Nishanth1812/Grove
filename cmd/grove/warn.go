package main

import (
	"regexp"
	"strings"
)

// add warns about these, and stages them all the same.
const largeFile = 50 << 20

var privateKey = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY`)

// risk says why adding the file at path, with this content, deserves a second
// look, or "".
func risk(path string, data []byte) string {
	s := newRiskScanner(path, false)
	_, _ = s.Write(data)
	return s.reason()
}

// riskScanner checks file content for secrets, large sizes, or conflict
// markers while streaming chunks in bounded memory.
type riskScanner struct {
	path         string
	size         int64
	foundKey     bool
	tail         []byte
	checkMarkers bool
	linePrefix   []byte // up to 9 bytes of the current line for marker checks
	hasOurs      bool
	hasSep       bool
	hasTheirs    bool
}

func newRiskScanner(path string, checkMarkers bool) *riskScanner {
	return &riskScanner{path: path, checkMarkers: checkMarkers}
}

func (s *riskScanner) Write(p []byte) (int, error) {
	s.size += int64(len(p))
	if !s.foundKey {
		buf := p
		if len(s.tail) > 0 {
			buf = make([]byte, len(s.tail)+len(p))
			copy(buf, s.tail)
			copy(buf[len(s.tail):], p)
		}
		if privateKey.Match(buf) {
			s.foundKey = true
			s.tail = nil
		} else {
			const keep = 128
			if len(buf) > keep {
				s.tail = append(s.tail[:0], buf[len(buf)-keep:]...)
			} else {
				s.tail = append(s.tail[:0], buf...)
			}
		}
	}
	if s.checkMarkers && !(s.hasOurs && s.hasSep && s.hasTheirs) {
		s.scanMarkers(p)
	}
	return len(p), nil
}

func (s *riskScanner) scanMarkers(p []byte) {
	for _, b := range p {
		if b == '\n' {
			s.checkLine()
			s.linePrefix = s.linePrefix[:0]
			continue
		}
		if len(s.linePrefix) < 9 {
			s.linePrefix = append(s.linePrefix, b)
		}
	}
}

func (s *riskScanner) checkLine() {
	line := string(s.linePrefix)
	line = strings.TrimSuffix(line, "\r")
	switch {
	case strings.HasPrefix(line, "<<<<<<< "):
		s.hasOurs = true
	case line == "=======":
		s.hasSep = true
	case strings.HasPrefix(line, ">>>>>>> "):
		s.hasTheirs = true
	}
}

func (s *riskScanner) hasConflictMarkers() bool {
	if len(s.linePrefix) > 0 {
		s.checkLine()
	}
	return s.hasOurs && s.hasSep && s.hasTheirs
}

func (s *riskScanner) reason() string {
	name := strings.ToLower(s.path[strings.LastIndexByte(s.path, '/')+1:])
	switch {
	case name == ".env" || name == "id_rsa" || strings.HasSuffix(name, ".pem"):
		return "looks like it holds secrets"
	case s.foundKey:
		return "holds a private key"
	case s.size > largeFile:
		return "is larger than 50 MB"
	}
	return ""
}
