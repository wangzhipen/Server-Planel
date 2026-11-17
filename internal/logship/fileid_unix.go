//go:build !windows

package logship

import (
	"os"
	"strconv"
	"syscall"
)

// fileID is the device and inode, which change when a log is rotated.
func fileID(info os.FileInfo) string {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return strconv.FormatUint(uint64(stat.Dev), 10) + ":" + strconv.FormatUint(uint64(stat.Ino), 10)
	}
	return ""
}
