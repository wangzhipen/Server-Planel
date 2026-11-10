//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Snapshots keep a machine's disks as they were at a moment, to go back to.
// They live inside the disk files (qcow2 internal snapshots), one of the
// same name in the system disk and in each data disk, so they move and are
// removed with them. A running machine is snapshotted live: the guest agent
// freezes its filesystems for the instant it takes, so what is kept is
// consistent. Going back needs the machine off; the lab turns it off for
// that, and on again if it was running. A data disk added after a snapshot
// has no part in it and stays as it is.
//
// A machine can also keep automatic snapshots while it runs: daily or
// weekly, the newest few kept.

const (
	labSnapshotLimit = 20
	labAutoPrefix    = "auto-"
	labAutoKeep      = 3
	labAutoKeepMax   = 10
)

type labSnapshot struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
	Auto bool      `json:"auto"`
	Note string    `json:"note,omitempty"`
}

type labSnapshotInfo struct {
	Name    string `json:"name"`
	DateSec int64  `json:"date-sec"`
}

func snapshotsFrom(infos []labSnapshotInfo) []labSnapshot {
	out := []labSnapshot{}
	for _, info := range infos {
		out = append(out, labSnapshot{Name: info.Name, At: time.Unix(info.DateSec, 0), Auto: strings.HasPrefix(info.Name, labAutoPrefix)})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].At.Before(out[b].At) })
	return out
}

func hasSnapshot(infos []labSnapshotInfo, name string) bool {
	for _, info := range infos {
		if info.Name == name {
			return true
		}
	}
	return false
}

// labBlock is one of a running machine's disks as QEMU has it.
type labBlock struct {
	Device    string
	File      string
	Snapshots []labSnapshotInfo
}

// machineBlocks are a running machine's disk files as QEMU devices, the
// system disk first.
func machineBlocks(vm labVM) ([]labBlock, error) {
	answer, err := qmp(vm.QMPPort, "query-block", nil)
	if err != nil {
		return nil, err
	}
	var blocks []struct {
		Device   string `json:"device"`
		Inserted *struct {
			File  string `json:"file"`
			Image struct {
				Snapshots []labSnapshotInfo `json:"snapshots"`
			} `json:"image"`
		} `json:"inserted"`
	}
	if err := json.Unmarshal(answer, &blocks); err != nil {
		return nil, err
	}
	var system *labBlock
	var data []labBlock
	for _, block := range blocks {
		if block.Inserted == nil {
			continue
		}
		file := strings.ToLower(filepath.Base(block.Inserted.File))
		entry := labBlock{Device: block.Device, File: block.Inserted.File, Snapshots: block.Inserted.Image.Snapshots}
		switch {
		case file == "disk.qcow2":
			system = &entry
		case strings.HasPrefix(file, "data-") && strings.HasSuffix(file, ".qcow2"):
			data = append(data, entry)
		}
	}
	if system == nil {
		return nil, errors.New("QEMU did not report the machine's disk")
	}
	return append([]labBlock{*system}, data...), nil
}

// diskDevice is the QEMU block device of a running machine's system disk.
func diskDevice(vm labVM) (string, []labSnapshotInfo, error) {
	blocks, err := machineBlocks(vm)
	if err != nil {
		return "", nil, err
	}
	return blocks[0].Device, blocks[0].Snapshots, nil
}

// qemuImgOn runs qemu-img on a disk file of a machine that is off.
func (l *Lab) qemuImgOn(file string, args ...string) ([]byte, error) {
	program, err := l.qemuImg()
	if err != nil {
		return nil, err
	}
	command := exec.Command(program, append(args, file)...)
	command.SysProcAttr = hiddenProcess()
	output, err := command.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("qemu-img: %s", strings.TrimSpace(string(output)))
	}
	return output, nil
}

// fileSnapshots reads a disk file's snapshot table; -U: without waiting on a lock.
func (l *Lab) fileSnapshots(file string) ([]labSnapshotInfo, error) {
	output, err := l.qemuImgOn(file, "info", "--output=json", "-U")
	if err != nil {
		return nil, err
	}
	var info struct {
		Snapshots []labSnapshotInfo `json:"snapshots"`
	}
	if err := json.Unmarshal(output, &info); err != nil {
		return nil, err
	}
	return info.Snapshots, nil
}

func (l *Lab) snapshots(id string) ([]labSnapshot, error) {
	vm, err := l.machine(id)
	if err != nil {
		return nil, err
	}
	var infos []labSnapshotInfo
	if l.running(vm) {
		_, infos, err = diskDevice(vm)
	} else {
		infos, err = l.fileSnapshots(l.diskFiles(vm)[0])
	}
	if err != nil {
		return nil, err
	}
	out := snapshotsFrom(infos)
	for index := range out {
		out[index].Note = vm.SnapshotNotes[out[index].Name]
	}
	return out, nil
}

func checkSnapshotName(name string) error {
	if name == "" || len([]rune(name)) > 40 {
		return errors.New("name the snapshot in 1 to 40 characters")
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ',' || r == '"' {
			return errors.New("the name cannot contain / \\ , or quotes")
		}
	}
	if strings.HasPrefix(name, labAutoPrefix) {
		return errors.New("names starting with auto- are kept for automatic snapshots")
	}
	return nil
}

func checkSnapshotNote(note string) error {
	if utf8.RuneCountInString(note) > 200 || strings.ContainsRune(note, 0) {
		return errors.New("a snapshot note is at most 200 characters")
	}
	return nil
}

func (l *Lab) takeSnapshot(id, name string) error {
	return l.takeSnapshotNote(id, name, "")
}

func (l *Lab) takeSnapshotNote(id, name, note string) error {
	name, note = strings.TrimSpace(name), strings.TrimSpace(note)
	if err := checkSnapshotName(name); err != nil {
		return err
	}
	if err := checkSnapshotNote(note); err != nil {
		return err
	}
	if err := l.snapshotNow(id, name); err != nil {
		return err
	}
	if note != "" {
		return l.setSnapshotNote(id, name, note)
	}
	return nil
}

func (l *Lab) setSnapshotNote(id, name, note string) error {
	note = strings.TrimSpace(note)
	if err := checkSnapshotNote(note); err != nil {
		return err
	}
	return l.updateMachine(id, func(vm *labVM) {
		if note == "" {
			delete(vm.SnapshotNotes, name)
			return
		}
		if vm.SnapshotNotes == nil {
			vm.SnapshotNotes = map[string]string{}
		}
		vm.SnapshotNotes[name] = note
	})
}

// snapshotNow takes a snapshot of every disk under a name already checked;
// when one disk refuses, the others' are taken back.
func (l *Lab) snapshotNow(id, name string) error {
	if !l.claim(id, "taking a snapshot") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	// A snapshot keeps old blocks, so the disk files grow from here on.
	if free := diskFreeMB(l.storage()); free > 0 && free < labSnapshotMinFreeMB {
		return fmt.Errorf("the disk holding the lab has only %d MB free; free some space before taking a snapshot", free)
	}
	existing, err := l.snapshots(id)
	if err != nil {
		return err
	}
	if len(existing) >= labSnapshotLimit {
		return fmt.Errorf("a machine keeps at most %d snapshots; delete one first", labSnapshotLimit)
	}
	for _, snapshot := range existing {
		if snapshot.Name == name {
			return errors.New("a snapshot with that name exists")
		}
	}
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if !l.running(vm) {
		var done []string
		for _, file := range l.diskFiles(vm) {
			if _, err := l.qemuImgOn(file, "snapshot", "-c", name); err != nil {
				for _, made := range done {
					_, _ = l.qemuImgOn(made, "snapshot", "-d", name)
				}
				return err
			}
			done = append(done, file)
		}
		return nil
	}
	blocks, err := machineBlocks(vm)
	if err != nil {
		return err
	}
	// Frozen filesystems make the snapshot consistent; without the agent it
	// is what a sudden power cut would leave, which journaling recovers.
	if _, err := guestAgent(vm.AgentPort, "guest-fsfreeze-freeze", nil, 20*time.Second); err == nil {
		defer func() { _, _ = guestAgent(vm.AgentPort, "guest-fsfreeze-thaw", nil, 20*time.Second) }()
	}
	var done []string
	for _, block := range blocks {
		if _, err := qmp(vm.QMPPort, "blockdev-snapshot-internal-sync", map[string]any{"device": block.Device, "name": name}); err != nil {
			for _, device := range done {
				_, _ = qmp(vm.QMPPort, "blockdev-snapshot-delete-internal-sync", map[string]any{"device": device, "name": name})
			}
			return err
		}
		done = append(done, block.Device)
	}
	return nil
}

func (l *Lab) deleteSnapshot(id, name string) error {
	if !l.claim(id, "deleting a snapshot") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if !l.running(vm) {
		for index, file := range l.diskFiles(vm) {
			if index > 0 {
				infos, err := l.fileSnapshots(file)
				if err != nil || !hasSnapshot(infos, name) {
					continue
				}
			}
			if _, err := l.qemuImgOn(file, "snapshot", "-d", name); err != nil {
				return err
			}
		}
	} else {
		blocks, err := machineBlocks(vm)
		if err != nil {
			return err
		}
		for index, block := range blocks {
			if index > 0 && !hasSnapshot(block.Snapshots, name) {
				continue
			}
			if _, err := qmp(vm.QMPPort, "blockdev-snapshot-delete-internal-sync", map[string]any{"device": block.Device, "name": name}); err != nil {
				return err
			}
		}
	}
	if vm.SnapshotNotes[name] != "" {
		_ = l.updateMachine(id, func(vm *labVM) { delete(vm.SnapshotNotes, name) })
	}
	return nil
}

// revertSnapshot puts the disks back as they were in the snapshot. What the
// machine wrote since is lost, so a running machine is simply turned off.
func (l *Lab) revertSnapshot(id, name string) error {
	if !l.claim(id, "going back to a snapshot") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	wasRunning := l.running(vm)
	if wasRunning {
		if err := l.kill(vm); err != nil {
			return err
		}
	}
	fail := func(err error) error {
		if wasRunning {
			_ = l.updateMachine(id, func(vm *labVM) { vm.Want = "stopped" })
		}
		return err
	}
	for index, file := range l.diskFiles(vm) {
		if index > 0 {
			infos, err := l.fileSnapshots(file)
			if err != nil || !hasSnapshot(infos, name) {
				continue // added after the snapshot: it stays as it is
			}
		}
		if _, err := l.qemuImgOn(file, "snapshot", "-a", name); err != nil {
			return fail(err)
		}
	}
	if !wasRunning {
		return nil
	}
	if err := l.boot(id); err != nil {
		return fail(err)
	}
	return nil
}

func (l *Lab) setAutoSnapshots(id string, on bool) error {
	if on {
		return l.setSnapshotPlan(id, "daily", labAutoKeep)
	}
	return l.setSnapshotPlan(id, "", 0)
}

// setSnapshotPlan sets the automatic snapshots: every is "", "daily" or "weekly".
func (l *Lab) setSnapshotPlan(id, every string, keep int) error {
	switch every {
	case "", "daily", "weekly":
	default:
		return errors.New("automatic snapshots are daily or weekly")
	}
	if every != "" && (keep < 1 || keep > labAutoKeepMax) {
		return fmt.Errorf("keep 1 to %d automatic snapshots", labAutoKeepMax)
	}
	return l.updateMachine(id, func(vm *labVM) {
		vm.AutoSnapshots, vm.SnapshotEvery, vm.SnapshotKeep = false, every, keep
		if every == "" {
			vm.SnapshotKeep = 0
		}
	})
}

// snapshotPlan is how often a machine is snapshotted on its own (0: never)
// and how many of those snapshots stay.
func snapshotPlan(vm labVM) (time.Duration, int) {
	keep := vm.SnapshotKeep
	if keep < 1 {
		keep = labAutoKeep
	}
	switch {
	case vm.SnapshotEvery == "daily":
		return 24 * time.Hour, keep
	case vm.SnapshotEvery == "weekly":
		return 7 * 24 * time.Hour, keep
	case vm.AutoSnapshots:
		return 24 * time.Hour, labAutoKeep
	}
	return 0, 0
}

// autoSnapshots takes the snapshots that are due of running machines and
// drops the oldest automatic ones. The watchdog calls it now and then.
func (l *Lab) autoSnapshots(now time.Time) {
	for _, vm := range l.machines() {
		every, keep := snapshotPlan(vm)
		if every == 0 || !l.running(vm) || l.isBusy(vm.ID) {
			continue
		}
		existing, err := l.snapshots(vm.ID)
		if err != nil {
			continue
		}
		var autos []labSnapshot
		for _, snapshot := range existing {
			if snapshot.Auto {
				autos = append(autos, snapshot)
			}
		}
		// An hour of slack: the watchdog looks once an hour.
		if len(autos) > 0 && now.Sub(autos[len(autos)-1].At) < every-time.Hour {
			continue
		}
		if err := l.snapshotNow(vm.ID, labAutoPrefix+now.Format("20060102-1504")); err != nil {
			logf("vmlab: %s automatic snapshot: %v", vm.ID, err)
			continue
		}
		for len(autos) >= keep {
			if err := l.deleteSnapshot(vm.ID, autos[0].Name); err != nil {
				break
			}
			autos = autos[1:]
		}
	}
}
