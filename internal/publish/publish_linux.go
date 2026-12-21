//go:build linux

package publish

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func renameNoReplace(source, destination string) error {
	if err := validatePaths(source, destination); err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE); err != nil {
		return fmt.Errorf("publish without replacing destination: %w", err)
	}
	return nil
}
