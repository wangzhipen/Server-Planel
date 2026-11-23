//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The lab's preparation list: what this computer needs before machines run
// well, each checked on its own and, where Windows allows, set up with one
// approval at the administrator prompt.
//
//   - CPU virtualization in the firmware (only the person can turn it on, in
//     the BIOS/UEFI setup);
//   - the Windows Hypervisor Platform feature, which hardware acceleration
//     needs (DISM turns it on; Windows must restart);
//   - a Microsoft Defender exclusion for the lab's folder and QEMU, so
//     scanning does not slow every disk write (optional);
//   - the client starting with Windows, so machines come back after a restart.

type labReadiness struct {
	VirtFirmware     bool   `json:"virtFirmware"`     // the CPU's virtualization is on in the firmware
	PlatformPending  bool   `json:"platformPending"`  // turned on here; Windows has not restarted since
	DefenderExcluded bool   `json:"defenderExcluded"` // excluded here, for the current folder
	Autostart        bool   `json:"autostart"`
	Laptop           bool   `json:"laptop"`
	LidSleeps        bool   `json:"lidSleeps"` // plugged in, closing the lid sleeps Windows
	Storage          string `json:"storage"`
}

var (
	procIsProcessorFeaturePresent = kernel32.NewProc("IsProcessorFeaturePresent")
	procGetTickCount64            = kernel32.NewProc("GetTickCount64")
)

// pfVirtFirmwareEnabled: virtualization is on in the firmware and available
// to Windows. Under a running hypervisor (Hyper-V) it reads false even when
// it is on, so it only matters while acceleration is unavailable.
const pfVirtFirmwareEnabled = 21

func virtualizationInFirmware() bool {
	present, _, _ := procIsProcessorFeaturePresent.Call(pfVirtFirmwareEnabled)
	return present != 0
}

func windowsStartedAt() time.Time {
	uptime, _, _ := procGetTickCount64.Call()
	return time.Now().Add(-time.Duration(uptime) * time.Millisecond)
}

func (l *Lab) readiness() labReadiness {
	l.mu.Lock()
	settings := l.settings
	l.mu.Unlock()
	storage := l.storage()
	laptop := hasBattery()
	lidSleeps := false
	if laptop {
		lidSleeps, _ = lidSleepsOnAC()
	}
	return labReadiness{
		VirtFirmware:     virtualizationInFirmware(),
		PlatformPending:  !settings.PlatformEnabledAt.IsZero() && windowsStartedAt().Before(settings.PlatformEnabledAt),
		DefenderExcluded: settings.DefenderExcluded != "" && strings.EqualFold(settings.DefenderExcluded, storage),
		Autostart:        autostartEnabled(),
		Laptop:           laptop,
		LidSleeps:        lidSleeps,
		Storage:          storage,
	}
}

// enablePlatform turns on the Windows Hypervisor Platform feature.
func (l *Lab) enablePlatform() (*labJob, error) {
	return l.startJob("setup", "setup:platform", "Turning on the Windows Hypervisor Platform", func(ctx context.Context, job *labJob) error {
		l.report(job, 0.1, "Turning on the Windows Hypervisor Platform (approve the Windows prompt)")
		dism := filepath.Join(os.Getenv("SystemRoot"), "System32", "dism.exe")
		code, err := runElevatedCode(ctx, dism, "/online /enable-feature /featurename:HypervisorPlatform /all /norestart /quiet")
		if err != nil {
			return err
		}
		// 3010: done, Windows must restart.
		if code != 0 && code != 3010 {
			return errors.New("DISM could not turn it on (exit code " + strconv.Itoa(int(code)) + "); try Turn Windows features on or off")
		}
		l.mu.Lock()
		l.settings.PlatformEnabledAt = time.Now()
		l.mu.Unlock()
		return l.saveSettings()
	})
}

// excludeFromDefender asks Microsoft Defender to skip the lab's folder and
// QEMU's processes.
func (l *Lab) excludeFromDefender() (*labJob, error) {
	storage := l.storage()
	return l.startJob("setup", "setup:defender", "Adding a Defender exclusion", func(ctx context.Context, job *labJob) error {
		l.report(job, 0.1, "Adding a Defender exclusion (approve the Windows prompt)")
		quoted := "'" + strings.ReplaceAll(storage, "'", "''") + "'"
		script := "Add-MpPreference -ExclusionPath " + quoted + " -ExclusionProcess 'qemu-system-x86_64.exe','qemu-img.exe'; exit $(if ($?) {0} else {1})"
		encoded := encodePSCommand(script)
		powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		code, err := runElevatedCode(ctx, powershell, "-NoProfile -NonInteractive -WindowStyle Hidden -EncodedCommand "+encoded)
		if err != nil {
			return err
		}
		if code != 0 {
			return errors.New("Defender did not take the exclusion; another security product or a policy may manage it")
		}
		l.mu.Lock()
		l.settings.DefenderExcluded = storage
		l.mu.Unlock()
		return l.saveSettings()
	})
}

// setClientAutostart turns the client's start with Windows on or off, the
// same way its own settings do.
func (l *Lab) setClientAutostart(on bool) error {
	if l.autostart != nil {
		return l.autostart(on)
	}
	return setAutostart(on)
}
