package worktree

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Nishanth1812/grove/internal/object"
)

// WriteTree walks workTree bottom-up, storing regular files as blobs and
// non-empty subdirectories as trees in objectsDir, and returns the root tree ID.
// It skips .grove, .git, empty folders, and unsupported entries such as symbolic links.
func WriteTree(workTree, objectsDir string, warn io.Writer) (string, error) {
	id, _, err := writeDir(workTree, "", objectsDir, warn)
	return id, err
}

func writeDir(dir, relPrefix, objectsDir string, warn io.Writer) (string, bool, error) {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return "", false, fmt.Errorf("read directory %s: %w", dir, err)
	}

	var entries []object.TreeEntry
	for _, de := range dirEntries {
		name := de.Name()
		// Repository metadata is never tracked, whatever its letter case.
		if strings.EqualFold(name, ".grove") || strings.EqualFold(name, ".git") {
			continue
		}

		relPath := name
		if relPrefix != "" {
			relPath = relPrefix + "/" + name
		}

		typ := de.Type()
		if typ&os.ModeSymlink != 0 {
			if warn != nil {
				fmt.Fprintf(warn, "warning: skipping unsupported symbolic link %s\n", relPath)
			}
			continue
		}

		fullPath := filepath.Join(dir, name)
		if de.IsDir() {
			childID, nonEmpty, err := writeDir(fullPath, relPath, objectsDir, warn)
			if err != nil {
				return "", false, err
			}
			if !nonEmpty {
				continue
			}
			entries = append(entries, object.TreeEntry{
				Mode: object.ModeDir,
				Name: name,
				ID:   childID,
			})
			continue
		}

		if !typ.IsRegular() {
			if warn != nil {
				fmt.Fprintf(warn, "warning: skipping unsupported file %s\n", relPath)
			}
			continue
		}

		info, err := de.Info()
		if err != nil {
			return "", false, fmt.Errorf("stat %s: %w", relPath, err)
		}

		data, err := os.ReadFile(fullPath)
		if err != nil {
			return "", false, fmt.Errorf("read %s: %w", relPath, err)
		}

		blobID, err := object.Write(objectsDir, object.TypeBlob, data)
		if err != nil {
			return "", false, fmt.Errorf("store blob %s: %w", relPath, err)
		}

		entries = append(entries, object.TreeEntry{
			Mode: FileMode(info.Mode()),
			Name: name,
			ID:   blobID,
		})
	}

	if len(entries) == 0 && relPrefix != "" {
		return "", false, nil
	}

	raw, err := object.EncodeTree(entries)
	if err != nil {
		return "", false, err
	}

	treeID, err := object.Write(objectsDir, object.TypeTree, raw)
	if err != nil {
		return "", false, err
	}
	return treeID, len(entries) > 0, nil
}

// FileMode returns the tree mode for a regular file with these permissions.
func FileMode(mode os.FileMode) string {
	if runtime.GOOS != "windows" && mode&0o111 != 0 {
		return object.ModeExec
	}
	return object.ModeFile
}
