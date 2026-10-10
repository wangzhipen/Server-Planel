//go:build windows

package api

import "golang.org/x/sys/windows"

func downloadSpaceAvailable(root string) bool {
	value, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return false
	}
	var free, total, totalFree uint64
	return windows.GetDiskFreeSpaceEx(value, &free, &total, &totalFree) == nil && free >= 640<<20
}
