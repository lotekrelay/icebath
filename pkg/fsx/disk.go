package fsx

import (
	"errors"
	"os"
	"path/filepath"
)

// Disk returns available user bytes and total volume size of the volume that holds path, or false if unavailable. A path that does
// not exist yet, such as a folder made on first use, is measured at the nearest folder above it that exists, which is where it would
// be made, so a caller learns the room left before anything is written there.
func Disk(path string) (free, total int64, ok bool) {
	at := standing(path)
	if at == "" {
		return 0, 0, false
	}
	return disk(at)
}

// standing returns path when it exists, or the nearest existing ancestor when path does not exist yet, and "" when path is empty or
// inaccessible.
func standing(path string) string {
	if path == "" {
		return ""
	}
	for {
		_, err := os.Stat(path)
		if err == nil {
			return path
		}
		if !errors.Is(err, os.ErrNotExist) {
			return ""
		}
		parent := filepath.Dir(path)
		if parent == path {
			return ""
		}
		path = parent
	}
}
