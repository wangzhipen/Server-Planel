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
    [switch]$SkipVncInstall
)
$ErrorActionPreference = 'Stop'

function Test-Administrator {
    return ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}
if (-not (Test-Administrator)) {
    $forward = @('-NoProfile','-ExecutionPolicy','Bypass','-File', $PSCommandPath, '-PanelUrl', $PanelUrl, '-AgentUri', $AgentUri, '-AgentSha256', $AgentSha256)
    if ($RegistrationToken) { $forward += @('-RegistrationToken', $RegistrationToken) }
    if ($SkipVncInstall) { $forward += '-SkipVncInstall' }
    $elevated = Start-Process -FilePath 'powershell.exe' -Verb RunAs -ArgumentList $forward -Wait -PassThru
    exit $elevated.ExitCode
}

$installDir = Join-Path $env:ProgramFiles 'ServerPanel\Agent'
$dataDir = Join-Path $env:ProgramData 'ServerPanel\Agent'
$binary = Join-Path $installDir 'server-panel-v4-agent.exe'
$config = Join-Path $dataDir 'config.json'
$serviceCommand = '"' + $binary + '" run --config "' + $config + '"'

function Set-AgentServicePath {
    param([string]$PathName)
    $serviceConfig = Get-CimInstance Win32_Service -Filter "Name='ServerPanelV4Agent'" -ErrorAction SilentlyContinue
    if (-not $serviceConfig) { return }
    $serviceKey = 'HKLM:\SYSTEM\CurrentControlSet\Services\ServerPanelV4Agent'
    Set-ItemProperty -LiteralPath $serviceKey -Name ImagePath -Value $PathName
    Set-ItemProperty -LiteralPath $serviceKey -Name Start -Type DWord -Value 2
}

New-Item -ItemType Directory -Force -Path $installDir, $dataDir | Out-Null
& icacls $dataDir /inheritance:r /grant:r 'SYSTEM:(OI)(CI)F' 'Administrators:(OI)(CI)F' | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Could not restrict Agent config ACL.' }

$service = Get-Service -Name 'ServerPanelV4Agent' -ErrorAction SilentlyContinue
$restartExistingService = $service -and $service.Status -ne 'Stopped'
$stoppedExistingService = $false

try {
    if ($restartExistingService) {
        Stop-Service -Name ServerPanelV4Agent -Force
        $stoppedExistingService = $true
    }
    $temporary = Join-Path $env:TEMP ('server-panel-v4-agent-' + [guid]::NewGuid().ToString('N') + '.exe')
    Invoke-WebRequest -UseBasicParsing -Uri $AgentUri -OutFile $temporary
    $actualHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $temporary).Hash
    if ($actualHash -ne $AgentSha256.ToUpperInvariant()) { throw 'Agent download SHA-256 verification failed.' }
    Move-Item -LiteralPath $temporary -Destination $binary -Force
    if ($service) {
        # Move an existing Service to the new executable before rewriting its
        # config. If migration fails, finally can start a binary that still
        # understands the old and new transport formats.
        Set-AgentServicePath -PathName $serviceCommand
        Set-Service -Name ServerPanelV4Agent -StartupType Automatic
    }

function Set-TightVncLoopback {
    $path = 'HKLM:\SOFTWARE\TightVNC\Server'
    if (-not (Test-Path -LiteralPath $path)) { New-Item -Path $path -Force | Out-Null }
    $random = New-Object byte[] 8
    $rng = New-Object Security.Cryptography.RNGCryptoServiceProvider
    $rng.GetBytes($random); $rng.Dispose()
    $plain = [Text.Encoding]::ASCII.GetBytes(([Convert]::ToBase64String($random)).Substring(0,8))
    $key = [byte[]](0x17,0x52,0x6b,0x06,0x23,0x4e,0x58,0x07)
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

    $edition = (Get-CimInstance Win32_OperatingSystem).Caption
    $isHome = $edition -match '(?i)home'
    $vncListening = $null -ne (Get-NetTCPConnection -State Listen -LocalPort 5900 -ErrorAction SilentlyContinue)
    if ($isHome -and -not $vncListening -and -not $SkipVncInstall) {
        winget install --id GlavSoft.TightVNC --exact --source winget --silent --accept-source-agreements --accept-package-agreements
        if ($LASTEXITCODE -ne 0) { throw 'TightVNC silent installation failed.' }
        Set-TightVncLoopback
    }

    if (-not (Test-Path -LiteralPath $config)) {
	    if (-not $RegistrationToken) { throw 'RegistrationToken is required for first enrollment.' }
        $register = @('register','--panel-url',$PanelUrl,'--config',$config,'--token-stdin')
        $RegistrationToken | & $binary @register 2>$null
        if ($LASTEXITCODE -ne 0) { throw 'Agent enrollment failed.' }
        $RegistrationToken = $null
    } else {
        & $binary update-panel-url --panel-url $PanelUrl --config $config 2>$null
        if ($LASTEXITCODE -ne 0) { throw 'Agent transport migration failed.' }
    }

    if (-not $service) {
        & sc.exe create ServerPanelV4Agent binPath= $serviceCommand start= auto obj= LocalSystem | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Failed to create ServerPanelV4Agent.' }
        & sc.exe description ServerPanelV4Agent 'Server Panel V4 outbound management agent' | Out-Null
    }
    Set-AgentServicePath -PathName $serviceCommand
    Set-Service -Name ServerPanelV4Agent -StartupType Automatic
    Start-Service -Name ServerPanelV4Agent
    $service = Get-Service -Name ServerPanelV4Agent
    if ($service.Status -ne 'Running' -or $service.StartType -ne 'Automatic') { throw 'ServerPanelV4Agent did not reach Running/Automatic.' }
    Write-Output ('ServerPanelV4Agent ready; edition=' + $edition + '; vnc=' + $isHome)
} finally {
    if ($restartExistingService -and $stoppedExistingService) {
        $current = Get-Service -Name ServerPanelV4Agent -ErrorAction SilentlyContinue
        if ($current -and $current.Status -eq 'Stopped') {
            Start-Service -Name ServerPanelV4Agent -ErrorAction Stop
            $current = Get-Service -Name ServerPanelV4Agent
            if ($current.Status -ne 'Running') { throw 'Existing ServerPanelV4Agent did not recover after migration failure.' }
        }
    }
}
