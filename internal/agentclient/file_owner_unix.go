//go:build linux || darwin || freebsd

package agentclient

import (
	"errors"
	"os"
	"syscall"
)

func preserveFileOwner(file *os.File, original os.FileInfo) error {
	owner, ok := original.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("file ownership is unavailable")
	}
	current, err := file.Stat()
	if err != nil {
		return err
	}
	actual, ok := current.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("file ownership is unavailable")
	}
	if actual.Uid == owner.Uid && actual.Gid == owner.Gid {
		return nil
	}
	// A non-privileged connection that cannot preserve ownership must fail,
	// not change the selected file's owner via a directory-level replacement.
	return file.Chown(int(owner.Uid), int(owner.Gid))
}
