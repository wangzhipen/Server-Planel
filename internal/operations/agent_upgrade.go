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

// The worker can start again at any point: the launcher also registers it to
// run at startup, so a restart in the middle of the swap is finished, or
// undone, when Windows comes back. It leaves one of "running", "done",
// "failed" and "restored" with the reason in agent-upgrade.status for the
// panel.
const windowsAgentUpgradeWorker = `$ErrorActionPreference = 'Continue'
# No progress bars: they slow Windows PowerShell's cmdlets down.
$ProgressPreference = 'SilentlyContinue'
$sha = '__SHA__'
$dir = Join-Path $env:ProgramFiles 'ServerPanel\Agent'
$data = Join-Path $env:ProgramData 'ServerPanel\Agent'
$bin = Join-Path $dir 'server-panel-agent.exe'
$new = Join-Path $dir 'server-panel-agent.new.exe'
$old = Join-Path $dir 'server-panel-agent.previous.exe'
$log = Join-Path $data 'agent-upgrade.log'
$status = Join-Path $data 'agent-upgrade.status'
function Log($message) { Add-Content -LiteralPath $log -Encoding UTF8 -Value ((Get-Date -Format o) + ' ' + $message) }
function Finish($state, $message) {
    Log ($state + ': ' + $message)
    [IO.File]::WriteAllText($status, $state + '|' + $sha + '|' + $message)
    Unregister-ScheduledTask -TaskName 'ServerPanelAgentUpgrade' -Confirm:$false -ErrorAction SilentlyContinue
    if ($state -eq 'done') { exit 0 }
    exit 1
}
function Digest($path) {
    if (-not (Test-Path -LiteralPath $path)) { return '' }
    return (Get-FileHash -Algorithm SHA256 -LiteralPath $path -ErrorAction SilentlyContinue).Hash
}
# A service that does not stop in time is ended, or its file stays locked.
function Stop-Agent {
    Stop-Service -Name ServerPanelAgent -Force -NoWait -ErrorAction SilentlyContinue
    try { (Get-Service -Name ServerPanelAgent).WaitForStatus('Stopped', '00:00:30') } catch {
        $process = (Get-CimInstance Win32_Service -Filter "Name='ServerPanelAgent'").ProcessId
        if ($process) { Log 'the service did not stop in time; ending its process'; Stop-Process -Id $process -Force -ErrorAction SilentlyContinue; Start-Sleep -Seconds 2 }
    }
}
# Puts a file in place of the Agent; the file may stay locked for a moment
# (antivirus). The copy is checked: a failed one must not pass for a success.
function Install-Agent($source) {
    $want = Digest $source
    if (-not $want) { return $false }
    for ($i = 0; $i -lt 10; $i++) {
        Copy-Item -LiteralPath $source -Destination $bin -Force -ErrorAction SilentlyContinue
        if ((Digest $bin) -eq $want) { return $true }
        Start-Sleep -Seconds 2
    }
    return $false
}
# Running for eight seconds in a row counts as started; a crash shows well
# within that.
function Start-Agent {
    $steady = 0
    for ($i = 0; $i -lt 30 -and $steady -lt 8; $i++) {
        if ((Get-Service -Name ServerPanelAgent).Status -eq 'Running') { $steady++ } else {
            $steady = 0
            Start-Service -Name ServerPanelAgent -ErrorAction SilentlyContinue
        }
        Start-Sleep -Seconds 1
    }
    return ($steady -ge 8)
}
function Restore-Agent($reason) {
    Log ($reason + '; restoring the previous binary')
    Stop-Agent
    if ((Install-Agent $old) -and (Start-Agent)) { Finish 'restored' $reason }
    Finish 'failed' ($reason + '; the previous Agent could not be restored')
}
[IO.File]::WriteAllText($status, 'running|' + $sha + '|')
# Interrupted halfway: without a whole binary the service cannot start, so
# the previous one comes back before anything else.
if (Test-Path -LiteralPath ($old + '.swap')) {
    Remove-Item -LiteralPath ($old + '.swap') -Force
    if ((Digest $bin) -ne $sha) {
        Log 'the swap was interrupted; putting the previous binary back first'
        Stop-Agent
        [void](Install-Agent $old)
        [void](Start-Agent)
    }
}
if ((Digest $bin) -eq $sha) {
    if (Start-Agent) { Finish 'done' 'already on this version' }
    if ((Digest $old) -and (Digest $old) -ne $sha) { Restore-Agent 'the new Agent did not keep running' }
    Finish 'failed' 'the Agent does not keep running'
}
$problem = ''
try {
    $panel = (Get-Content -LiteralPath (Join-Path $data 'config.json') -Raw | ConvertFrom-Json).panelUrl
    if (-not $panel) { throw 'panelUrl missing from config.json' }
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
} catch { $problem = $_.Exception.Message }
if (-not $panel) { Finish 'failed' $problem }
$url = $panel.TrimEnd('/') + '/agent/windows/server-panel-agent.exe'
$ok = $false
for ($try = 1; $try -le 3 -and -not $ok; $try++) {
    if ($try -gt 1) { Start-Sleep -Seconds 10 }
    Log ('downloading from ' + $panel + ', attempt ' + $try)
    try {
        [ServerPanelAgentDownload]::Fetch($url, $new)
    } catch {
        $problem = $_.Exception.Message
        # Without the compiled class (a policy, a broken .NET), curl, which
        # Windows has carried since 2018.
        $curl = Join-Path $env:SystemRoot 'System32\curl.exe'
        if (Test-Path -LiteralPath $curl) { & $curl -sS -k --noproxy '*' --max-time 300 -o $new $url 2>$null }
    }
    if ((Digest $new) -eq $sha) { $ok = $true } elseif (Test-Path -LiteralPath $new) {
        if (-not $problem) { $problem = 'SHA-256 verification failed' }
        Remove-Item -LiteralPath $new -Force -ErrorAction SilentlyContinue
    }
}
if (-not $ok) { Finish 'failed' ('download: ' + $problem) }
$have = Digest $bin
Copy-Item -LiteralPath $bin -Destination $old -Force
if ((Digest $old) -ne $have) { Finish 'failed' 'the current Agent could not be kept as a copy' }
Log 'stopping ServerPanelAgent'
Stop-Agent
[IO.File]::WriteAllText($old + '.swap', '')
if (-not (Install-Agent $new)) {
    Remove-Item -LiteralPath ($old + '.swap') -Force
    Restore-Agent 'the Agent file is locked and could not be replaced'
}
Remove-Item -LiteralPath ($old + '.swap') -Force
Remove-Item -LiteralPath $new -Force -ErrorAction SilentlyContinue
if (-not (Start-Agent)) { Restore-Agent 'the new Agent did not keep running' }
# A crash later on restarts the service.
& (Join-Path $env:SystemRoot 'System32\sc.exe') failure ServerPanelAgent reset= 86400 actions= restart/5000/restart/30000/restart/60000 | Out-Null
Finish 'done' 'upgraded'`

// WindowsAgentUpgradeStatus is a PowerShell script that prints what the
// worker left: "state|SHA-256|reason".
const WindowsAgentUpgradeStatus = `$file = Join-Path $env:ProgramData 'ServerPanel\Agent\agent-upgrade.status'
if (Test-Path -LiteralPath $file) { '__UPGRADE__' + [IO.File]::ReadAllText($file) }`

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
		"[IO.File]::WriteAllText((Join-Path $env:ProgramData 'ServerPanel\\Agent\\agent-upgrade.status'), 'running|" + strings.ToUpper(request.Name) + "|')\n" +
		"$action = New-ScheduledTaskAction -Execute (Join-Path $PSHOME 'powershell.exe') -Argument ('-NoProfile -NonInteractive -ExecutionPolicy Bypass -File \"' + $file + '\"')\n" +
		"$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit (New-TimeSpan -Minutes 15)\n" +
		"Register-ScheduledTask -TaskName 'ServerPanelAgentUpgrade' -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings $settings -User 'SYSTEM' -RunLevel Highest -Force | Out-Null\n" +
		"Start-ScheduledTask -TaskName 'ServerPanelAgentUpgrade'\n" +
		"'__STARTED__'\n", nil
}
