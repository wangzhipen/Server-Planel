package fileaccess

import (
	"io/fs"
	"os"
	"path/filepath"
)

// OSArchiveFS is the local-disk ArchiveFS used by the Agent.
type OSArchiveFS struct{}

func (OSArchiveFS) Lstat(name string) (fs.FileInfo, error) { return os.Lstat(name) }

func (OSArchiveFS) ReadDir(name string) ([]fs.FileInfo, error) {
	entries, err := os.ReadDir(name)
	if err != nil {
		return nil, err
	}
	infos := make([]fs.FileInfo, 0, len(entries))
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil {
			infos = append(infos, info)
		}
	}
	return infos, nil
}

func (OSArchiveFS) Open(name string) (ArchiveFile, error) { return os.Open(name) }

func (OSArchiveFS) CreateExclusive(name string, perm fs.FileMode) (ArchiveFile, error) {
	return os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
}

func (OSArchiveFS) MkdirAll(name string, perm fs.FileMode) error { return os.MkdirAll(name, perm) }
func (OSArchiveFS) RemoveAll(name string) error                  { return os.RemoveAll(name) }
func (OSArchiveFS) Join(elem ...string) string                   { return filepath.Join(elem...) }
func (OSArchiveFS) Base(name string) string                      { return filepath.Base(name) }
