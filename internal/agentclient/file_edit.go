package agentclient

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// Called while holding the executor edit mutex. A versioned replacement is
// atomic for readers, but the revision check is not a CAS against external
// host writers. An unversioned request can only create a new file.
func guardedLocalWrite(path string, data []byte, revision string) error {
	if revision == "" {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = file.Write(data)
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return errors.New("special permission bits cannot be preserved by text editing")
	}
	if runtime.GOOS == "windows" {
		// Preserve the existing Windows owner/ACL. This is an in-place write,
		// not an atomic replacement; the capability response states it.
		file, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, err = file.WriteAt(data, 0)
		if err == nil {
			err = file.Truncate(int64(len(data)))
		}
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".panel-edit-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err = preserveFileOwner(file, info); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Chmod(info.Mode().Perm()); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
