//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Disks after an unclean stop (plan C14): a machine whose QEMU went away
// while it was meant to be running (power cut, the computer killed while
// asleep, a crash) may have left its qcow2 disks with leaked clusters, or
// worse. Before such a machine boots again its disks are checked; leaks
// are repaired, and a damaged disk keeps it off with what to do instead of
// booting into a corrupted file system.

const (
	labEventDiskRepaired = "disk-repaired" // leaks left by an unclean stop were repaired
	labEventDiskDamaged  = "disk-damaged"  // the disk is damaged; not started
)

// errDiskDamaged is a disk qemu-img found corrupted.
var errDiskDamaged = errors.New("the disk was damaged when the machine last stopped without shutting down; restore a snapshot, or repair it with qemu-img check -r all")

// stoppedUncleanly says whether the machine's QEMU ended while it was meant to run.
func stoppedUncleanly(vm labVM, alive bool) bool {
	return vm.Want == "running" && !alive
}

// diskCheckResult reads qemu-img check's exit code and output: 0 is a clean
// (or repaired) disk, 2 corruption, 3 leaks it could not repair; anything
// else means the check itself did not complete.
func diskCheckResult(code int, output string) (repaired bool, err error) {
	repaired = strings.Contains(output, "repaired")
	switch code {
	case 0:
		return repaired, nil
	case 3:
		// Leaked clusters waste space but lose no data: boot anyway.
		return repaired, nil
	case 2:
		return repaired, errDiskDamaged
	default:
		return repaired, fmt.Errorf("the disk check did not complete: %s", clip(strings.TrimSpace(output), 300))
	}
}

// checkDisksAfterUncleanStop checks every disk of the machine, repairing
// leaks. It returns the disks it repaired.
func checkDisksAfterUncleanStop(ctx context.Context, qemuImg string, disks []string) ([]string, error) {
	var repaired []string
	for _, disk := range disks {
		command := exec.CommandContext(ctx, qemuImg, "check", "-r", "leaks", "-f", "qcow2", disk)
		command.SysProcAttr = hiddenProcess()
		var output bytes.Buffer
		command.Stdout, command.Stderr = &output, &output
		err := command.Run()
		code := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				return repaired, explainLaunchError(err, qemuImg)
			}
			code = exit.ExitCode()
		}
		fixed, checkErr := diskCheckResult(code, output.String())
		if fixed {
			repaired = append(repaired, filepath.Base(disk))
		}
		if checkErr != nil {
			return repaired, fmt.Errorf("%s: %w", filepath.Base(disk), checkErr)
		}
	}
	return repaired, nil
}

// prepareAfterUncleanStop runs the check for a machine about to boot and
// records what it found in the machine's history.
func (l *Lab) prepareAfterUncleanStop(vm *labVM, engine labEngine) error {
	if !stoppedUncleanly(*vm, false) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	repaired, err := checkDisksAfterUncleanStop(ctx, qemuImgFor(engine.Path), l.diskFiles(*vm))
	if err != nil {
		if errors.Is(err, errDiskDamaged) {
			vm.Want = "stopped"
			vm.Event, vm.EventDetail, vm.EventAt = labEventDiskDamaged, err.Error(), time.Now()
			appendHistory(vm, labHistory{Kind: labEventDiskDamaged, Detail: err.Error(), Failed: true})
			_ = l.saveMachine(*vm)
		}
		return err
	}
	if len(repaired) > 0 {
		vm.Event, vm.EventDetail, vm.EventAt = labEventDiskRepaired, strings.Join(repaired, ", "), time.Now()
		appendHistory(vm, labHistory{Kind: labEventDiskRepaired, Detail: vm.EventDetail})
	}
	return nil
}

// explainLaunchError says when security software stopped a lab program:
// Windows reports a file it quarantined or blocked as infected, or denies
// running it.
func explainLaunchError(err error, program string) error {
	if errors.Is(err, windows.Errno(225)) || errors.Is(err, windows.Errno(226)) || errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return fmt.Errorf("security software blocked or removed %s; add the lab's Defender exclusion in Get ready, or allow %s in your antivirus, then try again (%v)", filepath.Base(program), filepath.Dir(program), err)
	}
	return err
}
