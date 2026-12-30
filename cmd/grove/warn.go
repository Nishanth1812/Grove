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
	name := strings.ToLower(path[strings.LastIndexByte(path, '/')+1:])
	switch {
	case name == ".env" || name == "id_rsa" || strings.HasSuffix(name, ".pem"):
		return "looks like it holds secrets"
	case privateKey.Match(data):
		return "holds a private key"
	case len(data) > largeFile:
		return "is larger than 50 MB"
	}
	return ""
}
