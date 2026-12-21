//go:build darwin

package publish

import (
	"fmt"

	"golang.org/x/sys/unix"
)

func renameNoReplace(source, destination string) error {
	if err := validatePaths(source, destination); err != nil {
		return err
	}
	if err := unix.RenamexNp(source, destination, unix.RENAME_EXCL); err != nil {
		return fmt.Errorf("publish without replacing destination: %w", err)
	}
	return nil
}
