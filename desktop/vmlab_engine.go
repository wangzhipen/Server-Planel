//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The lab runs machines with QEMU, the open-source emulator, accelerated by
// the Windows Hypervisor Platform (WHPX) where it is turned on. WHPX works on
// every Windows edition, Home included, which Hyper-V does not. Without it
// QEMU still runs machines in software, much more slowly, and the lab says so.
//
// The lab uses QEMU from the QEMU pack (vmlab_qemupack.go) or one already
// installed; failing both it installs the official Windows build
// (qemu.weilnetz.de, linked from qemu.org) at a pinned version whose published
// SHA-512 is checked before it runs.
//
// qemu.weilnetz.de keeps only the last few builds in /w64/ and moves older
// ones into a folder per year (/w64/2026/), where they stay. The pinned build
// is fetched from its year folder first, which does not move, and from /w64/
// as long as it is still there (qemu_installer_source_test.go checks both
// against the published checksum).

const (
	qemuInstallerVersion = "20260811"
	qemuInstallerURL     = "https://qemu.weilnetz.de/w64/" + qemuInstallerYear + "/qemu-w64-setup-" + qemuInstallerVersion + ".exe"
	qemuInstallerYear    = "2026"
	qemuInstallerSHA512  = "5bcf9eed634e8575a37b74f445af41a2fe4106da512d0c30c368301d4c105037fdfab40a5287367a28a957624cddebbc8c07e16c88ab6634f554cdf3d16bf543"
	qemuInstallerSizeMB  = 197
)

// qemuInstallerSources are the places the pinned installer is fetched from,
// in order.
func qemuInstallerSources() []string {
	return []string{qemuInstallerURL, "https://qemu.weilnetz.de/w64/qemu-w64-setup-" + qemuInstallerVersion + ".exe"}
}

type labEngine struct {
	Found     bool   `json:"found"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	WHPX      bool   `json:"whpx"`       // the Windows Hypervisor Platform is on
	Accel     string `json:"accel"`      // what machines will run with: whpx or tcg
	CPUs      int    `json:"cpus"`       // logical processors on this computer
	MemoryMB  int64  `json:"memoryMb"`   // physical memory
	FreeMB    int64  `json:"freeMb"`     // memory free right now
	DiskFree  int64  `json:"diskFreeMb"` // free space where the lab keeps its disks
	InstallMB int    `json:"installerMb"`
}

// qemuCandidates are the places a QEMU install is looked for, in order.
func qemuCandidates(configured string) []string {
	var out []string
	if configured != "" {
		out = append(out, configured)
	}
	out = append(out, filepath.Join(labQEMUDir(), "qemu-system-x86_64.exe"))
	for _, base := range []string{os.Getenv("ProgramW6432"), os.Getenv("ProgramFiles"), `C:\Program Files`} {
		if base != "" {
			out = append(out, filepath.Join(base, "qemu", "qemu-system-x86_64.exe"))
		}
	}
	if found, err := exec.LookPath("qemu-system-x86_64.exe"); err == nil {
		out = append(out, found)
	}
	return out
}

func findQEMU(configured string) (string, bool) {
	for _, candidate := range qemuCandidates(configured) {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			if _, err := os.Stat(qemuImgFor(candidate)); err == nil {
				return candidate, true
			}
		}
	}
	return "", false
}

func qemuImgFor(system string) string {
	return filepath.Join(filepath.Dir(system), "qemu-img.exe")
}

// qemuVersion is the first line of --version, e.g. "QEMU emulator version 10.1.0".
func qemuVersion(system string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, system, "--version")
	command.SysProcAttr = hiddenProcess()
	output, err := command.Output()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "QEMU emulator version"))
}

// whpxAvailable asks the hypervisor platform itself whether a hypervisor is
// present. The library exists only when the Windows feature is turned on.
func whpxAvailable() bool {
	library := windows.NewLazySystemDLL("WinHvPlatform.dll")
	if library.Load() != nil {
		return false
	}
	capability := library.NewProc("WHvGetCapability")
	if capability.Find() != nil {
		return false
	}
	var present, written uint32
	// WHvCapabilityCodeHypervisorPresent = 0
	result, _, _ := capability.Call(0, uintptr(unsafe.Pointer(&present)), unsafe.Sizeof(present), uintptr(unsafe.Pointer(&written)))
	return result == 0 && present != 0
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var procGlobalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func physicalMemory() (totalMB, freeMB int64) {
	status := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if result, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status))); result == 0 {
		return 0, 0
	}
	return int64(status.TotalPhys >> 20), int64(status.AvailPhys >> 20)
}

func diskFreeMB(path string) int64 {
	var free, total, totalFree uint64
	pointer, err := windows.UTF16PtrFromString(path)
	if err != nil || windows.GetDiskFreeSpaceEx(pointer, &free, &total, &totalFree) != nil {
		return 0
	}
	return int64(free >> 20)
}

type shellExecuteInfo struct {
	size        uint32
	mask        uint32
	window      uintptr
	verb        *uint16
	file        *uint16
	parameters  *uint16
	directory   *uint16
	show        int32
	instance    uintptr
	idList      uintptr
	class       *uint16
	classKey    uintptr
	hotKey      uint32
	iconMonitor uintptr
	process     windows.Handle
}

var procShellExecuteExW = shell32.NewProc("ShellExecuteExW")

// runElevated starts a program through Windows' elevation prompt and waits
// for it. The person approves (or refuses) the prompt; nothing here bypasses it.
func runElevated(ctx context.Context, program, parameters string) error {
	code, err := runElevatedCode(ctx, program, parameters)
	if err == nil && code != 0 {
		return fmt.Errorf("%s stopped with exit code %d", filepath.Base(program), code)
	}
	return err
}

// runElevatedCode is runElevated that leaves the exit code to the caller.
func runElevatedCode(ctx context.Context, program, parameters string) (uint32, error) {
	return runElevatedTicking(ctx, program, parameters, nil)
}

// runElevatedTicking is runElevatedCode that calls tick about every two
// seconds while the program runs, with how long it has run.
func runElevatedTicking(ctx context.Context, program, parameters string, tick func(time.Duration)) (uint32, error) {
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(program)
	if err != nil {
		return 0, err
	}
	args, _ := windows.UTF16PtrFromString(parameters)
	info := shellExecuteInfo{mask: 0x40 /* SEE_MASK_NOCLOSEPROCESS */, verb: verb, file: file, parameters: args, show: 0}
	info.size = uint32(unsafe.Sizeof(info))
	if result, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info))); result == 0 {
		if errors.Is(callErr, windows.ERROR_CANCELLED) {
			return 0, errors.New("it was not allowed at the Windows administrator prompt")
		}
		// Administrator prompts turned off by policy, or an account that may not
		// elevate at all.
		if errors.Is(callErr, windows.ERROR_ACCESS_DENIED) || errors.Is(callErr, windows.ERROR_ELEVATION_REQUIRED) {
			return 0, errors.New("Windows did not show the administrator prompt; this account or a policy does not allow it")
		}
		return 0, fmt.Errorf("Windows could not start it as administrator: %w", callErr)
	}
	if info.process == 0 {
		return 0, nil
	}
	defer windows.CloseHandle(info.process)
	began, lastTick := time.Now(), time.Now()
	for {
		event, err := windows.WaitForSingleObject(info.process, 500)
		if err != nil {
			return 0, err
		}
		if tick != nil && time.Since(lastTick) >= 2*time.Second {
			lastTick = time.Now()
			tick(time.Since(began))
		}
		if event == windows.WAIT_OBJECT_0 {
			var code uint32
			_ = windows.GetExitCodeProcess(info.process, &code)
			return code, nil
		}
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
	}
}
