//go:build linux

package vmlab

import (
	"fmt"
	"syscall"
)

func checkImageDownloadSpace(root string, bytesToWrite, reserve uint64) error {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return ErrUnavailable
	}
	free := uint64(stat.Bavail) * uint64(stat.Bsize)
	if bytesToWrite > free || reserve > free-bytesToWrite {
		return fmt.Errorf("%w: insufficient free storage for the image and safety reserve", ErrNoCapacity)
	}
	return nil
}
