package trial

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// HostGuardKind identifies a change category that can cut the panel off from
// the managed host and therefore requires a host-side auto-rollback timer.
type HostGuardKind string

const (
	HostGuardFirewall    HostGuardKind = "firewall"
	HostGuardSSH         HostGuardKind = "ssh"
	HostGuardNetwork     HostGuardKind = "network"
	HostGuardAgentConfig HostGuardKind = "agent-config"
)

const (
	DefaultHostGuardSeconds = 120
	MinHostGuardSeconds     = 30
	MaxHostGuardSeconds     = 600
)

var (
	hostGuardIDRe      = regexp.MustCompile(`^[A-Za-z0-9._-]{4,64}$`)
	hostGuardServiceRe = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
)

// HostGuardSpec describes a host-side anti-lockout rollback guard (O1/F2).
type HostGuardSpec struct {
	ID            string        `json:"id"`
	Kind          HostGuardKind `json:"kind"`
	OS            string        `json:"os"` // linux | windows
	TimeoutSecond int           `json:"timeoutSecond"`
	TargetPath    string        `json:"targetPath,omitempty"` // for ssh / network / agent-config
	ServiceName   string        `json:"serviceName,omitempty"`
}

// Validate checks bounds and prevents shell/PowerShell metacharacter injection.
func (s *HostGuardSpec) Validate() error {
	if !hostGuardIDRe.MatchString(strings.TrimSpace(s.ID)) {
		return errors.New("invalid host guard id")
	}
	switch s.Kind {
	case HostGuardFirewall, HostGuardSSH, HostGuardNetwork, HostGuardAgentConfig:
	default:
		return fmt.Errorf("unsupported host guard kind %q", s.Kind)
	}
	if s.OS == "" {
		s.OS = "linux"
	}
	s.OS = strings.ToLower(strings.TrimSpace(s.OS))
	if s.OS != "linux" && s.OS != "windows" {
		return fmt.Errorf("unsupported host guard os %q", s.OS)
	}
	if s.TimeoutSecond == 0 {
		s.TimeoutSecond = DefaultHostGuardSeconds
	}
	if s.TimeoutSecond < MinHostGuardSeconds || s.TimeoutSecond > MaxHostGuardSeconds {
		return fmt.Errorf("timeoutSecond must be between %d and %d", MinHostGuardSeconds, MaxHostGuardSeconds)
	}
	if s.TargetPath != "" {
		if strings.ContainsAny(s.TargetPath, "\r\n;&|`$<>'\"") {
			return errors.New("invalid characters in targetPath")
		}
		if s.OS == "linux" && !strings.HasPrefix(path.Clean(s.TargetPath), "/") {
			return errors.New("linux targetPath must be absolute")
		}
	}
	if s.ServiceName != "" && !hostGuardServiceRe.MatchString(s.ServiceName) {
		return errors.New("invalid serviceName")
	}
	return nil
}

// RenderHostGuardScript renders a self-contained host-side anti-lockout helper
// script (POSIX sh for Linux, PowerShell for Windows) supporting `arm`,
// `confirm`, `revert`, and `status`. If the panel loses connectivity before
// `confirm` is called, the detached timer automatically restores the snapshot.
func RenderHostGuardScript(spec HostGuardSpec) (string, error) {
	if err := spec.Validate(); err != nil {
		return "", err
	}
	if spec.OS == "windows" {
		return renderWindowsHostGuard(spec), nil
	}
	return renderLinuxHostGuard(spec), nil
}

func renderLinuxHostGuard(spec HostGuardSpec) string {
	targetPath := spec.TargetPath
	serviceName := spec.ServiceName
	switch spec.Kind {
	case HostGuardSSH:
		if targetPath == "" {
			targetPath = "/etc/ssh/sshd_config"
		}
		if serviceName == "" {
			serviceName = "sshd"
		}
	case HostGuardNetwork:
		if targetPath == "" {
			targetPath = "/etc/netplan"
		}
	case HostGuardAgentConfig:
		if targetPath == "" {
			targetPath = "/etc/server-panel-agent/config.yaml"
		}
		if serviceName == "" {
			serviceName = "server-panel-agent"
		}
	}

	var snapshotBlock, restoreBlock string
	switch spec.Kind {
	case HostGuardFirewall:
		snapshotBlock = `  if command -v nft >/dev/null 2>&1; then
    nft list ruleset >"$STATE_DIR/nft.rules" 2>/dev/null || true
    echo "nft" >"$STATE_DIR/backend"
  elif command -v iptables-save >/dev/null 2>&1; then
    iptables-save >"$STATE_DIR/iptables.rules" 2>/dev/null || true
    echo "iptables" >"$STATE_DIR/backend"
  elif command -v ufw >/dev/null 2>&1; then
    cp -a /etc/ufw "$STATE_DIR/ufw" 2>/dev/null || true
    echo "ufw" >"$STATE_DIR/backend"
  fi`
		restoreBlock = `  BACKEND="$(cat "$STATE_DIR/backend" 2>/dev/null || true)"
  case "$BACKEND" in
    nft)
      [ -s "$STATE_DIR/nft.rules" ] && { nft flush ruleset; nft -f "$STATE_DIR/nft.rules"; } || true
      ;;
    iptables)
      [ -s "$STATE_DIR/iptables.rules" ] && iptables-restore <"$STATE_DIR/iptables.rules" || true
      ;;
    ufw)
      [ -d "$STATE_DIR/ufw" ] && { cp -a "$STATE_DIR/ufw/." /etc/ufw/; ufw reload >/dev/null 2>&1 || true; }
      ;;
  esac`
	case HostGuardSSH:
		snapshotBlock = fmt.Sprintf(`  cp -a '%s' "$STATE_DIR/backup"`, targetPath)
		restoreBlock = fmt.Sprintf(`  if [ -f "$STATE_DIR/backup" ]; then
    cp -a "$STATE_DIR/backup" '%s'
    sshd -t >/dev/null 2>&1 && (systemctl reload '%s' 2>/dev/null || systemctl reload ssh 2>/dev/null || service ssh reload 2>/dev/null || true)
  fi`, targetPath, serviceName)
	case HostGuardNetwork:
		snapshotBlock = fmt.Sprintf(`  cp -a '%s' "$STATE_DIR/backup"`, targetPath)
		restoreBlock = fmt.Sprintf(`  if [ -e "$STATE_DIR/backup" ]; then
    rm -rf '%s'
    cp -a "$STATE_DIR/backup" '%s'
    if command -v netplan >/dev/null 2>&1; then
      netplan apply >/dev/null 2>&1 || true
    elif command -v nmcli >/dev/null 2>&1; then
      nmcli connection reload >/dev/null 2>&1 || true
    else
      systemctl restart networking >/dev/null 2>&1 || true
    fi
  fi`, targetPath, targetPath)
	case HostGuardAgentConfig:
		snapshotBlock = fmt.Sprintf(`  cp -a '%s' "$STATE_DIR/backup"`, targetPath)
		restoreBlock = fmt.Sprintf(`  if [ -f "$STATE_DIR/backup" ]; then
    cp -a "$STATE_DIR/backup" '%s'
    systemctl restart '%s' >/dev/null 2>&1 || service '%s' restart >/dev/null 2>&1 || true
  fi`, targetPath, serviceName, serviceName)
	}

	return fmt.Sprintf(`#!/bin/sh
# Server Panel generalized host-side anti-lockout helper (trialhelper.sh)
# Guard ID: %s | Kind: %s | Timeout: %ds
set -eu

STATE_DIR="/run/server-panel-guard/%s"
LOCK_FILE="$STATE_DIR/armed"
PID_FILE="$STATE_DIR/timer.pid"
TIMEOUT="%d"

snapshot_state() {
  mkdir -p "$STATE_DIR"
  chmod 700 "$STATE_DIR"
%s
}

restore_state() {
%s
}

case "${1:-status}" in
  arm)
    snapshot_state
    date -u +%%Y-%%m-%%dT%%H:%%M:%%SZ >"$LOCK_FILE"
    (
      sleep "$TIMEOUT"
      if [ -f "$LOCK_FILE" ]; then
        restore_state
        rm -f "$LOCK_FILE"
      fi
    ) >/dev/null 2>&1 </dev/null &
    echo "$!" >"$PID_FILE"
    echo "armed:$TIMEOUT"
    ;;
  confirm)
    rm -f "$LOCK_FILE"
    if [ -f "$PID_FILE" ]; then
      kill "$(cat "$PID_FILE")" 2>/dev/null || true
      rm -f "$PID_FILE"
    fi
    rm -rf "$STATE_DIR"
    echo "confirmed"
    ;;
  revert)
    rm -f "$LOCK_FILE"
    if [ -f "$PID_FILE" ]; then
      kill "$(cat "$PID_FILE")" 2>/dev/null || true
      rm -f "$PID_FILE"
    fi
    restore_state
    rm -rf "$STATE_DIR"
    echo "reverted"
    ;;
  status)
    if [ -f "$LOCK_FILE" ]; then
      echo "armed"
    else
      echo "idle"
    fi
    ;;
  *)
    echo "usage: $0 {arm|confirm|revert|status}" >&2
    exit 2
    ;;
esac
`, spec.ID, spec.Kind, spec.TimeoutSecond, spec.ID, spec.TimeoutSecond, snapshotBlock, restoreBlock)
}

func renderWindowsHostGuard(spec HostGuardSpec) string {
	targetPath := spec.TargetPath
	serviceName := spec.ServiceName
	switch spec.Kind {
	case HostGuardSSH:
		if targetPath == "" {
			targetPath = `C:\ProgramData\ssh\sshd_config`
		}
		if serviceName == "" {
			serviceName = "sshd"
		}
	case HostGuardAgentConfig:
		if targetPath == "" {
			targetPath = `C:\ProgramData\ServerPanelAgent\config.yaml`
		}
		if serviceName == "" {
			serviceName = "ServerPanelAgent"
		}
	}

	var snapshotBlock, restoreBlock string
	switch spec.Kind {
	case HostGuardFirewall:
		snapshotBlock = `  netsh advfirewall export "$StateDir\firewall.wfw" | Out-Null`
		restoreBlock = `  if (Test-Path "$StateDir\firewall.wfw") { netsh advfirewall import "$StateDir\firewall.wfw" | Out-Null }`
	case HostGuardNetwork:
		snapshotBlock = `  netsh interface ip dump > "$StateDir\netip.txt"`
		restoreBlock = `  if (Test-Path "$StateDir\netip.txt") { netsh exec "$StateDir\netip.txt" | Out-Null }`
	case HostGuardSSH, HostGuardAgentConfig:
		snapshotBlock = fmt.Sprintf(`  if (Test-Path '%s') { Copy-Item -Force '%s' "$StateDir\backup" }`, targetPath, targetPath)
		restoreBlock = fmt.Sprintf(`  if (Test-Path "$StateDir\backup") {
    Copy-Item -Force "$StateDir\backup" '%s'
    Restart-Service -Name '%s' -ErrorAction SilentlyContinue
  }`, targetPath, serviceName)
	}

	return fmt.Sprintf(`# Server Panel generalized host-side anti-lockout helper (trialhelper.ps1)
# Guard ID: %s | Kind: %s | Timeout: %ds
param([ValidateSet("arm","confirm","revert","status")][string]$Action = "status")
$ErrorActionPreference = "Stop"

$StateDir = Join-Path $env:ProgramData "ServerPanelGuard\%s"
$LockFile = Join-Path $StateDir "armed"
$PidFile  = Join-Path $StateDir "timer.pid"
$Timeout  = %d

function Save-Snapshot {
  New-Item -ItemType Directory -Force -Path $StateDir | Out-Null
%s
}

function Restore-Snapshot {
%s
}

switch ($Action) {
  "arm" {
    Save-Snapshot
    (Get-Date).ToUniversalTime().ToString("o") | Set-Content -Path $LockFile
    $cmd = "Start-Sleep -Seconds $Timeout; if (Test-Path '$LockFile') { & '$PSCommandPath' -Action revert }"
    $proc = Start-Process -FilePath "powershell.exe" -ArgumentList @("-NoProfile","-WindowStyle","Hidden","-Command",$cmd) -PassThru
    $proc.Id | Set-Content -Path $PidFile
    Write-Output "armed:$Timeout"
  }
  "confirm" {
    if (Test-Path $LockFile) { Remove-Item -Force $LockFile }
    if (Test-Path $PidFile) {
      $timerPid = Get-Content $PidFile -ErrorAction SilentlyContinue
      if ($timerPid) { Stop-Process -Id $timerPid -Force -ErrorAction SilentlyContinue }
    }
    Remove-Item -Recurse -Force $StateDir -ErrorAction SilentlyContinue
    Write-Output "confirmed"
  }
  "revert" {
    if (Test-Path $LockFile) { Remove-Item -Force $LockFile }
    if (Test-Path $PidFile) {
      $timerPid = Get-Content $PidFile -ErrorAction SilentlyContinue
      if ($timerPid) { Stop-Process -Id $timerPid -Force -ErrorAction SilentlyContinue }
    }
    Restore-Snapshot
    Remove-Item -Recurse -Force $StateDir -ErrorAction SilentlyContinue
    Write-Output "reverted"
  }
  "status" {
    if (Test-Path $LockFile) { Write-Output "armed" } else { Write-Output "idle" }
  }
}
`, spec.ID, spec.Kind, spec.TimeoutSecond, spec.ID, spec.TimeoutSecond, snapshotBlock, restoreBlock)
}
