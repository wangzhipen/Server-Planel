//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// Images and machine disks can live on any fixed drive. The lab's own
// settings, key and known hosts stay in the client's data folder; only the
// big files move. Moving takes the machines with it: they must be off, the
// files are copied (or renamed on the same drive), each disk is pointed at
// its image's new place, and only then is the old copy removed.

const labStorageTarget = "storage"

// storage is where images/ and vms/ are kept.
func (l *Lab) storage() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.settings.StorageDir != "" {
		return l.settings.StorageDir
	}
	return l.root
}

type labDrive struct {
	Root    string `json:"root"` // C:\
	Label   string `json:"label,omitempty"`
	FreeMB  int64  `json:"freeMb"`
	TotalMB int64  `json:"totalMb"`
}

// fixedDrives are the local hard disks, the only places a machine's disk may go.
func fixedDrives() []labDrive {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []labDrive
	for letter := 0; letter < 26; letter++ {
		if mask&(1<<uint(letter)) == 0 {
			continue
		}
		root := string(rune('A'+letter)) + `:\`
		pointer, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(pointer) != windows.DRIVE_FIXED {
			continue
		}
		var free, total, totalFree uint64
		if windows.GetDiskFreeSpaceEx(pointer, &free, &total, &totalFree) != nil {
			continue
		}
		label := make([]uint16, windows.MAX_PATH+1)
		_ = windows.GetVolumeInformation(pointer, &label[0], uint32(len(label)), nil, nil, nil, nil, 0)
		out = append(out, labDrive{Root: root, Label: strings.TrimRight(string(utf16.Decode(label)), "\x00"), FreeMB: int64(free >> 20), TotalMB: int64(total >> 20)})
	}
	return out
}

func sameVolume(a, b string) bool {
	return strings.EqualFold(filepath.VolumeName(a), filepath.VolumeName(b))
}

// pathWithin reports whether path is dir or inside it.
func pathWithin(dir, path string) bool {
	relative, err := filepath.Rel(dir, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, `..\`) && !filepath.IsAbs(relative)
}

// checkStorageTarget says whether the lab may move to target.
func checkStorageTarget(current, target string, drives []labDrive) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" || !filepath.IsAbs(target) || strings.HasPrefix(target, `\\`) {
		return "", errors.New("choose a folder on a local drive, such as D:\\ServerPanel-VMLab")
	}
	target = filepath.Clean(target)
	if strings.EqualFold(target, filepath.Clean(current)) {
		return "", errors.New("the lab is already kept there")
	}
	if pathWithin(filepath.Join(current, "images"), target) || pathWithin(filepath.Join(current, "vms"), target) {
		return "", errors.New("the new folder cannot be inside the lab's own folders")
	}
	if len(target) <= 3 {
		target = filepath.Join(target, "ServerPanel-VMLab")
	}
	fixed := false
	for _, drive := range drives {
		if strings.EqualFold(filepath.VolumeName(drive.Root), filepath.VolumeName(target)) {
			fixed = true
		}
	}
	if !fixed {
		return "", fmt.Errorf("%s is not a local hard disk", filepath.VolumeName(target))
	}
	if windowsDir := os.Getenv("SystemRoot"); windowsDir != "" && pathWithin(windowsDir, target) {
		return "", errors.New("choose a folder outside the Windows folder")
	}
	return target, nil
}

func treeSize(path string) int64 {
	var size int64
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if info, err := entry.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}

// moveStorage moves images and machines to target as a job.
func (l *Lab) moveStorage(target string) (*labJob, error) {
	current := l.storage()
	target, err := checkStorageTarget(current, target, fixedDrives())
	if err != nil {
		return nil, err
	}
	for _, vm := range l.machines() {
		if l.running(vm) {
			return nil, fmt.Errorf("shut down %s first; machines move only while they are off", vm.Name)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(target, "vms")); len(entries) > 0 {
		return nil, fmt.Errorf("%s already holds machines of another lab; choose an empty folder", target)
	}
	var need int64
	for _, part := range labStorageParts {
		need += treeSize(filepath.Join(current, part))
	}
	if !sameVolume(current, target) {
		volume := filepath.VolumeName(target) + `\`
		if free := diskFreeMB(volume); free > 0 && need>>20+1024 > free {
			return nil, fmt.Errorf("%s has %d MB free; the lab needs %d MB plus 1 GB to spare", volume, free, need>>20)
		}
	}
	return l.startJob("storage", labStorageTarget, "Moving the lab to "+target, func(ctx context.Context, job *labJob) error {
		if err := os.MkdirAll(target, 0o700); err != nil {
			return fmt.Errorf("could not create %s: %w", target, err)
		}
		if err := l.relocate(ctx, job, current, target, need, sameVolume(current, target)); err != nil {
			return err
		}
		l.mu.Lock()
		l.settings.StorageDir = target
		if strings.EqualFold(target, l.root) {
			l.settings.StorageDir = ""
		}
		l.mu.Unlock()
		if err := l.saveSettings(); err != nil {
			return err
		}
		l.refreshEngine(true)
		// The old folder is left only if something else was put in it.
		for _, part := range labStorageParts {
			_ = os.Remove(filepath.Join(current, part))
		}
		if !strings.EqualFold(current, l.root) {
			_ = os.Remove(current)
		}
		return nil
	})
}

// relocate puts images/ and vms/ under target and repoints the disks. On the
// same drive it renames; across drives it copies everything, repoints the
// copies, and removes the originals only once all of that worked.
func (l *Lab) relocate(ctx context.Context, job *labJob, current, target string, need int64, rename bool) error {
	engine := l.refreshEngine(false)
	if !engine.Found {
		return errors.New("QEMU is needed to move machine disks")
	}
	qemuImg := qemuImgFor(engine.Path)
	machines := append(l.machines(), l.trashed()...)
	templates := l.templates()
	parts := labStorageParts

	if rename {
		var moved []string
		for _, part := range parts {
			from, to := filepath.Join(current, part), filepath.Join(target, part)
			if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err := mergeRename(from, to); err != nil {
				for _, done := range moved {
					_ = mergeRename(filepath.Join(target, done), filepath.Join(current, done))
				}
				return fmt.Errorf("could not move %s: %w", part, err)
			}
			moved = append(moved, part)
		}
		return rebaseAll(ctx, qemuImg, machines, templates, target)
	}

	var copied int64
	var created []string
	undo := func() {
		for index := len(created) - 1; index >= 0; index-- {
			_ = os.RemoveAll(created[index])
		}
	}
	for _, part := range parts {
		from := filepath.Join(current, part)
		entries, err := os.ReadDir(from)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			undo()
			return err
		}
		for _, entry := range entries {
			source, destination := filepath.Join(from, entry.Name()), filepath.Join(target, part, entry.Name())
			if _, err := os.Stat(destination); err == nil {
				if part == "images" && !entry.IsDir() && sameSize(source, destination) {
					continue // the same image was already there
				}
				undo()
				return fmt.Errorf("%s already exists", destination)
			}
			if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
				undo()
				return err
			}
			created = append(created, destination)
			if err := copyTree(ctx, source, destination, func(count int64) {
				copied += count
				if need > 0 {
					l.report(job, 0.95*float64(copied)/float64(need), fmt.Sprintf("Copying the lab to %s (%d / %d MB)", target, copied>>20, need>>20))
				}
			}); err != nil {
				undo()
				return fmt.Errorf("could not copy %s: %w", entry.Name(), err)
			}
		}
	}
	l.report(job, 0.96, "Pointing the disks at their images")
	if err := rebaseAll(ctx, qemuImg, machines, templates, target); err != nil {
		undo()
		return err
	}
	for _, part := range parts {
		_ = os.RemoveAll(filepath.Join(current, part))
	}
	return nil
}

// mergeRename renames from to to, or, when to exists, renames each entry in.
func mergeRename(from, to string) error {
	if _, err := os.Stat(to); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		return os.Rename(from, to)
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.Rename(filepath.Join(from, entry.Name()), filepath.Join(to, entry.Name())); err != nil {
			return err
		}
	}
	return os.Remove(from)
}

func sameSize(a, b string) bool {
	first, err1 := os.Stat(a)
	second, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && first.Size() == second.Size()
}

func copyTree(ctx context.Context, source, destination string, progress func(int64)) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(source, path)
		out := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(out, 0o700)
		}
		return copyLabFile(ctx, path, out, progress)
	})
}

func copyLabFile(ctx context.Context, source, destination string, progress func(int64)) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	buffer := make([]byte, 4<<20)
	for {
		if ctx.Err() != nil {
			out.Close()
			return ctx.Err()
		}
		count, readErr := in.Read(buffer)
		if count > 0 {
			if _, err := out.Write(buffer[:count]); err != nil {
				out.Close()
				return err
			}
			progress(int64(count))
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			out.Close()
			return readErr
		}
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// labStorageParts are the folders that move with the lab.
var labStorageParts = []string{"images", "templates", "vms", "trash"}

// rebaseAll points each disk at what it reads under storage: a template's
// disk at its image, a machine's at its template or image (machines in the
// recycle bin too). Only the disk's header changes (-u): the contents read
// are the same file.
func rebaseAll(ctx context.Context, qemuImg string, machines []labVM, templates []labTemplate, storage string) error {
	rebase := func(name, disk, base string) error {
		if _, err := os.Stat(disk); err != nil {
			return nil
		}
		command := exec.CommandContext(ctx, qemuImg, "rebase", "-u", "-f", "qcow2", "-F", "qcow2", "-b", base, disk)
		command.SysProcAttr = hiddenProcess()
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("could not repoint %s's disk: %v %s", name, err, strings.TrimSpace(string(output)))
		}
		return nil
	}
	for _, template := range templates {
		image, ok := labImageByID(template.ImageID)
		if !ok || template.Standalone {
			continue
		}
		if err := rebase(template.Name, filepath.Join(storage, "templates", template.ID, "disk.qcow2"), filepath.Join(storage, "images", image.File)); err != nil {
			return err
		}
	}
	for _, vm := range machines {
		image, ok := labImageByID(vm.ImageID)
		if !ok || vm.Standalone {
			continue
		}
		folder := "vms"
		if !vm.DeletedAt.IsZero() {
			folder = "trash"
		}
		base := filepath.Join(storage, "images", image.File)
		if vm.Template != "" {
			base = filepath.Join(storage, "templates", vm.Template, "disk.qcow2")
		}
		if err := rebase(vm.Name, filepath.Join(storage, folder, vm.ID, "disk.qcow2"), base); err != nil {
			return err
		}
	}
	return nil
}
