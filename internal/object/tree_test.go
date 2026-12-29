package object_test

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/Nishanth1812/grove/internal/object"
)

func TestEmptyTreeHash(t *testing.T) {
	raw, err := object.EncodeTree(nil)
	if err != nil {
		t.Fatalf("EncodeTree(nil) failed: %v", err)
	}
	id, err := object.Hash(object.TypeTree, raw)
	if err != nil {
		t.Fatalf("Hash failed: %v", err)
	}
	const want = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	if id != want {
		t.Fatalf("empty tree ID = %q, want %q", id, want)
	}
}

func TestEncodeDecodeTreeAndGitSortOrder(t *testing.T) {
	blobID := "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
	execID := "ce013625030ba8dba906f756967f9e9ca394464a"
	dirID := "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

	// Pass entries out of order: folder "foo" must sort AFTER file "foo.txt"
	// because Git sorts directories as "foo/" ('.' < '/').
	in := []object.TreeEntry{
		{Mode: object.ModeDir, Name: "foo", ID: dirID},
		{Mode: object.ModeExec, Name: "run.sh", ID: execID},
		{Mode: object.ModeFile, Name: "foo.txt", ID: blobID},
	}

	data, err := object.EncodeTree(in)
	if err != nil {
		t.Fatalf("EncodeTree failed: %v", err)
	}

	// Verify caller slice was not mutated.
	if in[0].Name != "foo" {
		t.Fatalf("EncodeTree mutated input slice order: %+v", in)
	}

	got, err := object.DecodeTree(data)
	if err != nil {
		t.Fatalf("DecodeTree failed: %v", err)
	}

	wantOrder := []object.TreeEntry{
		{Mode: object.ModeFile, Name: "foo.txt", ID: blobID},
		{Mode: object.ModeDir, Name: "foo", ID: dirID},
		{Mode: object.ModeExec, Name: "run.sh", ID: execID},
	}
	if len(got) != len(wantOrder) {
		t.Fatalf("decoded %d entries, want %d", len(got), len(wantOrder))
	}
	for i := range wantOrder {
		if got[i] != wantOrder[i] {
			t.Errorf("entry[%d] = %+v, want %+v", i, got[i], wantOrder[i])
		}
	}
}

func TestDecodeTreeRejectsUnsafeNames(t *testing.T) {
	rawHash, _ := hex.DecodeString("e69de29bb2d1d6434b8b29ae775ad8c2e48c5391")

	badNames := []string{
		"",
		".",
		"..",
		"a/b",
		`a\b`,
		".grove",
		".GROVE",
		".grove.",
		".grove ",
		".git",
		".GiT",
		".git.",
		"GIT~1",
		"grove~1",
		"NUL",
		"nul.txt",
		"CON",
		"COM1",
		"LPT9.log",
		"COM¹",
		"lpt³.txt",
		"...",
	}

	for _, name := range badNames {
		t.Run(name, func(t *testing.T) {
			var payload []byte
			payload = append(payload, "100644 "...)
			payload = append(payload, name...)
			payload = append(payload, 0)
			payload = append(payload, rawHash...)

			_, err := object.DecodeTree(payload)
			if !errors.Is(err, object.ErrUnsafeName) {
				t.Fatalf("DecodeTree(%q) error = %v, want ErrUnsafeName", name, err)
			}
		})
	}
}

func TestTreeValidationErrors(t *testing.T) {
	id := "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"

	t.Run("duplicate name rejected on encode", func(t *testing.T) {
		_, err := object.EncodeTree([]object.TreeEntry{
			{Mode: object.ModeFile, Name: "dup", ID: id},
			{Mode: object.ModeDir, Name: "dup", ID: id},
		})
		if !errors.Is(err, object.ErrInvalidTree) {
			t.Fatalf("expected ErrInvalidTree, got %v", err)
		}
	})

	t.Run("unsupported mode rejected", func(t *testing.T) {
		_, err := object.EncodeTree([]object.TreeEntry{
			{Mode: "120000", Name: "link", ID: id},
		})
		if !errors.Is(err, object.ErrInvalidTree) {
			t.Fatalf("expected ErrInvalidTree, got %v", err)
		}
	})

	t.Run("truncated hash rejected on decode", func(t *testing.T) {
		payload := append([]byte("100644 a.txt\x00"), make([]byte, 10)...)
		_, err := object.DecodeTree(payload)
		if !errors.Is(err, object.ErrInvalidTree) {
			t.Fatalf("expected ErrInvalidTree, got %v", err)
		}
	})
}

func TestValidateEntryNameSeesDisguisedNames(t *testing.T) {
	for _, name := range []string{".g\u200cit", ".gr\u200cove", "\ufeff.git", ".git::$INDEX_ALLOCATION", ".grove:x", "aux .txt", "nul .log", "git~1:$DATA", "git~1::$INDEX_ALLOCATION", "grove~1:x", "aux:$DATA", "CONIN$", "conout$", "g\u200cit~1", "gr\u200cove~1"} {
		if object.ValidateEntryName(name) == nil {
			t.Errorf("%q accepted", name)
		}
	}
	for _, name := range []string{"a.txt", ".gitignore", ".groveignore", "x\u200cy", "auxiliary .txt"} {
		if err := object.ValidateEntryName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}
