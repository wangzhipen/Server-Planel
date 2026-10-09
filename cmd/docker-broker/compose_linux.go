//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/dapenginfo/server-panel-v4/internal/software"
)

// An optional Panel-managed binary is selected before an operation begins.
// Permission or execution failures never trigger a second mutating command.
func managedComposeExecutable() (string, error) {
	_, err := os.Lstat(software.ManagedComposeBinary)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return validateManagedExecutable(software.ManagedComposeBinary)
}

func validateManagedExecutable(binary string) (string, error) {
	for p := binary; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil {
			return "", err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0022 != 0 {
			return "", fmt.Errorf("managed Compose path is not protected")
		}
		if p == binary {
			if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
				return "", fmt.Errorf("managed Compose binary is not executable")
			}
		} else if !info.IsDir() {
			return "", fmt.Errorf("managed Compose ancestor is not a directory")
		}
		if p == "/" {
			break
		}
	}
	return binary, nil
}
