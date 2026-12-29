package refs

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Nishanth1812/grove/internal/merge"
	"github.com/Nishanth1812/grove/internal/repo"
)

const (
	mergeFile    = "MERGE_HEAD"      // there while a merge is in progress
	conflictFile = "MERGE_CONFLICTS" // the paths still to be resolved
)

// Merge is a merge in progress.
type Merge struct {
	Theirs  string // the commit being merged in
	Ours    string // where HEAD was when it began
	Name    string // what the user called theirs
	Message string // of the commit that will finish it
}

// ReadMerge returns the merge in progress, and whether there is one.
func ReadMerge(r *repo.Repo) (Merge, bool, error) {
	data, err := readState(r.Path(mergeFile))
	if err != nil || data == "" {
		return Merge{}, false, err
	}
	lines := strings.Split(data, "\n")
	if len(lines) != 4 || !isID(lines[0]) || !isID(lines[1]) {
		return Merge{}, false, fmt.Errorf("%s is damaged; delete it to forget the merge", r.Path(mergeFile))
	}
	return Merge{lines[0], lines[1], lines[2], lines[3]}, true, nil
}

// BeginMerge records that a merge is in progress. The caller holds the
// repository lock.
func BeginMerge(r *repo.Repo, m Merge) error {
	if !isID(m.Theirs) || !isID(m.Ours) || strings.Contains(m.Name+m.Message, "\n") {
		return errors.New("write merge record: not a merge")
	}
	return replace(r, r.Path(mergeFile), strings.Join([]string{m.Theirs, m.Ours, m.Name, m.Message}, "\n"))
}

// EndMerge removes the records of a merge.
func EndMerge(r *repo.Repo) error {
	if err := removeState(r.Path(conflictFile)); err != nil {
		return err
	}
	return removeState(r.Path(mergeFile))
}

// ReadConflicts returns the paths of the merge that are still to be resolved.
// They are only for showing and matching: nothing is written to them.
func ReadConflicts(r *repo.Repo) ([]merge.Conflict, error) {
	data, err := readState(r.Path(conflictFile))
	if err != nil {
		return nil, err
	}
	var out []merge.Conflict
	for _, record := range strings.Split(data, "\x00") {
		if record == "" {
			continue
		}
		code, path, ok := strings.Cut(record, " ")
		if !ok || len(code) != 2 || path == "" {
			return nil, fmt.Errorf("%s is damaged", r.Path(conflictFile))
		}
		out = append(out, merge.Conflict{Path: path, Code: code})
	}
	return out, nil
}

// WriteConflicts records the paths still to be resolved. The caller holds the
// repository lock.
func WriteConflicts(r *repo.Repo, conflicts []merge.Conflict) error {
	if len(conflicts) == 0 {
		return removeState(r.Path(conflictFile))
	}
	var out strings.Builder
	for _, c := range conflicts {
		out.WriteString(c.Code + " " + c.Path + "\x00")
	}
	return replace(r, r.Path(conflictFile), out.String())
}

// readState reads a record kept in the repository folder, or "" if there is
// none. A link there is refused.
func readState(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	var data []byte
	if err == nil {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return strings.TrimSuffix(string(data), "\n"), nil
}

func removeState(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
