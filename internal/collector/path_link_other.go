//go:build !windows

package collector

import "os"

func isDirectoryLink(info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}
