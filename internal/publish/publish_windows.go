//go:build windows

package publish

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func renameNoReplace(source, destination string) error {
	if err := validatePaths(source, destination); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return fmt.Errorf("encode source path: %w", err)
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return fmt.Errorf("encode destination path: %w", err)
	}
	// MoveFileW is atomic on the same volume and fails if the destination exists.
	if err := windows.MoveFile(from, to); err != nil {
		return fmt.Errorf("publish without replacing destination: %w", err)
	}
	return nil
}
