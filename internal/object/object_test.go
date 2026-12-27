package object_test

import (
	"bytes"
	"errors"
	"testing"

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
