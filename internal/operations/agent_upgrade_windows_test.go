//go:build windows

package operations

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The worker runs for real against a stand-in service: PowerShell functions
// take the place of the service cmdlets, and it works on temporary folders.
func TestWindowsAgentUpgradeWorkerHealsItself(t *testing.T) {
	const stubs = `
function Start-Sleep { param($Seconds) }
function Get-Service { param($Name) $o = New-Object PSObject -Property @{ Status = $(if ($global:up) { 'Running' } else { 'Stopped' }) }; $o | Add-Member ScriptMethod WaitForStatus { param($a, $b) } ; $o }
function Start-Service { param($Name, $ErrorAction) $global:up = ([IO.File]::ReadAllText(__BIN__)) -notlike '*crash*' }
function Stop-Service { param($Name, [switch]$Force, [switch]$NoWait, $ErrorAction) $global:up = $false }
function Stop-Process { throw "not here" }
function Get-CimInstance { throw "not here" }
function Unregister-ScheduledTask { param($TaskName, [switch]$Confirm, $ErrorAction) }
`
	for _, test := range []struct {
		name, current, previous, offered, want, status string
		swap                                           bool
	}{
		{name: "upgrades", current: "old", offered: "new", want: "new", status: "done|"},
		{name: "download is not the release", current: "old", offered: "other", want: "old", status: "failed|"},
		{name: "new version crashes", current: "old", offered: "crash", want: "old", status: "restored|"},
		{name: "interrupted swap", current: "ne", previous: "old", offered: "new", want: "new", status: "done|", swap: true},
		{name: "interrupted swap, panel gone", current: "ne", previous: "old", offered: "", want: "old", status: "failed|", swap: true},
		{name: "already there", current: "new", offered: "new", want: "new", status: "done|"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if test.offered == "" {
					w.WriteHeader(http.StatusBadGateway)
				}
				_, _ = w.Write([]byte(test.offered))
			}))
			defer server.Close()
			root := t.TempDir()
			dir, data := filepath.Join(root, "pf", "ServerPanel", "Agent"), filepath.Join(root, "pd", "ServerPanel", "Agent")
			_, _ = os.MkdirAll(dir, 0o755), os.MkdirAll(data, 0o755)
			write := func(path, text string) {
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			bin := filepath.Join(dir, "server-panel-agent.exe")
			write(bin, test.current)
			if test.previous != "" {
				write(filepath.Join(dir, "server-panel-agent.previous.exe"), test.previous)
			}
			if test.swap {
				write(filepath.Join(dir, "server-panel-agent.previous.exe.swap"), "")
			}
			write(filepath.Join(data, "config.json"), `{"panelUrl":"`+server.URL+`"}`)
			release := "new"
			if test.offered == "crash" {
				release = "crash"
			}
			sum := sha256.Sum256([]byte(release))
			worker, err := WindowsAgentUpgradeWorker(protocol.OperationRequest{Action: "upgrade", Name: hex.EncodeToString(sum[:])})
			if err != nil {
				t.Fatal(err)
			}
			worker = strings.ReplaceAll(worker, `& (Join-Path $env:SystemRoot 'System32\sc.exe')`, "Write-Output")
			// Windows sets ProgramFiles anew for every process, so the folders are
			// written into the script: it must never reach this machine's Agent.
			quote := func(path string) string { return "'" + strings.ReplaceAll(path, "'", "''") + "'" }
			text := stubs + strings.NewReplacer("$env:ProgramFiles", quote(filepath.Join(root, "pf")), "$env:ProgramData", quote(filepath.Join(root, "pd"))).Replace(worker)
			text = strings.ReplaceAll(text, "__BIN__", quote(bin))
			if strings.Contains(text, "$env:Program") || strings.Contains(text, "sc.exe") {
				t.Fatal("the worker would reach this machine's own Agent")
			}
			script := filepath.Join(root, "worker.ps1")
			write(script, string(rune(0xFEFF))+"$global:up = $true;"+text)
			command := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script)
			output, _ := command.CombinedOutput()
			got, _ := os.ReadFile(bin)
			status, _ := os.ReadFile(filepath.Join(data, "agent-upgrade.status"))
			log, _ := os.ReadFile(filepath.Join(data, "agent-upgrade.log"))
			if string(got) != test.want || !strings.HasPrefix(string(status), test.status) {
				t.Fatalf("binary %q, status %q\n%s\n%s", got, status, log, output)
			}
		})
	}
}
