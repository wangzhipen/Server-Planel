package directfile

import (
	"io/fs"
	"os"
	"path"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/pkg/sftp"
)

// sftpArchiveFS runs archive work over the session's SFTP connection.
type sftpArchiveFS struct{ client *sftp.Client }

func (f sftpArchiveFS) Lstat(name string) (fs.FileInfo, error)     { return f.client.Lstat(name) }
func (f sftpArchiveFS) ReadDir(name string) ([]fs.FileInfo, error) { return f.client.ReadDir(name) }

func (f sftpArchiveFS) Open(name string) (fileaccess.ArchiveFile, error) {
	return f.client.Open(name)
}

func (f sftpArchiveFS) CreateExclusive(name string, perm fs.FileMode) (fileaccess.ArchiveFile, error) {
	file, err := f.client.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, err
	}
	_ = file.Chmod(perm)
	return file, nil
}

func (f sftpArchiveFS) MkdirAll(name string, _ fs.FileMode) error { return f.client.MkdirAll(name) }
func (f sftpArchiveFS) RemoveAll(name string) error               { return f.client.RemoveAll(name) }
func (f sftpArchiveFS) Join(elem ...string) string                { return path.Join(elem...) }
func (f sftpArchiveFS) Base(name string) string                   { return path.Base(name) }

// removeTree deletes a file or directory tree without ever following a
// symbolic link (sftp.Client.RemoveAll follows one at the top level).
func removeTree(client *sftp.Client, name string) error {
	info, err := client.Lstat(name)
	if err != nil {
		return err
	}
	if info.IsDir() {
		children, err := client.ReadDir(name)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := removeTree(client, path.Join(name, child.Name())); err != nil {
				return err
			}
		}
		return client.RemoveDirectory(name)
	}
	return client.Remove(name)
}
