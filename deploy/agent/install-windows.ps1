<#
One-command Windows Agent bootstrap. The only interactive action is the
standard administrator UAC prompt when self-elevation is required. After that
the Agent Service owns enrollment, monitoring, file operations, transfers and
remote-desktop capability repair.
#>
param(
    [Parameter(Mandatory = $true)][ValidatePattern('^https?://')][string]$PanelUrl,
    [Parameter(Mandatory = $true)][ValidatePattern('^https?://')][string]$AgentUri,
    [Parameter(Mandatory = $true)][ValidatePattern('^[a-fA-F0-9]{64}$')][string]$AgentSha256,
    [string]$RegistrationToken = '',
    # Given with a host-bound (re-registration) token.
    [string]$HostId = '',
    [string]$AgentId = '',
    # Base64 PEM of a self-signed HTTPS panel certificate: downloads pin it
    # and the Agent trusts it.
    [string]$PanelCaPem = '',
    # SHA-1 thumbprint of a self-signed panel certificate: the installer
    # pins it and fetches the certificate itself (shorter command than
    # -PanelCaPem, which older commands still pass).
    [ValidatePattern('^([a-fA-F0-9]{40})?$')][string]$PanelCaThumbprint = '',
    # Run the checks (reachability, clock, certificate) and stop; the token
    # stays unused.
    [switch]$PreflightOnly,
    [switch]$SkipVncInstall,
    # The Agent streams the screen itself (sign-in screen included), so a
    # third-party VNC server is only installed on request.
    [switch]$InstallVnc,
    # Set by the non-elevated copy: the elevated one writes its error here,
    # because its own window closes as soon as it exits.
    [string]$ResultFile = ''
)
# Windows PowerShell 5.1 reads a script without a byte-order mark in the
# system code page (GBK on Chinese Windows): keep this file ASCII.
$ErrorActionPreference = 'Stop'
# The progress bar slows Invoke-WebRequest in Windows PowerShell 5.1 by
# minutes for the Agent download.
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
trap {
    if ($ResultFile) { try { [IO.File]::WriteAllText($ResultFile, ($_.Exception.Message + [Environment]::NewLine + $_.InvocationInfo.PositionMessage)) } catch { } }
    break
}

$caFile = ''
$pemText = ''
if ($PanelCaPem) {
    $pemText = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($PanelCaPem))
    $body = ($pemText -split '-----')[2] -replace '\s', ''
    $script:panelThumbprint = ([Security.Cryptography.X509Certificates.X509Certificate2]::new([Convert]::FromBase64String($body))).Thumbprint
} elseif ($PanelCaThumbprint) {
    $script:panelThumbprint = $PanelCaThumbprint.ToUpperInvariant()
}
if ($script:panelThumbprint) {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    # Only the panel's own certificate is accepted for these downloads. The
    # check is compiled C#: .NET may validate on a thread with no PowerShell
    # runspace, where a script block cannot run and the download fails with
    # "the underlying connection was closed".
    if (-not ('ServerPanelCertPin' -as [type])) {
        Add-Type -TypeDefinition 'public static class ServerPanelCertPin { public static string Thumbprint; static bool Check(object s, System.Security.Cryptography.X509Certificates.X509Certificate c, System.Security.Cryptography.X509Certificates.X509Chain ch, System.Net.Security.SslPolicyErrors e) { return c != null && string.Equals(c.GetCertHashString(), Thumbprint, System.StringComparison.OrdinalIgnoreCase); } public static System.Net.Security.RemoteCertificateValidationCallback Callback { get { return Check; } } }'
    }
    [ServerPanelCertPin]::Thumbprint = $script:panelThumbprint
    [Net.ServicePointManager]::ServerCertificateValidationCallback = [ServerPanelCertPin]::Callback
}

# Panel requests go through the system proxy first and directly once when
# that proxy cannot reach the panel (the certificate pin applies either way).
function Invoke-PanelRequest {
    param([string]$Uri, [string]$OutFile = '')
    $arguments = @{ UseBasicParsing = $true; Uri = $Uri }
    if ($OutFile) { $arguments.OutFile = $OutFile }
    try { return Invoke-WebRequest @arguments } catch {
        [Net.WebRequest]::DefaultWebProxy = New-Object Net.WebProxy
        return Invoke-WebRequest @arguments
    }
}

# Checks before the one-time token is used: when one fails, the same command
# can run again after the fix.
$panelBase = $PanelUrl.TrimEnd('/')
try { $panelNow = [string](Invoke-PanelRequest -Uri ($panelBase + '/agent/linux/now')).Content } catch {
    throw ('Could not reach ' + $panelBase + ': ' + $_.Exception.Message + ' Check the address, the panel firewall, and any proxy or security software on this machine.')
}
if ($panelNow -match '^\s*(\d+)\s*$') {
    $skew = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds() - [long]$Matches[1]
    if ([Math]::Abs($skew) -gt 300) { throw ('This machine''s clock is ' + $skew + 's off the panel''s. Correct the time (Settings > Time > Sync now, or w32tm /resync) and run the same command again.') }
}
if ($script:panelThumbprint -and -not $pemText) {
    # The connection is pinned to the thumbprint, so this is the panel's own
    # certificate; check it once more before the Agent trusts it.
    $pemText = [string](Invoke-PanelRequest -Uri ($panelBase + '/agent/linux/panel-ca.pem')).Content
    $body = ($pemText -split '-----')[2] -replace '\s', ''
    $fetched = ([Security.Cryptography.X509Certificates.X509Certificate2]::new([Convert]::FromBase64String($body))).Thumbprint
    if ($fetched -ne $script:panelThumbprint) { throw 'The panel certificate does not match the command; copy a new command from the panel.' }
}
if ($pemText) {
    $caFile = Join-Path $env:TEMP ('server-panel-ca-' + [guid]::NewGuid().ToString('N') + '.pem')
    [IO.File]::WriteAllText($caFile, $pemText)
}
if ($PreflightOnly) { Write-Output ("Preflight passed: " + $panelBase + " is reachable, the clock and the certificate are in order."); exit 0 }

function Test-Administrator {
    return ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}
if (-not (Test-Administrator)) {
    $forward = @('-NoProfile','-ExecutionPolicy','Bypass','-File', $PSCommandPath, '-PanelUrl', $PanelUrl, '-AgentUri', $AgentUri, '-AgentSha256', $AgentSha256)
    if ($RegistrationToken) { $forward += @('-RegistrationToken', $RegistrationToken) }
    if ($HostId) { $forward += @('-HostId', $HostId) }
    if ($AgentId) { $forward += @('-AgentId', $AgentId) }
    if ($PanelCaPem) { $forward += @('-PanelCaPem', $PanelCaPem) }
    if ($PanelCaThumbprint) { $forward += @('-PanelCaThumbprint', $PanelCaThumbprint) }
    if ($SkipVncInstall) { $forward += '-SkipVncInstall' }
    if ($InstallVnc) { $forward += '-InstallVnc' }
    $resultPath = Join-Path $env:TEMP ('server-panel-agent-result-' + [guid]::NewGuid().ToString('N') + '.txt')
    $forward += @('-ResultFile', $resultPath)
    # Start-Process joins the list with spaces: quote each argument so a
    # profile path with a space survives.
    $argumentLine = ($forward | ForEach-Object { if ($_ -match '^-') { $_ } else { '"' + ($_ -replace '"', '\"') + '"' } }) -join ' '
    $elevated = Start-Process -FilePath 'powershell.exe' -Verb RunAs -ArgumentList $argumentLine -Wait -PassThru
    if ($elevated.ExitCode -ne 0 -and (Test-Path -LiteralPath $resultPath)) {
        Write-Output ('The elevated installer failed: ' + (Get-Content -LiteralPath $resultPath -Raw))
    }
    Remove-Item -LiteralPath $resultPath -Force -ErrorAction SilentlyContinue
    exit $elevated.ExitCode
}

$installDir = Join-Path $env:ProgramFiles 'ServerPanel\Agent'
$dataDir = Join-Path $env:ProgramData 'ServerPanel\Agent'
$binary = Join-Path $installDir 'server-panel-agent.exe'
$config = Join-Path $dataDir 'config.json'
$serviceCommand = '"' + $binary + '" run --config "' + $config + '"'

function Set-AgentServiceConfiguration {
    param([string]$PathName)
    $serviceConfig = Get-CimInstance Win32_Service -Filter "Name='ServerPanelAgent'" -ErrorAction SilentlyContinue
    if (-not $serviceConfig) { return }
    $serviceKey = 'HKLM:\SYSTEM\CurrentControlSet\Services\ServerPanelAgent'
    Set-ItemProperty -LiteralPath $serviceKey -Name ImagePath -Value $PathName
    Set-ItemProperty -LiteralPath $serviceKey -Name Start -Type DWord -Value 2
    Set-ItemProperty -LiteralPath $serviceKey -Name ObjectName -Value 'LocalSystem'
    $updated = Get-CimInstance Win32_Service -Filter "Name='ServerPanelAgent'"
    if ($updated.PathName -ne $PathName -or $updated.StartMode -ne 'Auto' -or $updated.StartName -ne 'LocalSystem') { throw 'Failed to update ServerPanelAgent service configuration.' }
}

function Invoke-AgentUpdatePanelURL {
    $stdout = Join-Path $env:TEMP ('server-panel-agent-update-' + [guid]::NewGuid().ToString('N') + '.out')
    $stderr = Join-Path $env:TEMP ('server-panel-agent-update-' + [guid]::NewGuid().ToString('N') + '.err')
    try {
        # Go's Agent writes successful operational logs to stderr. Start-Process
        # captures those diagnostics without PowerShell treating them as errors.
        $process = Start-Process -FilePath $binary -ArgumentList @('update-panel-url','--panel-url',$PanelUrl,'--config',$config) -RedirectStandardOutput $stdout -RedirectStandardError $stderr -Wait -PassThru -NoNewWindow
        return $process.ExitCode -eq 0
    } catch {
        return $false
    }
}

New-Item -ItemType Directory -Force -Path $installDir, $dataDir | Out-Null
& icacls $dataDir /inheritance:r /grant:r 'SYSTEM:(OI)(CI)F' 'Administrators:(OI)(CI)F' | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Could not restrict Agent config ACL.' }

$service = Get-Service -Name 'ServerPanelAgent' -ErrorAction SilentlyContinue
$restartExistingService = $service -and $service.Status -ne 'Stopped'
$stoppedExistingService = $false
$previousBinary = $null
$previousConfig = $null
$previousServicePath = ''

# Older Agent generations ran as their own services and share the config
# path; two Agents must not manage one machine. They are stopped and disabled,
# not removed.
foreach ($legacyName in @('ServerPanelV4Agent', 'ServerPanelV8Agent')) {
    $legacy = Get-Service -Name $legacyName -ErrorAction SilentlyContinue
    if ($legacy) {
        if ($legacy.Status -ne 'Stopped') { Stop-Service -Name $legacyName -Force -ErrorAction SilentlyContinue }
        Set-Service -Name $legacyName -StartupType Disabled -ErrorAction SilentlyContinue
        Write-Output ('Stopped and disabled the older Agent service ' + $legacyName + '.')
    }
}

try {
    if ($restartExistingService) {
        Stop-Service -Name ServerPanelAgent -Force
        $stoppedExistingService = $true
    }
    if ($service) {
        $previousServicePath = (Get-CimInstance Win32_Service -Filter "Name='ServerPanelAgent'").PathName
    }
    if (Test-Path -LiteralPath $binary -PathType Leaf) {
        $previousBinary = Join-Path $installDir ('server-panel-agent-pre-migration-' + [guid]::NewGuid().ToString('N') + '.exe')
        Copy-Item -LiteralPath $binary -Destination $previousBinary
    }
    if (Test-Path -LiteralPath $config -PathType Leaf) {
        $previousConfig = Join-Path $dataDir ('config-pre-migration-' + [guid]::NewGuid().ToString('N') + '.json')
        Copy-Item -LiteralPath $config -Destination $previousConfig
        & icacls $previousConfig /inheritance:r /grant:r 'SYSTEM:F' 'Administrators:F' | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not protect Agent migration backup.' }
    }
    $temporary = Join-Path $env:TEMP ('server-panel-agent-' + [guid]::NewGuid().ToString('N') + '.exe')
    # The certificate pin and the SHA-256 check below apply to the direct
    # retry as well.
    Invoke-PanelRequest -Uri $AgentUri -OutFile $temporary | Out-Null
    $actualHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $temporary).Hash
    if ($actualHash -ne $AgentSha256.ToUpperInvariant()) { throw 'Agent download SHA-256 verification failed.' }
    Move-Item -LiteralPath $temporary -Destination $binary -Force
    if ($service) {
        # Move an existing Service to the new executable before rewriting its
        # config. If migration fails, finally can start a binary that still
        # understands the old and new transport formats.
        Set-AgentServiceConfiguration -PathName $serviceCommand
        Set-Service -Name ServerPanelAgent -StartupType Automatic
    }

function Set-TightVncLoopback {
    $path = 'HKLM:\SOFTWARE\TightVNC\Server'
    if (-not (Test-Path -LiteralPath $path)) { New-Item -Path $path -Force | Out-Null }
    $random = New-Object byte[] 8
    $rng = New-Object Security.Cryptography.RNGCryptoServiceProvider
    $rng.GetBytes($random); $rng.Dispose()
    $plain = [Text.Encoding]::ASCII.GetBytes(([Convert]::ToBase64String($random)).Substring(0,8))
    # TightVNC's VncPassCrypt consumes DES key bits least-significant-bit
    # first. .NET DES needs the per-byte bit reversal of its documented key.
    $key = [byte[]](0xE8,0x4A,0xD6,0x60,0xC4,0x72,0x1A,0xE0)
    $des = [Security.Cryptography.DES]::Create(); $des.Mode = 'ECB'; $des.Padding = 'None'; $des.Key = $key
    $encrypted = $des.CreateEncryptor().TransformFinalBlock($plain,0,8)
    New-ItemProperty -Path $path -Name Password -PropertyType Binary -Value $encrypted -Force | Out-Null
    New-ItemProperty -Path $path -Name UseVncAuthentication -PropertyType DWord -Value 1 -Force | Out-Null
    New-ItemProperty -Path $path -Name LoopbackOnly -PropertyType DWord -Value 1 -Force | Out-Null
    New-ItemProperty -Path $path -Name AllowLoopback -PropertyType DWord -Value 1 -Force | Out-Null
    New-ItemProperty -Path $path -Name RfbPort -PropertyType DWord -Value 5900 -Force | Out-Null
    New-ItemProperty -Path $path -Name AcceptRfbConnections -PropertyType DWord -Value 1 -Force | Out-Null
    if (-not (Get-NetFirewallRule -DisplayName 'ServerPanel VNC public block' -ErrorAction SilentlyContinue)) {
        New-NetFirewallRule -DisplayName 'ServerPanel VNC public block' -Direction Inbound -Action Block -Protocol TCP -LocalPort 5900 -Profile Any | Out-Null
    }
    Restart-Service -Name tvnserver -ErrorAction SilentlyContinue
}

    $operatingSystem = Get-CimInstance Win32_OperatingSystem
    $edition = $operatingSystem.Caption
    # Caption is localized (for example, Windows 10 Home China reports
    # "Home China" in Chinese). Client EditionID values beginning with Core identify the
    # Home family without relying on that display string.
    $editionID = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -ErrorAction SilentlyContinue).EditionID
    $isHome = $edition -match '(?i)home' -or ($operatingSystem.ProductType -eq 1 -and $editionID -match '(?i)^core')
    $vncListener = Get-NetTCPConnection -State Listen -LocalPort 5900 -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($isHome -and -not $vncListener -and $InstallVnc -and -not $SkipVncInstall) {
        winget install --id GlavSoft.TightVNC --exact --source winget --silent --accept-source-agreements --accept-package-agreements
        if ($LASTEXITCODE -ne 0) { throw 'TightVNC silent installation failed.' }
    }
    if ($isHome -and (Get-Service -Name tvnserver -ErrorAction SilentlyContinue)) {
        Set-TightVncLoopback
    }

    # A token means the administrator issued a fresh enrollment, so register
    # even when a config exists (it may belong to an older Agent generation).
    if ($RegistrationToken -or -not (Test-Path -LiteralPath $config)) {
	    if (-not $RegistrationToken) { throw 'RegistrationToken is required for first enrollment.' }
        $register = @('register','--panel-url',$PanelUrl,'--config',$config,'--token-stdin')
        if ($HostId) { $register += @('--host-id', $HostId) }
        if ($AgentId) { $register += @('--agent-id', $AgentId) }
        if ($caFile) { $register += @('--ca-file', $caFile) }
        # The Agent logs to stderr even on success; under ErrorActionPreference
        # Stop, PowerShell 5.1 would turn that into a terminating error. Run it
        # as a plain process with the token on standard input.
        $startInfo = New-Object Diagnostics.ProcessStartInfo
        $startInfo.FileName = $binary
        $startInfo.Arguments = (($register | ForEach-Object { '"' + $_ + '"' }) -join ' ')
        $startInfo.UseShellExecute = $false
        $startInfo.RedirectStandardInput = $true
        $startInfo.RedirectStandardError = $true
        $startInfo.RedirectStandardOutput = $true
        $startInfo.CreateNoWindow = $true
        $process = [Diagnostics.Process]::Start($startInfo)
        $process.StandardInput.WriteLine($RegistrationToken)
        $process.StandardInput.Close()
        $stderrTask = $process.StandardError.ReadToEndAsync()
        $null = $process.StandardOutput.ReadToEnd()
        $process.WaitForExit()
        $registerOutput = $stderrTask.Result
        $registerExit = $process.ExitCode
        if ($registerExit -ne 0) { throw ('Agent enrollment failed: ' + $registerOutput) }
        $RegistrationToken = $null
    } else {
        if (-not (Invoke-AgentUpdatePanelURL)) { throw 'Agent transport migration failed.' }
    }
    & icacls $config /inheritance:r /grant:r 'SYSTEM:F' 'Administrators:F' | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not restrict Agent config ACL.' }

    if (-not $service) {
        # New-Service takes the command line as one string. Passing it to
        # sc.exe breaks on PowerShell 5.1, which splits the embedded quotes at
        # the space in "Program Files".
        New-Service -Name ServerPanelAgent -BinaryPathName $serviceCommand -DisplayName 'ServerPanelAgent' -Description 'Server Panel V8 outbound management agent' -StartupType Automatic | Out-Null
    }
    # Restart the Agent if it ever exits, so remote sessions recover on their own.
    & sc.exe failure ServerPanelAgent reset= 86400 actions= restart/5000/restart/5000/restart/30000 | Out-Null
    Set-AgentServiceConfiguration -PathName $serviceCommand
    Set-Service -Name ServerPanelAgent -StartupType Automatic
    Start-Service -Name ServerPanelAgent
    $service = Get-Service -Name ServerPanelAgent
    if ($service.Status -ne 'Running' -or $service.StartType -ne 'Automatic') { throw 'ServerPanelAgent did not reach Running/Automatic.' }
    # The new Agent runs: copies kept for a rollback are no longer needed.
    foreach ($copy in @($previousBinary, $previousConfig)) {
        if ($copy) { Remove-Item -LiteralPath $copy -Force -ErrorAction SilentlyContinue }
    }
    Get-ChildItem -LiteralPath $installDir -Filter 'server-panel-*agent-pre-migration-*.exe' -ErrorAction SilentlyContinue | Remove-Item -Force -ErrorAction SilentlyContinue
    $previousBinary = $null; $previousConfig = $null
    Write-Output ('ServerPanelAgent ready; edition=' + $edition + '; vnc=' + $isHome)
} catch {
    if ($previousBinary) { Copy-Item -LiteralPath $previousBinary -Destination $binary -Force }
    if ($previousConfig) { Copy-Item -LiteralPath $previousConfig -Destination $config -Force }
    if ($previousServicePath) { Set-AgentServiceConfiguration -PathName $previousServicePath }
    throw
} finally {
    if ($restartExistingService -and $stoppedExistingService) {
        $current = Get-Service -Name ServerPanelAgent -ErrorAction SilentlyContinue
        if ($current -and $current.Status -eq 'Stopped') {
            Start-Service -Name ServerPanelAgent -ErrorAction Stop
            $current = Get-Service -Name ServerPanelAgent
            if ($current.Status -ne 'Running') { throw 'Existing ServerPanelAgent did not recover after migration failure.' }
        }
    }
}
