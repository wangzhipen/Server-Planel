//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Besides its system disk a machine can have data disks: data-<n>.qcow2 in
// its folder, each a virtio disk the system inside sees as
// /dev/disk/by-id/virtio-sp-data-<n>. They are added and removed while the
// machine is off (q35 has no free slot to plug them into a running one),
// grow at any time, and the lab can format and mount one inside. Snapshots,
// clones and exports take them along.

const labDataDiskLimit = 8

type labDataDisk struct {
	ID        int       `json:"id"`
	SizeGB    int       `json:"sizeGb"`
	Mount     string    `json:"mount,omitempty"` // where the lab mounted it inside
	CreatedAt time.Time `json:"createdAt"`
}

type labDataDiskState struct {
	labDataDisk
	UsedMB int64  `json:"usedMb"` // what its file takes now
	Device string `json:"device"` // the path inside
}

func dataDiskFile(n int) string   { return "data-" + strconv.Itoa(n) + ".qcow2" }
func dataDiskSerial(n int) string { return "sp-data-" + strconv.Itoa(n) }
func dataDiskDevice(n int) string { return "/dev/disk/by-id/virtio-" + dataDiskSerial(n) }
func dataDiskNode(n int) string   { return "dd" + strconv.Itoa(n) }
func (l *Lab) dataDiskPath(vm labVM, n int) string {
	return filepath.Join(l.vmDir(vm.ID), dataDiskFile(n))
}

// dataDiskArgs attach the data disks to QEMU.
func dataDiskArgs(vm labVM, dir string) []string {
	var args []string
	for _, disk := range vm.DataDisks {
		args = append(args,
			"-drive", "file="+qemuPath(filepath.Join(dir, dataDiskFile(disk.ID)))+",if=none,id="+dataDiskNode(disk.ID)+",format=qcow2,discard=unmap",
			"-device", "virtio-blk-pci,drive="+dataDiskNode(disk.ID)+",serial="+dataDiskSerial(disk.ID))
	}
	return args
}

// diskFiles are a machine's disk files: the system disk first.
func (l *Lab) diskFiles(vm labVM) []string {
	files := []string{filepath.Join(l.vmDir(vm.ID), "disk.qcow2")}
	for _, disk := range vm.DataDisks {
		files = append(files, l.dataDiskPath(vm, disk.ID))
	}
	return files
}

func (l *Lab) dataDiskStates(vm labVM) []labDataDiskState {
	out := []labDataDiskState{}
	for _, disk := range vm.DataDisks {
		state := labDataDiskState{labDataDisk: disk, Device: dataDiskDevice(disk.ID)}
		if size, err := statFile(l.vmDir(vm.ID), dataDiskFile(disk.ID)); err == nil {
			state.UsedMB = size >> 20
		}
		out = append(out, state)
	}
	return out
}

func (l *Lab) qemuImg() (string, error) {
	engine := l.refreshEngine(false)
	if !engine.Found {
		return "", errors.New("install QEMU first")
	}
	return qemuImgFor(engine.Path), nil
}

func runQemuImg(program string, args ...string) error {
	command := exec.Command(program, args...)
	command.SysProcAttr = hiddenProcess()
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("qemu-img: %s", clip(string(output), 300))
	}
	return nil
}

// addDataDisk adds an empty data disk to a machine that is off.
func (l *Lab) addDataDisk(id string, sizeGB int) (labDataDisk, error) {
	var disk labDataDisk
	program, err := l.qemuImg()
	if err != nil {
		return disk, err
	}
	if sizeGB < 1 || sizeGB > 2048 {
		return disk, errors.New("a data disk is 1 to 2048 GB")
	}
	if !l.claim(id, "adding a disk") {
		return disk, errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return disk, err
	}
	if l.running(vm) {
		return disk, errors.New("shut the machine down first: data disks are added while it is off")
	}
	if len(vm.DataDisks) >= labDataDiskLimit {
		return disk, fmt.Errorf("a machine has at most %d data disks", labDataDiskLimit)
	}
	if free := diskFreeMB(l.storage()); free > 0 && free < labSnapshotMinFreeMB {
		return disk, fmt.Errorf("the disk holding the lab has only %d MB free", free)
	}
	disk = labDataDisk{ID: 1, SizeGB: sizeGB, CreatedAt: time.Now()}
	for _, existing := range vm.DataDisks {
		disk.ID = max(disk.ID, existing.ID+1)
	}
	path := l.dataDiskPath(vm, disk.ID)
	_ = os.Remove(path)
	if err := runQemuImg(program, "create", "-f", "qcow2", path, strconv.Itoa(sizeGB)+"G"); err != nil {
		return disk, err
	}
	if err := l.updateMachine(id, func(vm *labVM) { vm.DataDisks = append(vm.DataDisks, disk) }); err != nil {
		os.Remove(path)
		return disk, err
	}
	l.remember(id, labHistory{Kind: "disk:add", Detail: fmt.Sprintf("%s %d GB", dataDiskSerial(disk.ID), sizeGB)})
	return disk, nil
}

// removeDataDisk deletes a data disk and what is on it; the machine is off.
func (l *Lab) removeDataDisk(id string, n int) error {
	if !l.claim(id, "removing a disk") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if l.running(vm) {
		return errors.New("shut the machine down first: data disks are removed while it is off")
	}
	index := -1
	for i, disk := range vm.DataDisks {
		if disk.ID == n {
			index = i
		}
	}
	if index < 0 {
		return errors.New("no such data disk")
	}
	if err := l.updateMachine(id, func(vm *labVM) {
		vm.DataDisks = append(vm.DataDisks[:index:index], vm.DataDisks[index+1:]...)
	}); err != nil {
		return err
	}
	l.remember(id, labHistory{Kind: "disk:remove", Detail: dataDiskSerial(n)})
	return os.Remove(l.dataDiskPath(vm, n))
}

// growDataDisk makes a data disk larger; a mounted filesystem grows with it.
func (l *Lab) growDataDisk(id string, n, sizeGB int) error {
	program, err := l.qemuImg()
	if err != nil {
		return err
	}
	if !l.claim(id, "growing a disk") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	var disk *labDataDisk
	for i := range vm.DataDisks {
		if vm.DataDisks[i].ID == n {
			disk = &vm.DataDisks[i]
		}
	}
	if disk == nil {
		return errors.New("no such data disk")
	}
	if sizeGB <= disk.SizeGB || sizeGB > 2048 {
		return fmt.Errorf("a disk only grows: choose more than %d GB, at most 2048", disk.SizeGB)
	}
	if l.running(vm) {
		if _, err := qmp(vm.QMPPort, "block_resize", map[string]any{"device": dataDiskNode(n), "size": int64(sizeGB) << 30}); err != nil {
			return err
		}
		if disk.Mount != "" {
			// The filesystem follows the disk; the lab made it ext4.
			if output, err := l.runSSH(context.Background(), vm, "sudo resize2fs "+dataDiskDevice(n), 2*time.Minute); err != nil {
				logf("vmlab: growing the filesystem on %s: %s", vm.Name, clip(output, 200))
			}
		}
	} else if err := runQemuImg(program, "resize", l.dataDiskPath(vm, n), strconv.Itoa(sizeGB)+"G"); err != nil {
		return err
	}
	return l.updateMachine(id, func(vm *labVM) {
		for i := range vm.DataDisks {
			if vm.DataDisks[i].ID == n {
				vm.DataDisks[i].SizeGB = sizeGB
			}
		}
	})
}

var labMountPattern = regexp.MustCompile(`^/[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

// checkMount refuses mount points that are the system's own folders.
func checkMount(mount string) error {
	if !labMountPattern.MatchString(mount) || strings.Contains(mount, "/..") || strings.Contains(mount, "/./") {
		return errors.New("mount it at a folder like /data")
	}
	top := strings.SplitN(strings.TrimPrefix(mount, "/"), "/", 2)[0]
	switch top {
	case "bin", "boot", "dev", "etc", "lib", "lib32", "lib64", "libx32", "proc", "root", "run", "sbin", "sys", "usr", "var", "snap":
		return fmt.Errorf("/%s belongs to the system; choose another folder", top)
	}
	if mount == "/home" || mount == "/tmp" {
		return fmt.Errorf("%s belongs to the system; choose another folder", mount)
	}
	return nil
}

// mountDataDisk formats a new data disk (one with no filesystem yet; one
// that has a filesystem keeps it) and mounts it at mount, now and at every
// boot. The machine runs.
func (l *Lab) mountDataDisk(id string, n int, mount string) error {
	if err := checkMount(mount); err != nil {
		return err
	}
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if !l.running(vm) {
		return errors.New("start the machine first: the disk is formatted from inside")
	}
	found := false
	for _, disk := range vm.DataDisks {
		if disk.ID == n {
			found = true
		}
		if disk.ID != n && disk.Mount == mount {
			return fmt.Errorf("%s already has a disk mounted", mount)
		}
	}
	if !found {
		return errors.New("no such data disk")
	}
	if !l.claim(id, "mounting a disk") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	device := dataDiskDevice(n)
	script := "set -e; dev=" + device + "; mnt=" + shellQuote(mount) + "; " +
		"for i in 1 2 3 4 5; do [ -b \"$dev\" ] && break; sleep 1; done; [ -b \"$dev\" ] || { echo 'the disk is not visible inside; restart the machine'; exit 3; }; " +
		"if ! blkid \"$dev\" >/dev/null 2>&1; then mkfs.ext4 -q -L " + dataDiskSerial(n) + " \"$dev\"; fi; " +
		"uuid=$(blkid -s UUID -o value \"$dev\"); mkdir -p \"$mnt\"; " +
		"sed -i \"\\#^UUID=$uuid #d\" /etc/fstab; echo \"UUID=$uuid $mnt auto defaults,nofail 0 2\" >> /etc/fstab; " +
		"mountpoint -q \"$mnt\" || mount \"$mnt\"; chown " + vm.Username + ": \"$mnt\"; echo mounted"
	output, err := l.runSSH(context.Background(), vm, "sudo sh -c "+shellQuote(script), 3*time.Minute)
	if err != nil || !strings.Contains(output, "mounted") {
		return fmt.Errorf("could not mount the disk: %s", clip(output, 300))
	}
	l.remember(id, labHistory{Kind: "disk:mount", Detail: dataDiskSerial(n) + " " + mount})
	return l.updateMachine(id, func(vm *labVM) {
		for i := range vm.DataDisks {
			if vm.DataDisks[i].ID == n {
				vm.DataDisks[i].Mount = mount
			}
		}
	})
}

// copyDataDisks copies a stopped machine's data disks into another
// machine's folder, whole.
func (l *Lab) copyDataDisks(ctx context.Context, job *labJob, source labVM, targetID, enginePath string, at float64) error {
	for _, disk := range source.DataDisks {
		target := filepath.Join(l.vmDir(targetID), dataDiskFile(disk.ID))
		err := qemuImgProgress(ctx, qemuImgFor(enginePath), []string{"convert", "-p", "-f", "qcow2", "-O", "qcow2", l.dataDiskPath(source, disk.ID), target}, func(done float64) {
			l.report(job, at, fmt.Sprintf("Copying %s's %s (%.0f%%)", source.Name, dataDiskSerial(disk.ID), done*100))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// checkDataDisks validates data disks read from a file.
func checkDataDisks(disks []labDataDisk) error {
	if len(disks) > labDataDiskLimit {
		return fmt.Errorf("a machine has at most %d data disks", labDataDiskLimit)
	}
	seen := map[int]bool{}
	for _, disk := range disks {
		if disk.ID < 1 || disk.ID > 64 || seen[disk.ID] || disk.SizeGB < 1 || disk.SizeGB > 2048 {
			return errors.New("the machine's data disks in the file are damaged")
		}
		if disk.Mount != "" && checkMount(disk.Mount) != nil {
			return errors.New("the machine's data disks in the file are damaged")
		}
		seen[disk.ID] = true
	}
	return nil
}
