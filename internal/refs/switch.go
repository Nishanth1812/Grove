package refs

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Nishanth1812/grove/internal/repo"
)

// switchFile holds the commit a switch is heading for, from before the first
// file changes until HEAD has moved. An undo or redo writes "undo <record>" or
// "redo <record>" there instead, which older versions refuse to act on.
const switchFile = "CHECKOUT"

// Replay reads what PendingSwitch returned as an unfinished undo or redo.
func Replay(pending string) (verb string, record int, ok bool) {
	verb, number, _ := strings.Cut(pending, " ")
	record, err := strconv.Atoi(number)
	ok = (verb == "undo" || verb == "redo") && err == nil && record > 0 && strconv.Itoa(record) == number
	return verb, record, ok
}

// BeginReplay records that an undo or redo of a record is under way. The caller
// holds the repository lock, and ends it with EndSwitch.
func BeginReplay(r *repo.Repo, verb string, record int) error {
	return replace(r, r.Path(switchFile), fmt.Sprintf("%s %d", verb, record))
}

// IsAbort reports whether pending names an interrupted merge abort.
func IsAbort(pending string) bool {
	return pending == "abort"
}

// BeginAbort records that a merge abort is under way. The caller holds the
// repository lock, and ends it with EndSwitch.
func BeginAbort(r *repo.Repo) error {
	return replace(r, r.Path(switchFile), "abort")
}

// PendingSwitch returns the commit an unfinished switch was heading for, what
// Replay reads for an unfinished undo or redo, "abort" for an unfinished merge
// abort, or "".
func PendingSwitch(r *repo.Repo) (string, error) {
	path := r.Path(switchFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	id := strings.TrimRight(string(data), "\r\n")
	if _, _, replay := Replay(id); !replay && !IsAbort(id) && !isID(id) {
		return "", fmt.Errorf("%s is damaged: expected a commit ID", path)
	}
	return id, nil
}

// BeginSwitch records that the folder is about to change towards commit id.
// The caller holds the repository lock.
func BeginSwitch(r *repo.Repo, id string) error {
	return writeRef(r, r.Path(switchFile), id)
}

// EndSwitch removes the record.
func EndSwitch(r *repo.Repo) error {
	if err := os.Remove(r.Path(switchFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
