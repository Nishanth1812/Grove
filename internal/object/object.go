package object

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Type identifies a Git-compatible object kind.
type Type string

const (
	TypeBlob   Type = "blob"
	TypeTree   Type = "tree"
	TypeCommit Type = "commit"

	minShortIDLen = 4
	fullIDLen     = 40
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
	ErrNotFound      = errors.New("object not found")
	ErrInvalidID     = errors.New("invalid object ID")
	ErrAmbiguousID   = errors.New("ambiguous object ID")
	ErrCorrupt       = errors.New("corrupt object")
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

// Write compresses and atomically stores an object under objectsDir/xx/yyyy...
// If an object with the same ID already exists, Write skips writing it again.
func Write(objectsDir string, objType Type, data []byte) (string, error) {
	id, err := Hash(objType, data)
	if err != nil {
		return "", err
	}

	subDir := filepath.Join(objectsDir, id[:2])
	dst := filepath.Join(subDir, id[2:])
	if _, err := os.Stat(dst); err == nil {
		return id, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("check object %s: %w", id, err)
	}

	if err := os.MkdirAll(subDir, 0o755); err != nil {
		return "", fmt.Errorf("create object dir %s: %w", subDir, err)
	}

	tmp, err := os.CreateTemp(subDir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create temp object file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zlib.NewWriter(tmp)
	if _, err := zw.Write(formatHeader(objType, len(data))); err != nil {
		_ = zw.Close()
		_ = tmp.Close()
		return "", fmt.Errorf("compress header: %w", err)
	}
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		_ = tmp.Close()
		return "", fmt.Errorf("compress payload: %w", err)
	}
	if err := zw.Close(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("finish compression: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temp object: %w", err)
	}

	if err := os.Rename(tmpPath, dst); err != nil {
		if _, statErr := os.Stat(dst); statErr == nil {
			return id, nil
		}
		return "", fmt.Errorf("store object %s: %w", id, err)
	}
	tmpPath = ""
	return id, nil
}

// Resolve expands a full 40-character hex ID or unique short prefix (4+ chars)
// to the matching 40-character lowercase object ID in objectsDir.
func Resolve(objectsDir, id string) (string, error) {
	norm, err := normalizePrefix(id)
	if err != nil {
		return "", err
	}

	subDir := filepath.Join(objectsDir, norm[:2])
	if len(norm) == fullIDLen {
		info, err := os.Stat(filepath.Join(subDir, norm[2:]))
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		if err != nil {
			return "", fmt.Errorf("stat object %s: %w", id, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return norm, nil
	}

	entries, err := os.ReadDir(subDir)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if err != nil {
		return "", fmt.Errorf("read object dir %s: %w", subDir, err)
	}

	restPrefix := norm[2:]
	var match string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if len(name) != fullIDLen-2 || !isLowerHex(name) || !strings.HasPrefix(name, restPrefix) {
			continue
		}
		if match != "" {
			return "", fmt.Errorf("%w: %s", ErrAmbiguousID, id)
		}
		match = norm[:2] + name
	}

	if match == "" {
		return "", fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return match, nil
}

// Read loads an object by full or unique short ID, decompresses it, validates
// its header and length, and verifies its SHA-1 fingerprint.
func Read(objectsDir, id string) (Object, error) {
	fullID, err := Resolve(objectsDir, id)
	if err != nil {
		return Object{}, err
	}

	path := filepath.Join(objectsDir, fullID[:2], fullID[2:])
	f, err := os.Open(path)
	if err != nil {
		return Object{}, fmt.Errorf("open object %s: %w", fullID, err)
	}
	defer f.Close()

	zr, err := zlib.NewReader(f)
	if err != nil {
		return Object{}, fmt.Errorf("%w: decompress %s: %v", ErrCorrupt, fullID, err)
	}
	defer zr.Close()

	raw, err := io.ReadAll(zr)
	if err != nil {
		return Object{}, fmt.Errorf("%w: read %s: %v", ErrCorrupt, fullID, err)
	}

	obj, err := Unmarshal(raw)
	if err != nil {
		return Object{}, fmt.Errorf("%w: %s: %v", ErrCorrupt, fullID, err)
	}
	if obj.ID != fullID {
		return Object{}, fmt.Errorf("%w: hash mismatch for %s (computed %s)", ErrCorrupt, fullID, obj.ID)
	}

	return obj, nil
}

func normalizePrefix(id string) (string, error) {
	if len(id) < minShortIDLen || len(id) > fullIDLen {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	lower := strings.ToLower(id)
	if !isLowerHex(lower) {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	return lower, nil
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
