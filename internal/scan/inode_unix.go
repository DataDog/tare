//go:build unix

package scan

import (
	"os"
	"syscall"
)

// inodeOf returns the file's inode, or false if it is unavailable. Zero means
// unknown, so callers never treat unrelated files as duplicates.
func inodeOf(info os.FileInfo) (uint64, bool) {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Ino != 0 {
		return stat.Ino, true
	}
	return 0, false
}
