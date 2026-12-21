//go:build !windows && !linux && !darwin

package publish

import "fmt"

func renameNoReplace(source, destination string) error {
	if err := validatePaths(source, destination); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", ErrUnsupported, destination)
}
