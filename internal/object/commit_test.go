package object_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Nishanth1812/grove/internal/object"
)

func TestTZOffsetFormattingAndParsing(t *testing.T) {
	cases := []struct {
		offset int
		want   string
	}{
		{offset: 0, want: "+0000"},
		{offset: 5*3600 + 30*60, want: "+0530"},
		{offset: -(3*3600 + 30*60), want: "-0330"},
		{offset: -5 * 3600, want: "-0500"},
	}

	for _, tc := range cases {
		if got := object.FormatTZOffset(tc.offset); got != tc.want {
			t.Errorf("FormatTZOffset(%d) = %q, want %q", tc.offset, got, tc.want)
		}
		parsed, err := object.ParseTZOffset(tc.want)
		if err != nil {
			t.Errorf("ParseTZOffset(%q) failed: %v", tc.want, err)
			continue
		}
		if parsed != tc.offset {
			t.Errorf("ParseTZOffset(%q) = %d, want %d", tc.want, parsed, tc.offset)
		}
	}

	for _, bad := range []string{"0530", "+530", "+2500", "+0560", "abcde"} {
		if _, err := object.ParseTZOffset(bad); err == nil {
			t.Errorf("ParseTZOffset(%q) should have failed", bad)
		}
	}
}

func TestCommitEncodeDecodeRoundTrip(t *testing.T) {
	ist := time.FixedZone("", 5*3600+30*60)
	est := time.FixedZone("", -5*3600)

	cases := []struct {
		name   string
		commit object.Commit
	}{
		{
			name: "root commit with half-hour timezone",
			commit: object.Commit{
				Tree: "4b825dc642cb6eb9a060e54bf8d69288fbee4904",
				Author: object.Signature{
					Name:  "Nishanth",
					Email: "nishanth@example.com",
					When:  time.Unix(1700000000, 0).In(ist),
				},
				Committer: object.Signature{
					Name:  "Nishanth",
					Email: "nishanth@example.com",
					When:  time.Unix(1700000000, 0).In(ist),
				},
				Message: "Initial commit\n",
			},
		},
		{
			name: "merge commit with multi-line message",
			commit: object.Commit{
				Tree: "4b825dc642cb6eb9a060e54bf8d69288fbee4904",
				Parents: []string{
					"1111111111111111111111111111111111111111",
					"2222222222222222222222222222222222222222",
				},
				Author: object.Signature{
					Name:  "Alice",
					Email: "alice@example.com",
					When:  time.Unix(1700001234, 0).In(est),
				},
				Committer: object.Signature{
					Name:  "Bob",
					Email: "bob@example.com",
					When:  time.Unix(1700005678, 0).In(ist),
				},
				Message: "Merge feature branch\n\nIncludes body paragraph\nand second line.\n",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := object.EncodeCommit(tc.commit)
			if err != nil {
				t.Fatalf("EncodeCommit failed: %v", err)
			}

			got, err := object.DecodeCommit(raw)
			if err != nil {
				t.Fatalf("DecodeCommit failed: %v", err)
			}

			if got.Tree != tc.commit.Tree {
				t.Errorf("Tree = %q, want %q", got.Tree, tc.commit.Tree)
			}
			if !reflect.DeepEqual(got.Parents, tc.commit.Parents) {
				t.Errorf("Parents = %v, want %v", got.Parents, tc.commit.Parents)
			}
			if got.Message != tc.commit.Message {
				t.Errorf("Message = %q, want %q", got.Message, tc.commit.Message)
			}
			checkSig(t, "Author", got.Author, tc.commit.Author)
			checkSig(t, "Committer", got.Committer, tc.commit.Committer)

			// Re-encoding a decoded commit must produce byte-for-byte identical output.
			raw2, err := object.EncodeCommit(got)
			if err != nil {
				t.Fatalf("re-encode failed: %v", err)
			}
			if string(raw2) != string(raw) {
				t.Fatalf("round-trip bytes differ:\nfirst:\n%s\nsecond:\n%s", raw, raw2)
			}
		})
	}
}

func TestEncodeCommitAppendsTrailingNewline(t *testing.T) {
	when := time.Unix(1700000000, 0).UTC()
	sig := object.Signature{Name: "Test", Email: "test@example.com", When: when}
	raw, err := object.EncodeCommit(object.Commit{
		Tree:      "4b825dc642cb6eb9a060e54bf8d69288fbee4904",
		Author:    sig,
		Committer: sig,
		Message:   "no trailing newline",
	})
	if err != nil {
		t.Fatalf("EncodeCommit failed: %v", err)
	}
	got, err := object.DecodeCommit(raw)
	if err != nil {
		t.Fatalf("DecodeCommit failed: %v", err)
	}
	if got.Message != "no trailing newline\n" {
		t.Fatalf("Message = %q, want trailing newline", got.Message)
	}
}

func TestCommitValidationErrors(t *testing.T) {
	badInputs := []struct {
		name string
		raw  string
	}{
		{name: "missing blank line", raw: "tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\n"},
		{name: "missing tree", raw: "author A <a@b> 1 +0000\ncommitter A <a@b> 1 +0000\n\nhi\n"},
		{name: "missing author", raw: "tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\ncommitter A <a@b> 1 +0000\n\nhi\n"},
		{name: "bad parent id", raw: "tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nparent not-hex\nauthor A <a@b> 1 +0000\ncommitter A <a@b> 1 +0000\n\nhi\n"},
		{name: "bad timezone", raw: "tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a@b> 1 +9999\ncommitter A <a@b> 1 +0000\n\nhi\n"},
	}

	for _, tc := range badInputs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := object.DecodeCommit([]byte(tc.raw)); !errors.Is(err, object.ErrInvalidCommit) {
				t.Fatalf("DecodeCommit error = %v, want ErrInvalidCommit", err)
			}
		})
	}

	t.Run("forbidden characters in author rejected", func(t *testing.T) {
		sig := object.Signature{Name: "Bad\nName", Email: "a@b", When: time.Unix(1, 0).UTC()}
		_, err := object.EncodeCommit(object.Commit{
			Tree:      "4b825dc642cb6eb9a060e54bf8d69288fbee4904",
			Author:    sig,
			Committer: sig,
			Message:   "hi\n",
		})
		if !errors.Is(err, object.ErrInvalidCommit) {
			t.Fatalf("EncodeCommit error = %v, want ErrInvalidCommit", err)
		}
	})
}

func checkSig(t *testing.T, label string, got, want object.Signature) {
	t.Helper()
	if got.Name != want.Name || got.Email != want.Email {
		t.Errorf("%s identity = %q <%s>, want %q <%s>", label, got.Name, got.Email, want.Name, want.Email)
	}
	if got.When.Unix() != want.When.Unix() {
		t.Errorf("%s unix = %d, want %d", label, got.When.Unix(), want.When.Unix())
	}
	_, gotOff := got.When.Zone()
	_, wantOff := want.When.Zone()
	if gotOff != wantOff {
		t.Errorf("%s tz offset = %d, want %d", label, gotOff, wantOff)
	}
}

func TestParseTZOffsetRefusesExtraSigns(t *testing.T) {
	for _, bad := range []string{"+01+5", "++100", "+0-30", "0530"} {
		if _, err := object.ParseTZOffset(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, good := range []string{"+0530", "-0800", "+0000"} {
		if _, err := object.ParseTZOffset(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

func TestEncodeCommitTrimsSignatureWhitespace(t *testing.T) {
	when := time.Unix(1700000000, 0).UTC()
	raw, err := object.EncodeCommit(object.Commit{
		Tree:      "4b825dc642cb6eb9a060e54bf8d69288fbee4904",
		Author:    object.Signature{Name: " Jane ", Email: " jane@example.com ", When: when},
		Committer: object.Signature{Name: " Jane ", Email: " jane@example.com ", When: when},
		Message:   "hi\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := object.DecodeCommit(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Author.Name != "Jane" || got.Author.Email != "jane@example.com" {
		t.Fatalf("got author %+v", got.Author)
	}
}
