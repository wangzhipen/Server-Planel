//go:build linux

package vmlab

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func validateLinuxDataLayout(root string) error {
	if root == "" {
		return fmt.Errorf("VM_DATA_DIR must be prepared by the VM executor installer")
	}
	check := func(path string, uid, gid uint32, allowed, required os.FileMode, writeAccess bool) error {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("VM data directory is missing or unsafe: %s", filepath.Base(path))
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uid || stat.Gid != gid || info.Mode().Perm()&^allowed.Perm() != 0 || info.Mode().Perm()&required.Perm() != required.Perm() {
			return fmt.Errorf("VM data directory ownership or mode is unsafe: %s", filepath.Base(path))
		}
		if writeAccess && syscall.Access(path, 2) != nil {
			return fmt.Errorf("Panel cannot write VM download staging: %s", filepath.Base(path))
		}
		return nil
	}
	panelGID := uint32(os.Getgid())
	if err := check(root, 0, panelGID, 0751, 0510, false); err != nil {
		return err
	}
	if err := check(filepath.Join(root, "images"), 0, 0, 0755, 0555, false); err != nil {
		return err
	}
	if err := check(filepath.Join(root, "downloads"), 0, panelGID, 0770, 0730, true); err != nil {
		return err
	}
	if err := check(filepath.Join(root, "instances"), 0, 0, 0711, 0711, false); err != nil {
		return err
	}
	for _, name := range []string{"backups", "tmp"} {
		if err := check(filepath.Join(root, name), 0, 0, 0700, 0700, false); err != nil {
			return err
		}
	}
	return nil
}
