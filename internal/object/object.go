package object

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
)

// Type identifies a Git-compatible object kind.
type Type string

const (
	TypeBlob   Type = "blob"
	TypeTree   Type = "tree"
	TypeCommit Type = "commit"
)

// Object represents a decoded loose object with its verified SHA-1 ID.
type Object struct {
	ID   string
	Type Type
	Data []byte
}

var (
	ErrInvalidHeader = errors.New("invalid object header")
	ErrSizeMismatch  = errors.New("object size does not match header")
)

func validType(t Type) bool {
	return t == TypeBlob || t == TypeTree || t == TypeCommit
}

func formatHeader(objType Type, size int) []byte {
	buf := make([]byte, 0, len(objType)+24)
	buf = append(buf, objType...)
	buf = append(buf, ' ')
	buf = strconv.AppendInt(buf, int64(size), 10)
	buf = append(buf, 0)
	return buf
}

// Hash computes the 40-character lowercase SHA-1 hex ID of an object
// without copying its payload.
func Hash(objType Type, data []byte) (string, error) {
	if !validType(objType) {
		return "", fmt.Errorf("invalid object type %q", objType)
	}
	h := sha1.New()
	h.Write(formatHeader(objType, len(data)))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Marshal encodes an object into Git's raw format: "<type> <len>\x00<data>".
func Marshal(objType Type, data []byte) ([]byte, error) {
	if !validType(objType) {
		return nil, fmt.Errorf("invalid object type %q", objType)
	}
	header := formatHeader(objType, len(data))
	raw := make([]byte, len(header)+len(data))
	copy(raw, header)
	copy(raw[len(header):], data)
	return raw, nil
}

// Unmarshal parses Git's raw object bytes, validates the header and byte
// length, and computes the object's SHA-1 ID.
func Unmarshal(raw []byte) (Object, error) {
	nul := bytes.IndexByte(raw, 0)
	if nul < 0 {
		return Object{}, fmt.Errorf("%w: missing null separator", ErrInvalidHeader)
	}

	header := raw[:nul]
	body := raw[nul+1:]

	typeBytes, sizeBytes, ok := bytes.Cut(header, []byte{' '})
	if !ok {
		return Object{}, fmt.Errorf("%w: missing space separator", ErrInvalidHeader)
	}

	objType := Type(typeBytes)
	if !validType(objType) {
		return Object{}, fmt.Errorf("%w: unknown type %q", ErrInvalidHeader, string(typeBytes))
	}

	sizeStr := string(sizeBytes)
	size, err := strconv.Atoi(sizeStr)
	if err != nil || size < 0 || strconv.Itoa(size) != sizeStr {
		return Object{}, fmt.Errorf("%w: invalid size %q", ErrInvalidHeader, sizeStr)
	}

	if len(body) != size {
		return Object{}, fmt.Errorf("%w: header says %d bytes, got %d", ErrSizeMismatch, size, len(body))
	}

	sum := sha1.Sum(raw)
	return Object{
		ID:   hex.EncodeToString(sum[:]),
		Type: objType,
		Data: body,
	}, nil
}
