package repo

import (
	"errors"
	"os"
	"path/filepath"
)

// WriteFileAtomic replaces path with data through a temporary file in the same
// folder, synced before renaming, so a crash leaves either the old file or the
// new one.
func WriteFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := Rename(tmpPath, path); err != nil {
		return err
	}
	tmpPath = ""
	return nil
}
