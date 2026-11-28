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
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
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
	// PlatformFeature is the Windows feature's state: enabled, disabled or ""
	// while not yet read. HypervisorRunning says whether Windows started a
	// hypervisor; with the feature on and no restart pending, a hypervisor that
	// is not running means Windows was told not to start one (bcdedit
	// hypervisorlaunchtype off, often left by older VMware or VirtualBox).
	PlatformFeature   string `json:"platformFeature,omitempty"`
	HypervisorRunning bool   `json:"hypervisorRunning"`
	// PlatformState sums the above up for the page: on, restart, firmware,
	// launchOff, off or unknown.
	PlatformState string `json:"platformState"`
	// Conflicts are installed programs that stop working once the hypervisor
	// platform is on (VMware Workstation before 15.5, VirtualBox before 6).
	Conflicts []string `json:"conflicts,omitempty"`
	// ProxyTun is the name of a proxy tool's virtual adapter that is up (Clash,
	// sing-box): downloads go around it, the machines' own traffic does not.
	ProxyTun string `json:"proxyTun,omitempty"`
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
	feature, hypervisor := platformProbe()
	tun, _ := labRoute()
	out := labReadiness{
		VirtFirmware:      virtualizationInFirmware(),
		PlatformPending:   !settings.PlatformEnabledAt.IsZero() && windowsStartedAt().Before(settings.PlatformEnabledAt),
		DefenderExcluded:  settings.DefenderExcluded != "" && strings.EqualFold(settings.DefenderExcluded, storage),
		Autostart:         autostartEnabled(),
		Laptop:            laptop,
		LidSleeps:         lidSleeps,
		Storage:           storage,
		PlatformFeature:   feature,
		HypervisorRunning: hypervisor,
		Conflicts:         hypervisorConflicts(),
		ProxyTun:          tun,
	}
	out.PlatformState = platformState(whpxAvailable(), out)
	return out
}

// platformState is where hardware acceleration stands and so what the page
// offers: on; restart (turned on, Windows not restarted); firmware (CPU
// virtualization is off in the BIOS/UEFI, which only the person can change);
// launchOff (the feature is on but Windows starts no hypervisor); off (the
// feature is off); unknown (not read yet).
func platformState(whpx bool, r labReadiness) string {
	switch {
	case whpx:
		return "on"
	case r.PlatformPending:
		return "restart"
	case !r.VirtFirmware && !r.HypervisorRunning:
		return "firmware"
	case r.PlatformFeature == "enabled":
		// The feature is on but no hypervisor answers: Windows was told not to
		// start one, or something else holds it.
		return "launchOff"
	case r.PlatformFeature == "disabled":
		return "off"
	}
	return "unknown"
}

var (
	platformProbeMu      sync.Mutex
	platformProbeAt      time.Time
	platformProbeRunning bool
	platformFeature      string
	platformHypervisor   bool
)

// platformProbe is the feature's state and whether a hypervisor runs, read by
// PowerShell in the background (it takes a second or two) at most once a
// minute; the last answer is returned at once.
func platformProbe() (feature string, hypervisor bool) {
	platformProbeMu.Lock()
	defer platformProbeMu.Unlock()
	if !platformProbeRunning && time.Since(platformProbeAt) > time.Minute {
		platformProbeRunning = true
		go func() {
			feature, hypervisor, err := readPlatform()
			platformProbeMu.Lock()
			defer platformProbeMu.Unlock()
			platformProbeRunning, platformProbeAt = false, time.Now()
			if err == nil {
				platformFeature, platformHypervisor = feature, hypervisor
			}
		}()
	}
	return platformFeature, platformHypervisor
}

// refreshPlatformProbe makes the next readiness read the state again.
func refreshPlatformProbe() {
	platformProbeMu.Lock()
	platformProbeAt = time.Time{}
	platformProbeMu.Unlock()
}

func readPlatform() (feature string, hypervisor bool, err error) {
	script := `$f=(Get-CimInstance Win32_OptionalFeature -Filter "Name='HypervisorPlatform'").InstallState; $h=(Get-CimInstance Win32_ComputerSystem).HypervisorPresent; "$f|$h"`
	powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePSCommand(script))
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	output, err := command.Output()
	if err != nil {
		return "", false, err
	}
	return parsePlatform(string(output))
}

// parsePlatform reads "InstallState|HypervisorPresent": 1 is enabled, 2 and
// 3 are disabled and absent.
func parsePlatform(output string) (feature string, hypervisor bool, err error) {
	state, present, ok := strings.Cut(strings.TrimSpace(output), "|")
	if !ok {
		return "", false, errors.New("unexpected answer: " + output)
	}
	switch strings.TrimSpace(state) {
	case "1":
		feature = "enabled"
	case "2", "3":
		feature = "disabled"
	}
	return feature, strings.EqualFold(strings.TrimSpace(present), "True"), nil
}

// hypervisorConflicts lists installed programs too old to run beside the
// Windows hypervisor.
func hypervisorConflicts() []string {
	var out []string
	for _, product := range []struct{ key, name string }{
		{`SOFTWARE\WOW6432Node\VMware, Inc.\VMware Workstation`, "VMware Workstation"},
		{`SOFTWARE\WOW6432Node\VMware, Inc.\VMware Player`, "VMware Player"},
	} {
		if version := registryString(product.key, "ProductVersion"); version != "" && versionBefore(version, 15, 5) {
			out = append(out, product.name+" "+version)
		}
	}
	if version := registryString(`SOFTWARE\Oracle\VirtualBox`, "Version"); version != "" && versionBefore(version, 6, 0) {
		out = append(out, "VirtualBox "+version)
	}
	return out
}

func registryString(path, name string) string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, _ := key.GetStringValue(name)
	return value
}

// versionBefore says whether a dotted version is older than major.minor.
func versionBefore(version string, major, minor int) bool {
	parts := strings.SplitN(version, ".", 3)
	got, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	gotMinor := 0
	if len(parts) > 1 {
		gotMinor, _ = strconv.Atoi(parts[1])
	}
	return got < major || (got == major && gotMinor < minor)
}

// enablePlatform turns on the Windows Hypervisor Platform feature and, when
// Windows was told not to start a hypervisor (bcdedit hypervisorlaunchtype
// off), lets it start one again. Both run under one administrator prompt;
// DISM's output is kept in the lab's log folder for when it fails.
func (l *Lab) enablePlatform() (*labJob, error) {
	return l.startJob("setup", "setup:platform", "Turning on the Windows Hypervisor Platform", func(ctx context.Context, job *labJob) error {
		l.report(job, 0.05, "Turning on the Windows Hypervisor Platform (approve the Windows prompt)")
		logDir := filepath.Join(l.root, "logs")
		_ = os.MkdirAll(logDir, 0o700)
		logPath := filepath.Join(logDir, "hypervisor-platform.log")
		_ = os.Remove(logPath)
		powershell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		code, err := runElevatedTicking(ctx, powershell, "-NoProfile -NonInteractive -WindowStyle Hidden -EncodedCommand "+encodePSCommand(platformScript(logPath)), func(elapsed time.Duration) {
			progress := 0.1 + 0.8*min(elapsed.Seconds()/300, 1)
			l.report(job, progress, fmt.Sprintf("Turning on the Windows Hypervisor Platform (%s; it usually takes 1 to 5 minutes)", elapsed.Round(time.Second)))
		})
		refreshPlatformProbe()
		if err != nil {
			return err
		}
		launch := ""
		if data, readErr := os.ReadFile(logPath); readErr == nil {
			launch = platformLogValue(string(data), "launch")
		}
		// 3010: done, Windows must restart.
		if code != 0 && code != 3010 {
			logf("vmlab: DISM exit %#x, log %s", code, logPath)
			return dismError(code)
		}
		if launch == "2" {
			return errors.New("the feature is on, but Windows did not take the setting that starts the hypervisor; run as administrator: bcdedit /set {current} hypervisorlaunchtype auto")
		}
		l.mu.Lock()
		l.settings.PlatformEnabledAt = time.Now()
		l.mu.Unlock()
		return l.saveSettings()
	})
}

// platformScript turns the feature on and sets the hypervisor to start with
// Windows when it was set not to, writing what happened to logPath.
func platformScript(logPath string) string {
	quoted := "'" + strings.ReplaceAll(logPath, "'", "''") + "'"
	return strings.Join([]string{
		"$sys = Join-Path $env:SystemRoot 'System32'",
		"$out = & (Join-Path $sys 'dism.exe') /online /enable-feature /featurename:HypervisorPlatform /all /norestart /quiet 2>&1 | Out-String",
		"$code = $LASTEXITCODE",
		"$bcd = & (Join-Path $sys 'bcdedit.exe') /enum '{current}' 2>&1 | Out-String",
		"$launch = 0",
		"if ($bcd -match 'hypervisorlaunchtype\\s+Off') { & (Join-Path $sys 'bcdedit.exe') /set '{current}' hypervisorlaunchtype auto | Out-Null; if ($LASTEXITCODE -eq 0) { $launch = 1 } else { $launch = 2 } }",
		"\"dism=$code\" | Out-File -Encoding utf8 " + quoted,
		"\"launch=$launch\" | Out-File -Append -Encoding utf8 " + quoted,
		"$out | Out-File -Append -Encoding utf8 " + quoted,
		"exit $code",
	}, "; ")
}

// platformLogValue reads "name=value" from the script's log.
func platformLogValue(log, name string) string {
	for _, line := range strings.Split(strings.TrimPrefix(log, "\ufeff"), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(strings.TrimPrefix(line, "\ufeff")), name+"="); ok {
			return value
		}
	}
	return ""
}

// dismError says why DISM did not turn the feature on, for the codes people
// meet; the page shows each in the person's language.
func dismError(code uint32) error {
	reasons := map[uint32]string{
		0x800F0922: "Windows has an update or restart pending, or could not finish changing its features; restart Windows, let updates finish, and try again",
		0x800F081F: "Windows cannot find the files this feature needs; run Windows Update, or turn it on in Turn Windows features on or off",
		0x800F0950: "Windows cannot find the files this feature needs; run Windows Update, or turn it on in Turn Windows features on or off",
		0x800F080C: "this version of Windows has no Windows Hypervisor Platform (it needs Windows 10 version 1803 or later)",
		0x800F0831: "an update this feature builds on is missing; run Windows Update and try again",
		0x800F0902: "Windows is busy installing something else; wait for it to finish and try again",
		0x80070005: "Windows refused the change; a policy or security software may block it",
		0x80070422: "the Windows Update or Windows Modules Installer service is turned off; turn it on and try again",
	}
	reason, ok := reasons[code]
	if !ok {
		reason = "try Turn Windows features on or off"
	}
	return fmt.Errorf("DISM could not turn it on: %s (error 0x%08X)", reason, code)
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
