//go:build windows

package collector

import (
	"os"
	"syscall"
)

// isDirectoryLink rejects both symbolic links and Windows junctions/mount points.
func isDirectoryLink(info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&0x400 != 0 // FILE_ATTRIBUTE_REPARSE_POINT
}
