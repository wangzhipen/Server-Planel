//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A machine's settings can change after it is made: its name, CPUs, memory,
// a bigger disk and its password. CPUs and memory apply at the next start; a
// disk grows at once, also while running; a name and a password reach the
// system inside over SSH when it runs, and through the seed when it next
// boots (cloud-init sets the hostname from the seed on every boot).

type labConfigRequest struct {
	Name     string `json:"name,omitempty"`
	CPUs     int    `json:"cpus,omitempty"`
	MemoryMB int    `json:"memoryMb,omitempty"`
	DiskGB   int    `json:"diskGb,omitempty"`
	// Autostart, when given, sets whether the machine starts with the computer.
	Autostart *bool `json:"autostart,omitempty"`
	// Group and Note, when given, replace the machine's group and note.
	Group *string `json:"group,omitempty"`
	Note  *string `json:"note,omitempty"`
}

func hashIfSet(password string) string {
	if password == "" {
		return ""
	}
	return hashPassword(password)
}

// writeSeed writes the machine's first-boot settings. agentCommand runs on
// first boot only; rewriting a seed later passes "".
func (l *Lab) writeSeed(vm labVM, agentCommand string) error {
	image, ok := labImageByID(vm.ImageID)
	if !ok {
		return errors.New("unknown image")
	}
	publicKey, err := l.publicKey()
	if err != nil {
		return err
	}
	iso, err := seedISO("cidata", map[string][]byte{
		"meta-data": []byte(labMetaData(vm)),
		"user-data": []byte(labUserData(vm, image, publicKey, vm.PasswordHash, agentCommand)),
	}, time.Now())
	if err != nil {
		return err
	}
	path := filepath.Join(l.vmDir(vm.ID), "seed.iso")
	// QEMU holds the seed open while it runs: write beside it and swap; if
	// the swap is refused, the next start makes it (pendingSeed).
	if err := os.WriteFile(path+".new", iso, 0o600); err != nil {
		return err
	}
	_ = os.Rename(path+".new", path)
	return nil
}

// pendingSeed puts a seed written while the machine ran in place, before
// QEMU opens it again.
func pendingSeed(dir string) {
	path := filepath.Join(dir, "seed.iso")
	if _, err := os.Stat(path + ".new"); err == nil {
		if err := os.Rename(path+".new", path); err != nil {
			logf("vmlab: new seed for %s: %v", dir, err)
		}
	}
}

// reconfigure changes what request names (zero values stay) and says what
// still has to happen for it to apply.
func (l *Lab) reconfigure(id string, request labConfigRequest) ([]string, error) {
	if !l.claim(id, "changing settings") {
		return nil, errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return nil, err
	}
	engine := l.refreshEngine(false)
	running := l.running(vm)
	var notes []string
	switch {
	case request.Name != "" && !labNamePattern.MatchString(request.Name):
		return nil, errors.New("the name must start with a letter and use 2 to 31 lowercase letters, digits or -")
	case request.CPUs != 0 && (request.CPUs < 1 || request.CPUs > engine.CPUs):
		return nil, fmt.Errorf("CPUs must be between 1 and %d (this computer's logical processors)", engine.CPUs)
	case request.MemoryMB != 0 && (request.MemoryMB < 512 || (engine.MemoryMB > 0 && int64(request.MemoryMB) > engine.MemoryMB-1024)):
		return nil, fmt.Errorf("memory must be at least 512 MB and leave 1 GB to Windows (at most %d MB here)", engine.MemoryMB-1024)
	case request.DiskGB != 0 && request.DiskGB < vm.DiskGB:
		return nil, errors.New("a disk can only grow: the system inside would lose what is past the new end")
	case request.DiskGB > 2048:
		return nil, errors.New("a disk can be at most 2048 GB")
	case request.Group != nil && (utf8.RuneCountInString(*request.Group) > 40 || strings.ContainsAny(*request.Group, "\r\n\t")):
		return nil, errors.New("a group name is at most 40 characters on one line")
	case request.Note != nil && utf8.RuneCountInString(*request.Note) > 500:
		return nil, errors.New("a note is at most 500 characters")
	}
	if request.Name != "" && request.Name != vm.Name {
		for _, other := range l.machines() {
			if other.ID != vm.ID && other.Name == request.Name {
				return nil, errors.New("a machine with this name already exists")
			}
		}
	}

	if request.DiskGB > vm.DiskGB {
		if err := l.growDisk(vm, request.DiskGB, running); err != nil {
			return nil, err
		}
		vm.DiskGB = request.DiskGB
		_ = l.updateMachine(id, func(saved *labVM) { saved.DiskGB = request.DiskGB })
		if running {
			if _, err := l.runSSH(context.Background(), vm, "sudo cloud-init single --name growpart --frequency always >/dev/null 2>&1; sudo cloud-init single --name resizefs --frequency always >/dev/null 2>&1; df -BG --output=size / | tail -1", time.Minute); err != nil {
				notes = append(notes, "the system inside uses the new space after a restart")
			}
		}
	}
	renamed := request.Name != "" && request.Name != vm.Name
	if err := l.updateMachine(id, func(saved *labVM) {
		if renamed {
			saved.Name = request.Name
		}
		if request.Autostart != nil {
			saved.Autostart = *request.Autostart
		}
		if request.Group != nil {
			saved.Group = strings.TrimSpace(*request.Group)
		}
		if request.Note != nil {
			saved.Note = strings.TrimSpace(*request.Note)
		}
		if request.CPUs != 0 && request.CPUs != saved.CPUs {
			saved.CPUs, saved.RestartNeeded = request.CPUs, saved.RestartNeeded || running
		}
		if request.MemoryMB != 0 && request.MemoryMB != saved.MemoryMB {
			saved.MemoryMB, saved.RestartNeeded = request.MemoryMB, saved.RestartNeeded || running
		}
	}); err != nil {
		return nil, err
	}
	if renamed {
		vm, _ = l.machine(id)
		if err := l.writeSeed(vm, ""); err != nil {
			notes = append(notes, err.Error())
		}
		if running {
			if _, err := l.runSSH(context.Background(), vm, "sudo hostnamectl set-hostname "+shellQuote(vm.Name), time.Minute); err != nil {
				notes = append(notes, "the system inside takes the new name after a restart")
			}
		}
	}
	if vm, _ := l.machine(id); vm.RestartNeeded {
		notes = append(notes, "CPUs and memory change at the next start")
	}
	return notes, nil
}

// growDisk makes the disk diskGB: live through QEMU when running, else with
// qemu-img. Snapshots keep their own size.
func (l *Lab) growDisk(vm labVM, diskGB int, running bool) error {
	if free := diskFreeMB(l.storage()); free > 0 && free < labSnapshotMinFreeMB {
		return fmt.Errorf("the disk holding the lab has only %d MB free", free)
	}
	if running {
		device, _, err := diskDevice(vm)
		if err != nil {
			return err
		}
		_, err = qmp(vm.QMPPort, "block_resize", map[string]any{"device": device, "size": int64(diskGB) << 30})
		return err
	}
	engine := l.refreshEngine(false)
	if !engine.Found {
		return errors.New("QEMU is not installed")
	}
	command := exec.Command(qemuImgFor(engine.Path), "resize", filepath.Join(l.vmDir(vm.ID), "disk.qcow2"), strconv.Itoa(diskGB)+"G")
	command.SysProcAttr = hiddenProcess()
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("qemu-img: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

// setPassword gives the machine's user a new password, or turns password
// login on. The system inside must be running: it is set there over SSH.
func (l *Lab) setPassword(id, password string) error {
	switch {
	case len(password) < 8:
		return errors.New("a password must have at least 8 characters")
	case len(password) > 128 || strings.ContainsAny(password, "\r\n\x00"):
		return errors.New("the password must be one line of at most 128 characters")
	}
	if !l.claim(id, "changing the password") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if !l.running(vm) {
		return errors.New("start the machine first: the password is set inside it")
	}
	hash := hashPassword(password)
	// chpasswd -e takes the hash; password logins over SSH are turned on in
	// case the machine was made without a password.
	script := "echo " + shellQuote(vm.Username+":"+hash) + " | sudo chpasswd -e && " +
		"sudo sed -i 's/^PasswordAuthentication no/PasswordAuthentication yes/' /etc/ssh/sshd_config /etc/ssh/sshd_config.d/*.conf 2>/dev/null; " +
		"sudo systemctl reload ssh 2>/dev/null || sudo systemctl reload sshd 2>/dev/null; true"
	if output, err := l.runSSH(context.Background(), vm, script, time.Minute); err != nil {
		return fmt.Errorf("could not set it inside the machine: %v %s", err, clip(output, 200))
	}
	if err := l.updateMachine(id, func(saved *labVM) { saved.Password, saved.PasswordHash = true, hash }); err != nil {
		return err
	}
	vm, _ = l.machine(id)
	return l.writeSeed(vm, "")
}
