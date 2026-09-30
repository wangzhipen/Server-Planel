//go:build linux

package software

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func protectedBrokerFile(file string) error {
	for current := file; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("%w: release component unavailable", ErrUnavailable)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o022 != 0 || (current == file && !info.Mode().IsRegular()) {
			return fmt.Errorf("%w: broker release path is not protected", ErrArtifactPathInvalid)
		}
		if current == "/" {
			return nil
		}
	}
}
