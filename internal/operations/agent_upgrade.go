package operations

import (
	"encoding/base64"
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

// WindowsAgentUpgradeWorker returns the worker script for a validated
// upgrade request; the Agent writes it to disk and starts it detached.
func WindowsAgentUpgradeWorker(request protocol.OperationRequest) (string, error) {
	if err := validateAgentRequest(request); err != nil {
		return "", err
	}
	return strings.ReplaceAll(windowsAgentUpgradeWorker, "__SHA__", strings.ToUpper(request.Name)), nil
}

const windowsAgentUpgradeWorker = `$ErrorActionPreference = 'Continue'
# No progress bars: they slow Windows PowerShell's cmdlets down.
$ProgressPreference = 'SilentlyContinue'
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
    # The file is verified by SHA-256 below, so the panel's own (possibly
    # self-signed) HTTPS certificate is accepted for this one request. The
    # download goes straight to the panel like the Agent itself: through the
    # machine's proxy the TLS handshake was cut, and a PowerShell script block
    # as certificate callback fails with "no Runspace" on the download
    # thread (found in acceptance, r386), so the callback is compiled C#.
    Add-Type -TypeDefinition @"
using System.IO;
using System.Net;
public static class ServerPanelAgentDownload {
    public static void Fetch(string url, string path) {
        ServicePointManager.SecurityProtocol = SecurityProtocolType.Tls12;
        HttpWebRequest request = (HttpWebRequest)WebRequest.Create(url);
        request.Proxy = null;
        request.ServerCertificateValidationCallback = delegate { return true; };
        request.Timeout = 300000;
        request.ReadWriteTimeout = 300000;
        using (WebResponse response = request.GetResponse())
        using (Stream input = response.GetResponseStream())
        using (FileStream output = File.Create(path)) {
            input.CopyTo(output);
        }
    }
}
"@
    [ServerPanelAgentDownload]::Fetch(($panel.TrimEnd('/') + '/agent/windows/server-panel-agent.exe'), $new)
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $new).Hash -ne '__SHA__') { Remove-Item -LiteralPath $new -Force; throw 'SHA-256 verification failed' }
} catch { Log ('failed: ' + $_.Exception.Message); exit 1 }
Log 'stopping ServerPanelAgent'
Stop-Service -Name ServerPanelAgent -Force -ErrorAction SilentlyContinue
try { (Get-Service -Name ServerPanelAgent).WaitForStatus('Stopped', '00:00:30') } catch {}
Copy-Item -LiteralPath $bin -Destination $old -Force
Move-Item -LiteralPath $new -Destination $bin -Force
Start-Service -Name ServerPanelAgent -ErrorAction SilentlyContinue
# Running for eight seconds in a row counts as started; a crash shows well
# within that.
$steady = 0
for ($i = 0; $i -lt 30 -and $steady -lt 8; $i++) {
    Start-Sleep -Seconds 1
    if ((Get-Service -Name ServerPanelAgent).Status -eq 'Running') { $steady++ } else { $steady = 0 }
}
if ($steady -lt 8) {
    Log 'the new Agent did not keep running; restoring the previous binary'
    Stop-Service -Name ServerPanelAgent -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 2
    Copy-Item -LiteralPath $old -Destination $bin -Force
    Start-Service -Name ServerPanelAgent -ErrorAction SilentlyContinue
    Log 'restored'
    exit 1
}
Log 'upgraded'`

// WindowsAgentUpgradeLauncher returns a PowerShell script, run by the Agent
// (SYSTEM) through the exec channel, that writes the worker and starts it as
// a one-off SYSTEM scheduled task. A task survives the service stop that the
// worker performs, unlike a child of the Agent (PowerShell started detached
// from a service has no console and exits before it runs). It prints
// __STARTED__ once the task runs.
func WindowsAgentUpgradeLauncher(request protocol.OperationRequest) (string, error) {
	worker, err := WindowsAgentUpgradeWorker(request)
	if err != nil {
		return "", err
	}
	encoded := base64.StdEncoding.EncodeToString(append([]byte{0xEF, 0xBB, 0xBF}, worker...))
	return "$ErrorActionPreference = 'Stop'\n" +
		"$file = Join-Path $env:ProgramData 'ServerPanel\\Agent\\agent-upgrade.ps1'\n" +
		"[IO.File]::WriteAllBytes($file, [Convert]::FromBase64String('" + encoded + "'))\n" +
		"$action = New-ScheduledTaskAction -Execute (Join-Path $PSHOME 'powershell.exe') -Argument ('-NoProfile -NonInteractive -ExecutionPolicy Bypass -File \"' + $file + '\"')\n" +
		"$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit (New-TimeSpan -Minutes 15)\n" +
		"Register-ScheduledTask -TaskName 'ServerPanelAgentUpgrade' -Action $action -Settings $settings -User 'SYSTEM' -RunLevel Highest -Force | Out-Null\n" +
		"Start-ScheduledTask -TaskName 'ServerPanelAgentUpgrade'\n" +
		"'__STARTED__'\n", nil
}
