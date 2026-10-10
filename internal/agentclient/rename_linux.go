//go:build linux

package agentclient

import "golang.org/x/sys/unix"

// No fallback to os.Rename: a kernel/filesystem without RENAME_NOREPLACE
// must refuse the operation rather than silently replacing a new target.
func renameNoReplace(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
