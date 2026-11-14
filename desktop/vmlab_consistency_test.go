//go:build windows

package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestStoppedUncleanly(t *testing.T) {
	if !stoppedUncleanly(labVM{Want: "running"}, false) {
		t.Fatal("a machine meant to run whose QEMU is gone stopped uncleanly")
	}
	if stoppedUncleanly(labVM{Want: "stopped"}, false) {
		t.Fatal("a machine that was shut down did not")
	}
	if stoppedUncleanly(labVM{Want: "running"}, true) {
		t.Fatal("a running machine did not")
	}
}

func TestDiskCheckResult(t *testing.T) {
	if repaired, err := diskCheckResult(0, "No errors were found on the image."); err != nil || repaired {
		t.Fatalf("a clean disk: %v %v", repaired, err)
	}
	if repaired, err := diskCheckResult(0, "The following inconsistencies were found and repaired:\n    12 leaked clusters"); err != nil || !repaired {
		t.Fatalf("repaired leaks boot normally and are reported: %v %v", repaired, err)
	}
	if _, err := diskCheckResult(3, "12 leaked clusters were found on the image."); err != nil {
		t.Fatalf("leaks that remain lose no data: %v", err)
	}
	if _, err := diskCheckResult(2, "2 errors were found on the image.\nData may be corrupted"); !errors.Is(err, errDiskDamaged) {
		t.Fatalf("corruption must keep the machine off: %v", err)
	}
	if _, err := diskCheckResult(1, "qemu-img: Could not open 'disk.qcow2': Failed to get shared \"write\" lock"); err == nil || !strings.Contains(err.Error(), "did not complete") {
		t.Fatalf("a check that did not complete must not count as clean: %v", err)
	}
}

func TestExplainLaunchErrorNamesSecuritySoftware(t *testing.T) {
	for _, cause := range []error{windows.Errno(225), windows.Errno(226), windows.ERROR_ACCESS_DENIED} {
		err := explainLaunchError(&exec.Error{Name: `C:\lab\qemu\qemu-system-x86_64.exe`, Err: cause}, `C:\lab\qemu\qemu-system-x86_64.exe`)
		if !strings.Contains(err.Error(), "security software") || !strings.Contains(err.Error(), `C:\lab\qemu`) {
			t.Fatalf("%v: %v", cause, err)
		}
	}
	other := errors.New("not enough memory")
	if explainLaunchError(other, "qemu.exe") != other {
		t.Fatal("other errors are passed through unchanged")
	}
}
