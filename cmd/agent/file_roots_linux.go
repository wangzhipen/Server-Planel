//go:build linux

package main

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func migrateFileRoots(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("file-root migration requires root")
	}
	flags := flag.NewFlagSet("migrate-file-roots", flag.ContinueOnError)
	configPath := flags.String("config", "", "enrolled configuration")
	from := flags.String("from-user", "", "previous dedicated V8 service user")
	to := flags.String("to-user", "server-panel-v8-agent", "owned V8 service user")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *to != "server-panel-v8-agent" {
		return errors.New("invalid file-root migration")
	}
	source, err := user.Lookup(*from)
	if err != nil || source.Uid == "0" {
		return errors.New("source account must be a known non-root Agent identity")
	}
	target, err := user.Lookup(*to)
	if err != nil || target.Uid == "0" {
		return errors.New("target V8 account is unavailable")
	}
	uid, err := strconv.ParseUint(source.Uid, 10, 32)
	if err != nil {
		return err
	}
	targetUID, err := strconv.ParseUint(target.Uid, 10, 32)
	if err != nil {
		return err
	}
	config, err := loadConfig(*configPath)
	if err != nil {
		return errors.New("enrolled source configuration unavailable")
	}
	if err := config.ValidateRegistered(); err != nil {
		return errors.New("enrolled source configuration is invalid")
	}
	files := []*os.File{}
	if _, err := exec.LookPath("setfacl"); err != nil {
		return errors.New("file-root migration requires the ACL utility")
	}
	defer func() {
		for _, file := range files {
			_ = file.Close()
		}
	}()
	for _, root := range config.AllowedRoots {
		root = filepath.Clean(root)
		if !filepath.IsAbs(root) || root == "/" || root == "/etc" || strings.HasPrefix(root, "/etc/") || root == "/proc" || strings.HasPrefix(root, "/proc/") || root == "/sys" || strings.HasPrefix(root, "/sys/") || root == "/dev" || strings.HasPrefix(root, "/dev/") {
			return errors.New("unsafe configured file root; preserve it for explicit operator review")
		}
		file, err := openRootWithoutSymlinks(root)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return errors.New("configured file root cannot be safely opened")
		}
		files = append(files, file)
		if err := collectOwnedRootFiles(file, uint32(uid), &files); err != nil {
			return err
		}
	}
	// Preflight every inode before changing any ACL. Pass pinned descriptors to
	// setfacl so concurrent rename/symlink substitution cannot escape the root.
	for _, file := range files {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != uint32(uid) {
			return errors.New("file root contains data owned by another identity")
		}
		if err := validateRootACL(file, uint32(targetUID)); err != nil {
			return err
		}
	}
	for _, file := range files {
		info, err := file.Stat()
		if err != nil {
			return errors.New("pinned file-root entry is no longer accessible")
		}
		perm := info.Mode().Perm() >> 6
		access := ""
		for i, letter := range []string{"r", "w", "x"} {
			if perm&(4>>i) != 0 {
				access += letter
			} else {
				access += "-"
			}
		}
		command := exec.Command("setfacl", "-m", "u:"+target.Uid+":"+access, "--", "/proc/self/fd/3")
		command.ExtraFiles = []*os.File{file}
		if command.Run() != nil {
			return errors.New("unable to migrate configured file-root access")
		}
	}
	fmt.Printf("Migrated access to %d source-owned file-root entries; ownership preserved.\n", len(files))
	return nil
}

func validateRootACL(file *os.File, target uint32) error {
	buffer := make([]byte, 8192)
	n, err := unix.Fgetxattr(int(file.Fd()), "system.posix_acl_access", buffer)
	if errors.Is(err, unix.ENODATA) {
		return nil
	}
	if err != nil {
		return errors.New("unable to inspect existing file-root ACL")
	}
	if n < 4 || (n-4)%8 != 0 || binary.LittleEndian.Uint32(buffer[:4]) != 2 {
		return errors.New("unexpected file-root ACL")
	}
	for offset := 4; offset < n; offset += 8 {
		tag := binary.LittleEndian.Uint16(buffer[offset : offset+2])
		id := binary.LittleEndian.Uint32(buffer[offset+4 : offset+8])
		if tag == 8 || (tag == 2 && id != target) {
			return errors.New("existing shared file-root ACL requires explicit review")
		}
	}
	return nil
}

func openRootWithoutSymlinks(path string) (*os.File, error) {
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		next, openErr := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		_ = unix.Close(fd)
		if openErr != nil {
			return nil, openErr
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), path), nil
}

func collectOwnedRootFiles(dir *os.File, uid uint32, files *[]*os.File) error {
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uid {
		return errors.New("configured file root belongs to another identity")
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if len(*files) >= 1024 {
			return errors.New("file-root migration exceeds its bounded entry limit")
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("file-root migration refuses symbolic links")
		}
		fd, err := unix.Openat(int(dir.Fd()), entry.Name(), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return errors.New("unable to pin a file-root entry")
		}
		file := os.NewFile(uintptr(fd), entry.Name())
		*files = append(*files, file)
		info, err := file.Stat()
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uid || (!info.IsDir() && !info.Mode().IsRegular()) {
			return errors.New("file-root migration refuses an unowned or special entry")
		}
		if info.IsDir() {
			if err := collectOwnedRootFiles(file, uid, files); err != nil {
				return err
			}
		}
	}
	return nil
}
