package object

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Nishanth1812/grove/internal/repo"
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

func formatHeader(objType Type, size int64) []byte {
	buf := make([]byte, 0, len(objType)+24)
	buf = append(buf, objType...)
	buf = append(buf, ' ')
	buf = strconv.AppendInt(buf, size, 10)
	buf = append(buf, 0)
	return buf
}

var copyBufs = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

// Hash computes the 40-character lowercase SHA-1 hex ID of an object
// without copying its payload.
func Hash(objType Type, data []byte) (string, error) {
	if !validType(objType) {
		return "", fmt.Errorf("invalid object type %q", objType)
	}
	h := sha1.New()
	h.Write(formatHeader(objType, int64(len(data))))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashReader computes the SHA-1 hex ID of an object by streaming size bytes
// from r without holding the payload in memory.
func HashReader(objType Type, size int64, r io.Reader) (string, error) {
	if !validType(objType) {
		return "", fmt.Errorf("invalid object type %q", objType)
	}
	if size < 0 {
		return "", fmt.Errorf("%w: negative size %d", ErrInvalidHeader, size)
	}
	h := sha1.New()
	h.Write(formatHeader(objType, size))
	bp := copyBufs.Get().(*[]byte)
	defer copyBufs.Put(bp)
	n, err := io.CopyBuffer(h, io.LimitReader(r, size+1), *bp)
	if err != nil {
		return "", err
	}
	if n != size {
		return "", fmt.Errorf("%w: expected %d bytes, got %d", ErrSizeMismatch, size, n)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashFile computes the blob SHA-1 hex ID and byte size of the file at path by
// streaming it in bounded memory. Non-regular files (such as pipes or FIFOs)
// are buffered because their size is not known upfront.
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		data, err := io.ReadAll(f)
		if err != nil {
			return "", 0, err
		}
		id, err := Hash(TypeBlob, data)
		return id, int64(len(data)), err
	}
	id, err := HashReader(TypeBlob, info.Size(), f)
	if err != nil {
		return "", 0, err
	}
	return id, info.Size(), nil
}

// Marshal encodes an object into Git's raw format: "<type> <len>\x00<data>".
func Marshal(objType Type, data []byte) ([]byte, error) {
	if !validType(objType) {
		return nil, fmt.Errorf("invalid object type %q", objType)
	}
	header := formatHeader(objType, int64(len(data)))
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

	body := raw[nul+1:]
	objType, size, err := parseHeader(raw[:nul])
	if err != nil {
		return Object{}, err
	}

	if int64(len(body)) != size {
		return Object{}, fmt.Errorf("%w: header says %d bytes, got %d", ErrSizeMismatch, size, len(body))
	}

	sum := sha1.Sum(raw)
	return Object{
		ID:   hex.EncodeToString(sum[:]),
		Type: objType,
		Data: body,
	}, nil
}

// parseHeader reads "<type> <size>", the part before the first null byte.
func parseHeader(header []byte) (Type, int64, error) {
	typeBytes, sizeBytes, ok := bytes.Cut(header, []byte{' '})
	if !ok {
		return "", 0, fmt.Errorf("%w: missing space separator", ErrInvalidHeader)
	}
	objType := Type(typeBytes)
	if !validType(objType) {
		return "", 0, fmt.Errorf("%w: unknown type %q", ErrInvalidHeader, string(typeBytes))
	}
	sizeStr := string(sizeBytes)
	size, err := strconv.ParseInt(sizeStr, 10, 64)
	if err != nil || size < 0 || strconv.FormatInt(size, 10) != sizeStr {
		return "", 0, fmt.Errorf("%w: invalid size %q", ErrInvalidHeader, sizeStr)
	}
	return objType, size, nil
}

// realDir reports an error if dir exists but is a link or not a folder.
func realDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a folder", ErrCorrupt, dir)
	}
	return nil
}

// Unwritten reports whether nothing is stored under the full ID id, or only the
// empty file a crash can leave, so that Write would store it.
func Unwritten(objectsDir, id string) bool {
	info, err := os.Lstat(filepath.Join(objectsDir, id[:2], id[2:]))
	return errors.Is(err, os.ErrNotExist) || err == nil && info.Mode().IsRegular() && info.Size() == 0
}

// Setting up a compressor costs far more than most objects, so they are kept.
// Reset clears all of one, an earlier error included.
var compressors = sync.Pool{New: func() any { return zlib.NewWriter(io.Discard) }}

// writeLocks serializes concurrent writes to the same object ID within a
// process (for example, `grove add .` hashing many identical files in parallel),
// preventing Windows sharing violations between concurrent renames and reads.
var writeLocks [64]sync.Mutex

func lockObjectID(id string) func() {
	var h byte
	for i := 0; i < len(id); i++ {
		h = h*31 + id[i]
	}
	mu := &writeLocks[h&63]
	mu.Lock()
	return mu.Unlock
}

// openObjectFile opens an object file for reading, briefly retrying Windows
// sharing violations caused by concurrent renames or antivirus scanners.
func openObjectFile(path string) (*os.File, error) {
	const sharingViolation = syscall.Errno(32)
	for wait := time.Millisecond; ; wait *= 2 {
		f, err := os.Open(path)
		if err == nil || runtime.GOOS != "windows" || !errors.Is(err, sharingViolation) || wait > time.Second {
			return f, err
		}
		time.Sleep(wait)
	}
}

// existingValid reports whether dst already holds an intact object matching
// id, objType and size. A missing, empty or corrupt file returns false so the
// caller writes a fresh, verified copy.
func existingValid(objectsDir, id string, objType Type, size int64) (bool, error) {
	dst := filepath.Join(objectsDir, id[:2], id[2:])
	info, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check object %s: %w", id, err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%w: %s is not a regular file", ErrCorrupt, dst)
	}
	if info.Size() == 0 {
		return false, nil
	}
	typ, gotSize, err := stat64(objectsDir, id)
	if err == nil && typ == objType && gotSize == size {
		return true, nil
	}
	if err == nil || errors.Is(err, ErrCorrupt) {
		return false, nil
	}
	return false, err
}

func placeObject(objectsDir, id string, objType Type, size int64, tmpPath, dst string) error {
	if err := os.Rename(tmpPath, dst); err != nil {
		if valid, vErr := existingValid(objectsDir, id, objType, size); vErr == nil && valid {
			_ = os.Remove(tmpPath)
			return nil
		}
		// Windows refuses to replace a read-only file, such as a damaged object.
		if runtime.GOOS == "windows" {
			if info, statErr := os.Lstat(dst); statErr == nil && info.Mode().IsRegular() && info.Mode()&0o200 == 0 {
				_ = os.Chmod(dst, 0o666)
			}
		}
		if err := repo.Rename(tmpPath, dst); err != nil {
			return fmt.Errorf("store object %s: %w", id, err)
		}
	}
	return nil
}

// Write compresses and atomically stores an object under objectsDir/xx/yyyy...
// If an intact object with the same ID already exists, Write skips rewriting it.
// If the existing file is empty or corrupt, Write replaces it atomically.
func Write(objectsDir string, objType Type, data []byte) (string, error) {
	id, err := Hash(objType, data)
	if err != nil {
		return "", err
	}

	subDir := filepath.Join(objectsDir, id[:2])
	dst := filepath.Join(subDir, id[2:])
	unlock := lockObjectID(id)
	defer unlock()
	if err := realDir(subDir); err != nil {
		return "", fmt.Errorf("store object %s: %w", id, err)
	}
	if valid, err := existingValid(objectsDir, id, objType, int64(len(data))); err != nil {
		return "", err
	} else if valid {
		return id, nil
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

	zw := compressors.Get().(*zlib.Writer)
	defer compressors.Put(zw)
	zw.Reset(tmp)
	if _, err := zw.Write(formatHeader(objType, int64(len(data)))); err != nil {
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
	// Flushed before anything can name it, so a power cut cannot leave a ref that
	// points at an empty object.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("flush object %s: %w", id, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temp object: %w", err)
	}

	if err := placeObject(objectsDir, id, objType, int64(len(data)), tmpPath, dst); err != nil {
		return "", err
	}
	tmpPath = ""
	return id, nil
}

// WriteFile streams a file from disk into the object store as a blob in bounded
// memory, returning its ID and byte size.
func WriteFile(objectsDir, path string) (string, int64, error) {
	return WriteBlob(objectsDir, path, nil)
}

// WriteBlob streams a file from disk into the object store as a blob in bounded
// memory. If tee is non-nil, every read chunk of file content is also written
// to tee in the same pass. Regular files are hashed first so already-stored
// blobs avoid creating, compressing, and fsyncing a temporary file.
func WriteBlob(objectsDir, path string, tee io.Writer) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		data, err := io.ReadAll(f)
		if err != nil {
			return "", 0, err
		}
		if tee != nil {
			if _, err := tee.Write(data); err != nil {
				return "", 0, err
			}
		}
		id, err := Write(objectsDir, TypeBlob, data)
		return id, int64(len(data)), err
	}

	size := info.Size()
	hdr := formatHeader(TypeBlob, size)
	h := sha1.New()
	h.Write(hdr)
	var hashDst io.Writer = h
	if tee != nil {
		hashDst = io.MultiWriter(h, tee)
	}
	bp := copyBufs.Get().(*[]byte)
	n, err := io.CopyBuffer(hashDst, io.LimitReader(f, size+1), *bp)
	copyBufs.Put(bp)
	if err != nil {
		return "", 0, err
	}
	if n != size {
		return "", 0, fmt.Errorf("file %s changed while reading", path)
	}

	id := hex.EncodeToString(h.Sum(nil))
	subDir := filepath.Join(objectsDir, id[:2])
	dstPath := filepath.Join(subDir, id[2:])
	unlock := lockObjectID(id)
	defer unlock()
	if err := realDir(subDir); err != nil {
		return "", 0, fmt.Errorf("store object %s: %w", id, err)
	}
	if valid, err := existingValid(objectsDir, id, TypeBlob, size); err != nil {
		return "", 0, err
	} else if valid {
		return id, size, nil
	}

	// Object is missing or corrupt: rewind and compress into subDir.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("create object dir %s: %w", subDir, err)
	}
	tmp, err := os.CreateTemp(subDir, ".tmp-*")
	if err != nil {
		return "", 0, fmt.Errorf("create temp object file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	zw := compressors.Get().(*zlib.Writer)
	defer compressors.Put(zw)
	zw.Reset(tmp)

	h2 := sha1.New()
	h2.Write(hdr)
	if _, err := zw.Write(hdr); err != nil {
		_ = zw.Close()
		_ = tmp.Close()
		return "", 0, fmt.Errorf("compress header: %w", err)
	}
	bp = copyBufs.Get().(*[]byte)
	n2, err := io.CopyBuffer(io.MultiWriter(h2, zw), io.LimitReader(f, size+1), *bp)
	copyBufs.Put(bp)
	if err != nil {
		_ = zw.Close()
		_ = tmp.Close()
		return "", 0, err
	}
	if n2 != size || hex.EncodeToString(h2.Sum(nil)) != id {
		_ = zw.Close()
		_ = tmp.Close()
		return "", 0, fmt.Errorf("file %s changed while reading", path)
	}
	if err := zw.Close(); err != nil {
		_ = tmp.Close()
		return "", 0, fmt.Errorf("finish compression: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", 0, fmt.Errorf("flush object: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", 0, fmt.Errorf("close temp object: %w", err)
	}

	if err := placeObject(objectsDir, id, TypeBlob, size, tmpPath, dstPath); err != nil {
		return "", 0, err
	}
	tmpPath = ""
	return id, size, nil
}

// Resolve expands a full 40-character hex ID or unique short prefix (4+ chars)
// to the matching 40-character lowercase object ID in objectsDir.
func Resolve(objectsDir, id string) (string, error) {
	norm, err := normalizePrefix(id)
	if err != nil {
		return "", err
	}

	subDir := filepath.Join(objectsDir, norm[:2])
	if err := realDir(subDir); err != nil {
		return "", fmt.Errorf("find object %s: %w", id, err)
	}
	if len(norm) == fullIDLen {
		info, err := os.Lstat(filepath.Join(subDir, norm[2:]))
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		if err != nil {
			return "", fmt.Errorf("stat object %s: %w", id, err)
		}
		if !info.Mode().IsRegular() {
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
		if !e.Type().IsRegular() {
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

// decompressor is what reading one compressed object takes. Setting it up costs
// much for a small object, so it is kept for the next.
type decompressor struct {
	file *bufio.Reader // over the object file
	zip  io.ReadCloser
	out  *bufio.Reader // over zip
}

var decompressors sync.Pool

// newDecompressor gives one that is reading f, to be put back once nothing reads
// from it. One that cannot start on f is dropped.
func newDecompressor(f io.Reader) (*decompressor, error) {
	d, ok := decompressors.Get().(*decompressor)
	if !ok {
		d = &decompressor{file: bufio.NewReader(f)}
		zr, err := zlib.NewReader(d.file)
		if err != nil {
			return nil, err
		}
		d.zip, d.out = zr, bufio.NewReader(zr)
		return d, nil
	}
	// Reset clears all that was left of the last object, an error included.
	d.file.Reset(f)
	if err := d.zip.(zlib.Resetter).Reset(d.file, nil); err != nil {
		return nil, err
	}
	d.out.Reset(d.zip)
	return d, nil
}

// stream is an object being decompressed, positioned after its header.
type stream struct {
	id    string
	typ   Type
	size  int64
	body  io.Reader // at most size+1 bytes, so a lying header cannot run away
	close func()
}

func open(objectsDir, id string) (stream, error) {
	// A full ID needs no lookup first: opening it says whether it is there.
	fullID, err := normalizePrefix(id)
	if err != nil {
		return stream{}, err
	}
	if len(fullID) != fullIDLen {
		if fullID, err = Resolve(objectsDir, id); err != nil {
			return stream{}, err
		}
	}

	// No link checks on reading: whatever is opened must still hash to fullID.
	f, err := openObjectFile(filepath.Join(objectsDir, fullID[:2], fullID[2:]))
	if errors.Is(err, os.ErrNotExist) {
		return stream{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if err != nil {
		return stream{}, fmt.Errorf("open object %s: %w", fullID, err)
	}
	// Asking the open file is cheap; asking by name is a second lookup.
	if info, err := f.Stat(); err != nil || info.IsDir() {
		f.Close()
		return stream{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	d, err := newDecompressor(f)
	if err != nil {
		f.Close()
		return stream{}, fmt.Errorf("%w: decompress %s: %v", ErrCorrupt, fullID, err)
	}
	done := func() { f.Close(); decompressors.Put(d) } // to be called once

	header, err := d.out.ReadSlice(0)
	if err != nil {
		done()
		return stream{}, fmt.Errorf("%w: %s: no header: %v", ErrCorrupt, fullID, err)
	}
	typ, size, err := parseHeader(header[:len(header)-1])
	if err != nil {
		done()
		return stream{}, fmt.Errorf("%w: %s: %v", ErrCorrupt, fullID, err)
	}
	// size+1 wraps round for the largest int64; no real object is that big.
	return stream{fullID, typ, size, io.LimitReader(d.out, size+1), done}, nil
}

// verify compares what was read against the header and the object's name.
func (s stream) verify(n int64, sum []byte) error {
	if n != s.size {
		return fmt.Errorf("%w: %s: %v", ErrCorrupt, s.id, ErrSizeMismatch)
	}
	if got := hex.EncodeToString(sum); got != s.id {
		return fmt.Errorf("%w: hash mismatch for %s (computed %s)", ErrCorrupt, s.id, got)
	}
	return nil
}

// Read loads an object by full or unique short ID, decompresses it, validates
// its header and length, and verifies its SHA-1 fingerprint.
func Read(objectsDir, id string) (Object, error) {
	s, err := open(objectsDir, id)
	if err != nil {
		return Object{}, err
	}
	defer s.close()

	capHint := min(s.size, 1<<20)
	buf := bytes.NewBuffer(make([]byte, 0, capHint+bytes.MinRead))
	bp := copyBufs.Get().(*[]byte)
	_, err = io.CopyBuffer(buf, s.body, *bp)
	copyBufs.Put(bp)
	if err != nil {
		return Object{}, fmt.Errorf("%w: read %s: %v", ErrCorrupt, s.id, err)
	}
	data := buf.Bytes()
	h := sha1.New()
	h.Write(formatHeader(s.typ, s.size))
	h.Write(data)
	if err := s.verify(int64(len(data)), h.Sum(nil)); err != nil {
		return Object{}, err
	}
	return Object{ID: s.id, Type: s.typ, Data: data}, nil
}

// CopyBlob streams a blob object directly to dst in bounded memory, verifying
// its type, length, and SHA-1 hash before returning nil.
func CopyBlob(objectsDir, id string, dst io.Writer) error {
	s, err := open(objectsDir, id)
	if err != nil {
		return err
	}
	defer s.close()
	if s.typ != TypeBlob {
		return fmt.Errorf("object %s is a %s, not a blob", s.id, s.typ)
	}
	h := sha1.New()
	h.Write(formatHeader(s.typ, s.size))
	bp := copyBufs.Get().(*[]byte)
	n, err := io.CopyBuffer(io.MultiWriter(dst, h), s.body, *bp)
	copyBufs.Put(bp)
	if err != nil {
		return fmt.Errorf("%w: read %s: %v", ErrCorrupt, s.id, err)
	}
	return s.verify(n, h.Sum(nil))
}

func stat64(objectsDir, id string) (Type, int64, error) {
	s, err := open(objectsDir, id)
	if err != nil {
		return "", 0, err
	}
	defer s.close()

	h := sha1.New()
	h.Write(formatHeader(s.typ, s.size))
	bp := copyBufs.Get().(*[]byte)
	n, err := io.CopyBuffer(h, s.body, *bp)
	copyBufs.Put(bp)
	if err != nil {
		return "", 0, fmt.Errorf("%w: read %s: %v", ErrCorrupt, s.id, err)
	}
	if err := s.verify(n, h.Sum(nil)); err != nil {
		return "", 0, err
	}
	return s.typ, s.size, nil
}

// Stat verifies an object like Read, without holding its contents in memory,
// and returns its type and size.
func Stat(objectsDir, id string) (Type, int, error) {
	typ, size, err := stat64(objectsDir, id)
	return typ, int(size), err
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
