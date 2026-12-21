// Package publish provides atomic, no-replace publication for files and directories.
package publish

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var ErrUnsupported = errors.New("atomic no-replace publication is not supported on this platform")

// File atomically moves a fully written temporary file to destination.
// The destination must not already exist. Source and destination must be on
// the same filesystem.
func File(source, destination string) error {
	return renameNoReplace(source, destination)
}

// Directory atomically moves a completed staging directory to destination.
// The destination must not already exist. Source and destination must be on
// the same filesystem.
func Directory(source, destination string) error {
	return renameNoReplace(source, destination)
}

func validatePaths(source, destination string) error {
	source = strings.TrimSpace(source)
	destination = strings.TrimSpace(destination)
	if source == "" || destination == "" {
		return errors.New("source and destination paths must not be empty")
	}
	sourceAbs, err := filepath.Abs(source)
	if err != nil {
		return fmt.Errorf("resolve source path: %w", err)
	}
	destinationAbs, err := filepath.Abs(destination)
	if err != nil {
		return fmt.Errorf("resolve destination path: %w", err)
	}
	if filepath.Clean(sourceAbs) == filepath.Clean(destinationAbs) {
		return errors.New("source and destination paths must differ")
	}
	if _, err := os.Lstat(sourceAbs); err != nil {
		return fmt.Errorf("inspect source path: %w", err)
	}
	return nil
}
