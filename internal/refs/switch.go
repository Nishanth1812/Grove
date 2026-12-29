package refs

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Nishanth1812/grove/internal/repo"
)

// switchFile holds the commit a switch is heading for, from before the first
// file changes until HEAD has moved.
const switchFile = "CHECKOUT"

// PendingSwitch returns the commit an unfinished switch was heading for, or "".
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
	if !isID(id) {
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
