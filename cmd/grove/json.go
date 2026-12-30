package main

import (
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/Nishanth1812/grove/internal/object"
	"github.com/Nishanth1812/grove/internal/worktree"
)

// What --json writes. Scripts read it: fields may be added, not renamed or
// removed.

// jsonName is a file's name. One that is not UTF-8 cannot be a JSON string, so
// its bytes come too, in base64.
type jsonName struct {
	Path      string `json:"path"`
	PathBytes []byte `json:"pathBytes,omitempty"`
}

func newJSONName(path string) jsonName {
	if utf8.ValidString(path) {
		return jsonName{Path: path}
	}
	return jsonName{path, []byte(path)}
}

type statusReport struct {
	Branch     string       `json:"branch"`     // "" when HEAD is detached
	Head       string       `json:"head"`       // "" before the first commit
	Merging    string       `json:"merging"`    // what is being merged, or ""
	Unfinished string       `json:"unfinished"` // "merge", "switch", "undo", "redo" or ""
	Files      []statusFile `json:"files"`
	Untracked  []jsonName   `json:"untracked"`
}

// statusFile holds the two letters of "status --short", "" for no change.
type statusFile struct {
	jsonName
	Staged   string `json:"staged"`
	Unstaged string `json:"unstaged"`
}

func (r *statusReport) add(st worktree.Status) {
	letter := func(b byte) string {
		if b == ' ' {
			return ""
		}
		return string(b)
	}
	r.Files, r.Untracked = []statusFile{}, []jsonName{}
	for _, c := range st.Changes {
		r.Files = append(r.Files, statusFile{newJSONName(c.Path), letter(c.Staged), letter(c.Unstaged)})
	}
	for _, path := range st.Untracked {
		r.Untracked = append(r.Untracked, newJSONName(path))
	}
}

type commitReport struct {
	ID      string       `json:"id"`
	Parents []string     `json:"parents"`
	Author  authorReport `json:"author"`
	Message string       `json:"message"`
}

type authorReport struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Date  string `json:"date"` // as 2006-01-02T15:04:05+05:30
}

func newCommitReport(id string, c object.Commit) commitReport {
	when := c.Author.When.Format("2006-01-02T15:04:05-07:00")
	return commitReport{id, append([]string{}, c.Parents...), authorReport{c.Author.Name, c.Author.Email, when}, c.Message}
}

func writeJSON(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	return e.Encode(v)
}
