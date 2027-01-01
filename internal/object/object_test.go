package object_test

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Nishanth1812/grove/internal/object"
)

func TestHashKnownBlobs(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{
			name: "empty file",
			data: nil,
			want: "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391",
		},
		{
			name: "hello with newline",
			data: []byte("hello\n"),
			want: "ce013625030ba8dba906f756967f9e9ca394464a",
		},
		{
			name: "hello without newline",
			data: []byte("hello"),
			want: "b6fc4c620b67d95f953a5c1c1230aaab5db5a1b0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := object.Hash(object.TypeBlob, tc.data)
			if err != nil {
				t.Fatalf("Hash failed: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Hash = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMarshalUnmarshalRoundTrip(t *testing.T) {
	payloads := [][]byte{
		{},
		[]byte("plain text\nline two\n"),
		[]byte("no trailing newline"),
		{0x00, 0x01, 0x02, 0xff, 0xfe, '\r', '\n', 0x00, 0x7f},
	}

	for _, data := range payloads {
		raw, err := object.Marshal(object.TypeBlob, data)
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}

		obj, err := object.Unmarshal(raw)
		if err != nil {
			t.Fatalf("Unmarshal failed: %v", err)
		}

		wantID, err := object.Hash(object.TypeBlob, data)
		if err != nil {
			t.Fatalf("Hash failed: %v", err)
		}
		if obj.ID != wantID {
			t.Errorf("ID = %q, want %q", obj.ID, wantID)
		}
		if obj.Type != object.TypeBlob {
			t.Errorf("Type = %q, want %q", obj.Type, object.TypeBlob)
		}
		if !bytes.Equal(obj.Data, data) {
			t.Errorf("Data mismatch: got %x, want %x", obj.Data, data)
		}
	}
}

func TestUnmarshalRejectsInvalidData(t *testing.T) {
	cases := []struct {
		name    string
		raw     []byte
		wantErr error
	}{
		{name: "missing null", raw: []byte("blob 5hello"), wantErr: object.ErrInvalidHeader},
		{name: "missing space", raw: []byte("blob5\x00hello"), wantErr: object.ErrInvalidHeader},
		{name: "unknown type", raw: []byte("note 5\x00hello"), wantErr: object.ErrInvalidHeader},
		{name: "negative size", raw: []byte("blob -1\x00"), wantErr: object.ErrInvalidHeader},
		{name: "non-canonical size", raw: []byte("blob 05\x00hello"), wantErr: object.ErrInvalidHeader},
		{name: "size mismatch", raw: []byte("blob 10\x00hello"), wantErr: object.ErrSizeMismatch},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := object.Unmarshal(tc.raw)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Unmarshal error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestHashRejectsInvalidType(t *testing.T) {
	if _, err := object.Hash(object.Type("bogus"), []byte("hi")); err == nil {
		t.Fatal("expected Hash to reject unknown object type")
	}
}

func TestWriteReadAndDeduplication(t *testing.T) {
	objectsDir := t.TempDir()
	payload := []byte{0x00, 'g', 'r', 'o', 'v', 'e', '\r', '\n', 0xff, 0x10}

	id1, err := object.Write(objectsDir, object.TypeBlob, payload)
	if err != nil {
		t.Fatalf("first Write failed: %v", err)
	}
	id2, err := object.Write(objectsDir, object.TypeBlob, payload)
	if err != nil {
		t.Fatalf("second Write failed: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("IDs differ: %q vs %q", id1, id2)
	}

	// Only one loose object file should exist (no leftover temp files).
	entries, err := os.ReadDir(filepath.Join(objectsDir, id1[:2]))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != id1[2:] {
		t.Fatalf("unexpected entries in fanout dir: %v", entries)
	}

	// Read by full ID, short prefix, and uppercase short prefix.
	for _, query := range []string{id1, id1[:7], strings.ToUpper(id1[:7])} {
		obj, err := object.Read(objectsDir, query)
		if err != nil {
			t.Fatalf("Read(%q) failed: %v", query, err)
		}
		if obj.ID != id1 || obj.Type != object.TypeBlob || !bytes.Equal(obj.Data, payload) {
			t.Fatalf("Read(%q) returned unexpected object: %+v", query, obj)
		}
	}
}

func TestReadDetectsCorruption(t *testing.T) {
	t.Run("flipped byte in compressed file", func(t *testing.T) {
		objectsDir := t.TempDir()
		id, err := object.Write(objectsDir, object.TypeBlob, []byte("integrity matters\n"))
		if err != nil {
			t.Fatalf("Write failed: %v", err)
		}

		objPath := filepath.Join(objectsDir, id[:2], id[2:])
		raw, err := os.ReadFile(objPath)
		if err != nil {
			t.Fatalf("read object file: %v", err)
		}
		raw[len(raw)-1] ^= 0xff
		if err := os.WriteFile(objPath, raw, 0o644); err != nil {
			t.Fatalf("overwrite object file: %v", err)
		}

		_, err = object.Read(objectsDir, id)
		if !errors.Is(err, object.ErrCorrupt) {
			t.Fatalf("expected ErrCorrupt, got: %v", err)
		}
	})

	t.Run("valid zlib payload with mismatched hash", func(t *testing.T) {
		objectsDir := t.TempDir()
		id, err := object.Write(objectsDir, object.TypeBlob, []byte("original\n"))
		if err != nil {
			t.Fatalf("Write failed: %v", err)
		}

		// Replace stored file with a validly framed & compressed DIFFERENT blob.
		tamperedRaw, err := object.Marshal(object.TypeBlob, []byte("tampered\n"))
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		_, _ = zw.Write(tamperedRaw)
		_ = zw.Close()

		objPath := filepath.Join(objectsDir, id[:2], id[2:])
		if err := os.WriteFile(objPath, buf.Bytes(), 0o644); err != nil {
			t.Fatalf("overwrite object file: %v", err)
		}

		_, err = object.Read(objectsDir, id)
		if !errors.Is(err, object.ErrCorrupt) {
			t.Fatalf("expected ErrCorrupt on hash mismatch, got: %v", err)
		}
	})
}

func TestResolveErrors(t *testing.T) {
	objectsDir := t.TempDir()

	// Create two objects sharing the same 4-char prefix to test ambiguity.
	subDir := filepath.Join(objectsDir, "ab")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	idA := "abcd000000000000000000000000000000000001"
	idB := "abcd000000000000000000000000000000000002"
	for _, id := range []string{idA, idB} {
		if err := os.WriteFile(filepath.Join(subDir, id[2:]), nil, 0o644); err != nil {
			t.Fatalf("write stub object: %v", err)
		}
	}

	cases := []struct {
		name    string
		id      string
		wantErr error
	}{
		{name: "too short", id: "abc", wantErr: object.ErrInvalidID},
		{name: "too long", id: idA + "0", wantErr: object.ErrInvalidID},
		{name: "non-hex", id: "zzzz", wantErr: object.ErrInvalidID},
		{name: "missing full", id: "1234567890abcdef1234567890abcdef12345678", wantErr: object.ErrNotFound},
		{name: "missing short", id: "9999", wantErr: object.ErrNotFound},
		{name: "ambiguous prefix", id: "abcd", wantErr: object.ErrAmbiguousID},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := object.Resolve(objectsDir, tc.id)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Resolve(%q) error = %v, want %v", tc.id, err, tc.wantErr)
			}
		})
	}
}

func TestReadStopsAtTheStatedSize(t *testing.T) {
	dir := t.TempDir()
	id := strings.Repeat("ab", 20)
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write([]byte("blob 1\x00"))
	zeros := make([]byte, 1<<20)
	for range 64 {
		zw.Write(zeros)
	}
	zw.Close()
	os.MkdirAll(filepath.Join(dir, id[:2]), 0o755)
	os.WriteFile(filepath.Join(dir, id[:2], id[2:]), buf.Bytes(), 0o644)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := object.Read(dir, id); err == nil {
		t.Fatal("expected an error")
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
		t.Fatalf("allocated %d MB for a 1 byte blob", n>>20)
	}
}

func TestWriteChecksWhatIsAlreadyThere(t *testing.T) {
	dir := t.TempDir()
	id, _ := object.Hash(object.TypeBlob, []byte("z"))
	path := filepath.Join(dir, id[:2], id[2:])
	os.MkdirAll(path, 0o755)
	if _, err := object.Write(dir, object.TypeBlob, []byte("z")); err == nil {
		t.Error("a folder was accepted as the object")
	}
	os.Remove(path)
	os.WriteFile(path, nil, 0o644)
	if _, err := object.Write(dir, object.TypeBlob, []byte("z")); err != nil {
		t.Fatal(err)
	}
	if _, err := object.Read(dir, id); err != nil {
		t.Errorf("empty object was not repaired: %v", err)
	}
}

func TestWriteWaitsToReplaceAnEmptyObject(t *testing.T) {
	dir := t.TempDir()
	id, err := object.Hash(object.TypeBlob, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id[:2], id[2:])
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	time.AfterFunc(200*time.Millisecond, func() { f.Close() })
	if _, err := object.Write(dir, object.TypeBlob, []byte("hello")); err != nil {
		t.Fatal(err)
	}
}

func TestStatChecksALargeObjectWithoutHoldingIt(t *testing.T) {
	dir := t.TempDir()
	id, err := object.Write(dir, object.TypeBlob, make([]byte, 64<<20))
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	typ, size, err := object.Stat(dir, id)
	runtime.ReadMemStats(&after)
	if err != nil || typ != object.TypeBlob || size != 64<<20 {
		t.Fatalf("Stat = %s %d %v", typ, size, err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
		t.Fatalf("allocated %d MB", n>>20)
	}
}

// The zlib state is kept from one object to the next, so nothing of one, or of
// its failure, may reach another, however many are read and written at once.
func TestObjectsAfterDamagedOnes(t *testing.T) {
	dir := t.TempDir()
	deflate := func(data []byte) []byte {
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		zw.Write(data)
		zw.Close()
		return buf.Bytes()
	}
	whole := deflate(append([]byte("blob 100000\x00"), bytes.Repeat([]byte("grove "), 100000)...))
	damaged := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)}
	for i, stored := range [][]byte{[]byte("not zlib"), whole[:len(whole)/2], deflate(bytes.Repeat([]byte("x"), 9000)), whole} {
		os.MkdirAll(filepath.Join(dir, damaged[i][:2]), 0o755)
		if err := os.WriteFile(filepath.Join(dir, damaged[i][:2], damaged[i][2:]), stored, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for n := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 40 {
				if _, err := object.Read(dir, damaged[(n+i)%len(damaged)]); !errors.Is(err, object.ErrCorrupt) {
					t.Errorf("damaged object: %v", err)
				}
				// Short and long, random enough not to compress away.
				data := []byte(strings.Repeat(fmt.Sprintf("%d %d;", n, i), 1+(n*i)%5000))
				id, err := object.Write(dir, object.TypeBlob, data)
				if err != nil {
					t.Error(err)
					return
				}
				got, err := object.Read(dir, id)
				if err != nil || !bytes.Equal(got.Data, data) {
					t.Errorf("read back %d bytes: %v", len(data), err)
				}
				if typ, size, err := object.Stat(dir, id); err != nil || typ != object.TypeBlob || size != len(data) {
					t.Errorf("stat: %v %d %v", typ, size, err)
				}
				stored, err := os.ReadFile(filepath.Join(dir, id[:2], id[2:]))
				if raw, _ := object.Marshal(object.TypeBlob, data); err != nil || !bytes.Equal(stored, deflate(raw)) {
					t.Errorf("stored bytes differ from a fresh compression: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestWriteRepairsCorruptExistingObject(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("important resolution\n")
	id, err := object.Write(dir, object.TypeBlob, payload)
	if err != nil {
		t.Fatal(err)
	}
	objPath := filepath.Join(dir, id[:2], id[2:])
	// Truncate the stored object to simulate disk corruption.
	raw, err := os.ReadFile(objPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(objPath, raw[:6], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := object.Read(dir, id); !errors.Is(err, object.ErrCorrupt) {
		t.Fatalf("expected corrupt before repair, got %v", err)
	}
	if gotID, err := object.Write(dir, object.TypeBlob, payload); err != nil || gotID != id {
		t.Fatalf("Write repair failed: id=%q err=%v", gotID, err)
	}
	obj, err := object.Read(dir, id)
	if err != nil || !bytes.Equal(obj.Data, payload) {
		t.Fatalf("after repair: obj=%+v err=%v", obj, err)
	}
}

func TestStreamingWriteFileAndCopyBlobBoundedMemory(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(t.TempDir(), "big.bin")
	// 16 MiB compressible payload.
	if err := os.WriteFile(src, make([]byte, 16<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	id, size, err := object.WriteFile(dir, src)
	if err != nil || size != 16<<20 {
		t.Fatalf("WriteFile: id=%q size=%d err=%v", id, size, err)
	}
	hashID, hashSize, err := object.HashFile(src)
	if err != nil || hashID != id || hashSize != size {
		t.Fatalf("HashFile: id=%q size=%d err=%v", hashID, hashSize, err)
	}
	dst := filepath.Join(t.TempDir(), "out.bin")
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	err = object.CopyBlob(dir, id, f)
	closeErr := f.Close()
	runtime.ReadMemStats(&after)
	if err != nil || closeErr != nil {
		t.Fatalf("CopyBlob: err=%v close=%v", err, closeErr)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 8<<20 {
		t.Fatalf("streaming allocated %d MB for 16 MB blob", n>>20)
	}
}

func TestConcurrentSameContentWriteLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(t.TempDir(), "same.txt")
	payload := []byte("identical content across workers\n")
	if err := os.WriteFile(src, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var id string
	var mu sync.Mutex
	for i := range 16 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			var got string
			var err error
			if n%2 == 0 {
				got, _, err = object.WriteFile(dir, src)
			} else {
				got, err = object.Write(dir, object.TypeBlob, payload)
			}
			if err != nil {
				t.Errorf("worker %d: %v", n, err)
				return
			}
			mu.Lock()
			id = got
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if id == "" {
		t.Fatal("no object written")
	}
	for _, checkDir := range []string{dir, filepath.Join(dir, id[:2])} {
		entries, err := os.ReadDir(checkDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".tmp-") {
				t.Errorf("leaked temp file in %s: %s", checkDir, e.Name())
			}
		}
	}
}

func TestReadPreallocAvoidsDoublingAtOneMiB(t *testing.T) {
	dir := t.TempDir()
	payload := bytes.Repeat([]byte("a"), 1<<20)
	id, err := object.Write(dir, object.TypeBlob, payload)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := object.Read(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if cap(obj.Data) > (1<<20)+1024 {
		t.Fatalf("buffer doubled unnecessarily: len=%d cap=%d", len(obj.Data), cap(obj.Data))
	}
}
