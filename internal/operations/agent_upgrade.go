package operations

import (
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The "agent" area upgrades a Windows Agent from the panel ("upgrade", Name =
// SHA-256 of the panel's Windows Agent). Linux Agents are upgraded over the
// host execution channel instead. The Agent writes a worker script and starts
// it detached, because stopping the service ends the Agent itself: the worker
// downloads the binary from the panel address in the Agent's own config,
// verifies the digest, swaps it in, restarts the service and restores the
// previous binary when the new one does not keep running.

var agentSHAPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validateAgentRequest(request protocol.OperationRequest) error {
	if strings.ToLower(strings.TrimSpace(request.Action)) != "upgrade" || !agentSHAPattern.MatchString(request.Name) {
		return ErrInvalidRequest
	}
	if request.Command != "" || request.Secret != "" || request.PID != 0 {
		return ErrInvalidRequest
	}
	return nil
}

// WindowsAgentUpgradeScript is the PowerShell that writes and starts the
// upgrade worker; it returns at once with __STARTED__.
func WindowsAgentUpgradeScript(request protocol.OperationRequest) (string, error) {
	if err := validateAgentRequest(request); err != nil {
		return "", err
	}
	worker := strings.ReplaceAll(windowsAgentUpgradeWorker, "__SHA__", strings.ToUpper(request.Name))
	return "$ErrorActionPreference = 'Stop'; $data = Join-Path $env:ProgramData 'ServerPanel\\Agent'; " +
		"$worker = Join-Path $data 'agent-upgrade.ps1'; Set-Content -LiteralPath $worker -Encoding UTF8 -Value @'\n" + worker + "\n'@\n" +
		"Start-Process -FilePath 'powershell.exe' -ArgumentList '-NoProfile','-ExecutionPolicy','Bypass','-File',$worker -WindowStyle Hidden; Write-Output __STARTED__", nil
}

const windowsAgentUpgradeWorker = `$ErrorActionPreference = 'Continue'
$dir = Join-Path $env:ProgramFiles 'ServerPanel\Agent'
$data = Join-Path $env:ProgramData 'ServerPanel\Agent'
$bin = Join-Path $dir 'server-panel-agent.exe'
$new = Join-Path $dir 'server-panel-agent.new.exe'
$old = Join-Path $dir 'server-panel-agent.previous.exe'
$log = Join-Path $data 'agent-upgrade.log'
function Log($message) { Add-Content -LiteralPath $log -Value ((Get-Date -Format o) + ' ' + $message) }
try {
    $panel = (Get-Content -LiteralPath (Join-Path $data 'config.json') -Raw | ConvertFrom-Json).panelUrl
    if (-not $panel) { throw 'panelUrl missing from config.json' }
    Log ('downloading from ' + $panel)
    Invoke-WebRequest -UseBasicParsing -Uri ($panel.TrimEnd('/') + '/agent/windows/server-panel-agent.exe') -OutFile $new
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $new).Hash -ne '__SHA__') { Remove-Item -LiteralPath $new -Force; throw 'SHA-256 verification failed' }
} catch { Log ('failed: ' + $_.Exception.Message); exit 1 }
Start-Sleep -Seconds 2
Log 'stopping ServerPanelAgent'
Stop-Service -Name ServerPanelAgent -Force -ErrorAction SilentlyContinue
try { (Get-Service -Name ServerPanelAgent).WaitForStatus('Stopped', '00:00:30') } catch {}
Copy-Item -LiteralPath $bin -Destination $old -Force
Move-Item -LiteralPath $new -Destination $bin -Force
Start-Service -Name ServerPanelAgent -ErrorAction SilentlyContinue
Start-Sleep -Seconds 20
if ((Get-Service -Name ServerPanelAgent).Status -ne 'Running') {
    Log 'the new Agent did not keep running; restoring the previous binary'
    Stop-Service -Name ServerPanelAgent -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 2
    Copy-Item -LiteralPath $old -Destination $bin -Force
    Start-Service -Name ServerPanelAgent -ErrorAction SilentlyContinue
    Log 'restored'
    exit 1
}
Log 'upgraded'`
