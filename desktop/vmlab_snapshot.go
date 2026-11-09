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
)

// Snapshots keep a machine's disk as it was at a moment, to go back to. They
// live inside the machine's disk file (qcow2 internal snapshots), so they
// move and are removed with it. A running machine is snapshotted live: the
// guest agent freezes its filesystems for the instant it takes, so what is
// kept is consistent. Going back needs the machine off; the lab turns it off
// for that, and on again if it was running.
//
// A machine can also keep automatic snapshots: one a day while it runs, the
// newest three kept.

const (
	labSnapshotLimit = 20
	labAutoPrefix    = "auto-"
	labAutoKeep      = 3
	labAutoEvery     = 24 * time.Hour
)

type labSnapshot struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
	Auto bool      `json:"auto"`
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

// diskDevice is the QEMU block device of a running machine's disk.
func diskDevice(vm labVM) (string, []labSnapshotInfo, error) {
	answer, err := qmp(vm.QMPPort, "query-block", nil)
	if err != nil {
		return "", nil, err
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
		return "", nil, err
	}
	for _, block := range blocks {
		if block.Inserted != nil && strings.HasSuffix(strings.ToLower(block.Inserted.File), "disk.qcow2") {
			return block.Device, block.Inserted.Image.Snapshots, nil
		}
	}
	return "", nil, errors.New("QEMU did not report the machine's disk")
}

// qemuImgSnapshot runs qemu-img on a machine's disk; only while it is off.
func (l *Lab) qemuImgSnapshot(vm labVM, args ...string) ([]byte, error) {
	engine := l.refreshEngine(false)
	if !engine.Found {
		return nil, errors.New("QEMU is not installed")
	}
	command := exec.Command(qemuImgFor(engine.Path), append(args, filepath.Join(l.vmDir(vm.ID), "disk.qcow2"))...)
	command.SysProcAttr = hiddenProcess()
	output, err := command.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("qemu-img: %s", strings.TrimSpace(string(output)))
	}
	return output, nil
}

func (l *Lab) snapshots(id string) ([]labSnapshot, error) {
	vm, err := l.machine(id)
	if err != nil {
		return nil, err
	}
	if l.running(vm) {
		_, infos, err := diskDevice(vm)
		return snapshotsFrom(infos), err
	}
	// -U: reading the table must not wait on a lock.
	output, err := l.qemuImgSnapshot(vm, "info", "--output=json", "-U")
	if err != nil {
		return nil, err
	}
	var info struct {
		Snapshots []labSnapshotInfo `json:"snapshots"`
	}
	if err := json.Unmarshal(output, &info); err != nil {
		return nil, err
	}
	return snapshotsFrom(info.Snapshots), nil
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

func (l *Lab) takeSnapshot(id, name string) error {
	name = strings.TrimSpace(name)
	if err := checkSnapshotName(name); err != nil {
		return err
	}
	return l.snapshotNow(id, name)
}

// snapshotNow takes a snapshot under a name already checked.
func (l *Lab) snapshotNow(id, name string) error {
	if !l.claim(id, "taking a snapshot") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	// A snapshot keeps old blocks, so the disk file grows from here on.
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
		_, err := l.qemuImgSnapshot(vm, "snapshot", "-c", name)
		return err
	}
	device, _, err := diskDevice(vm)
	if err != nil {
		return err
	}
	// Frozen filesystems make the snapshot consistent; without the agent it
	// is what a sudden power cut would leave, which journaling recovers.
	if _, err := guestAgent(vm.AgentPort, "guest-fsfreeze-freeze", nil, 20*time.Second); err == nil {
		defer func() { _, _ = guestAgent(vm.AgentPort, "guest-fsfreeze-thaw", nil, 20*time.Second) }()
	}
	_, err = qmp(vm.QMPPort, "blockdev-snapshot-internal-sync", map[string]any{"device": device, "name": name})
	return err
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
		_, err := l.qemuImgSnapshot(vm, "snapshot", "-d", name)
		return err
	}
	device, _, err := diskDevice(vm)
	if err != nil {
		return err
	}
	_, err = qmp(vm.QMPPort, "blockdev-snapshot-delete-internal-sync", map[string]any{"device": device, "name": name})
	return err
}

// revertSnapshot puts the disk back as it was in the snapshot. What the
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
	if _, err := l.qemuImgSnapshot(vm, "snapshot", "-a", name); err != nil {
		if wasRunning {
			_ = l.updateMachine(id, func(vm *labVM) { vm.Want = "stopped" })
		}
		return err
	}
	if !wasRunning {
		return nil
	}
	if err := l.boot(id); err != nil {
		_ = l.updateMachine(id, func(vm *labVM) { vm.Want = "stopped" })
		return err
	}
	return nil
}

func (l *Lab) setAutoSnapshots(id string, on bool) error {
	return l.updateMachine(id, func(vm *labVM) { vm.AutoSnapshots = on })
}

// autoSnapshots takes the day's snapshot of running machines that keep them
// and drops the oldest automatic ones. The watchdog calls it now and then.
func (l *Lab) autoSnapshots(now time.Time) {
	for _, vm := range l.machines() {
		if !vm.AutoSnapshots || !l.running(vm) || l.isBusy(vm.ID) {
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
		if len(autos) > 0 && now.Sub(autos[len(autos)-1].At) < labAutoEvery {
			continue
		}
		if err := l.snapshotNow(vm.ID, labAutoPrefix+now.Format("20060102-1504")); err != nil {
			logf("vmlab: %s automatic snapshot: %v", vm.ID, err)
			continue
		}
		for len(autos) >= labAutoKeep {
			if err := l.deleteSnapshot(vm.ID, autos[0].Name); err != nil {
				break
			}
			autos = autos[1:]
		}
	}
}
