//go:build linux || darwin || freebsd

package agentclient

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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

// adoptParent gives a newly created entry its directory's owner and group and
// conventional modes (0644 files, 0755 directories). The root broker uses it
// so uploads into a web root are readable by the web server, instead of the
// private 0600/0700 modes a non-root Agent keeps for its own files.
func adoptParent(path string, directory bool) error {
	parent, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return err
	}
	owner, ok := parent.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("file ownership is unavailable")
	}
	mode := os.FileMode(0o644)
	if directory {
		mode = 0o755
	}
	if err := os.Chmod(path, mode); err != nil {
		return err
	}
	return os.Lchown(path, int(owner.Uid), int(owner.Gid))
}

// adoptTree gives a tree the root broker just extracted to the owner of the
// folder it was extracted into, keeping the modes from the archive.
func adoptTree(root string) {
	parent, err := os.Stat(filepath.Dir(root))
	if err != nil {
		return
	}
	owner, ok := parent.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type()&fs.ModeSymlink == 0 {
			_ = os.Lchown(path, int(owner.Uid), int(owner.Gid))
		}
		return nil
	})
}
