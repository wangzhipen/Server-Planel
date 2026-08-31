//go:build windows

package backupcenter

import (
	"math"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func storageFreeBytes(root string) (int64, bool) {
	var free, total, totalFree uint64
	path, err := windows.UTF16PtrFromString(filepath.Clean(root))
	if err != nil {
		return -1, false
	}
	if err = windows.GetDiskFreeSpaceEx(path, &free, &total, &totalFree); err != nil {
		return -1, false
	}
	if free > math.MaxInt64 {
		return math.MaxInt64, true
	}
	return int64(free), true
}
