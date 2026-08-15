<#
Installs the V4 Windows Agent as LocalSystem. Run this script from an elevated
PowerShell prompt. It never changes ExecutionPolicy, Defender, or SmartScreen.
#>
param(
    [Parameter(Mandatory = $true)][ValidatePattern('^https://')] [string]$PanelUrl,
    [Parameter(Mandatory = $true)][string]$RegistrationToken,
    [Parameter(Mandatory = $true)][string]$AgentUri,
    [Parameter(Mandatory = $true)][ValidatePattern('^[a-fA-F0-9]{64}$')] [string]$AgentSha256,
    [string]$CaFile = '',
    [string]$SpkiPin = ''
)
$ErrorActionPreference = 'Stop'
if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Installing the Windows service requires an elevated Administrator PowerShell session.'
}
$installDir = Join-Path $env:ProgramFiles 'ServerPanel\Agent'
$dataDir = Join-Path $env:ProgramData 'ServerPanel\Agent'
$binary = Join-Path $installDir 'server-panel-v4-agent.exe'
$config = Join-Path $dataDir 'config.json'
New-Item -ItemType Directory -Force -Path $installDir, $dataDir | Out-Null
$temporary = Join-Path $env:TEMP 'server-panel-v4-agent.exe'
Invoke-WebRequest -UseBasicParsing -Uri $AgentUri -OutFile $temporary
$actualHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $temporary).Hash
if ($actualHash -ne $AgentSha256.ToUpperInvariant()) { throw 'Agent download SHA-256 verification failed.' }
if (Test-Path -LiteralPath $binary) { throw 'An Agent binary already exists. Stop the service and replace it through the documented upgrade procedure.' }
Move-Item -LiteralPath $temporary -Destination $binary
$register = @('register', '--panel-url', $PanelUrl, '--config', $config, '--token-stdin')
if ($CaFile) { $register += @('--ca-file', $CaFile) }
if ($SpkiPin) { $register += @('--spki-pin', $SpkiPin) }
$RegistrationToken | & $binary @register
if ($LASTEXITCODE -ne 0) { throw 'Agent registration failed.' }
# Config includes the Agent credential, so only SYSTEM and Administrators retain access.
& icacls $dataDir /inheritance:r /grant:r 'SYSTEM:(OI)(CI)F' 'Administrators:(OI)(CI)F' | Out-Null
if (Get-Service -Name 'ServerPanelV4Agent' -ErrorAction SilentlyContinue) { throw 'ServerPanelV4Agent already exists. Use the documented upgrade or uninstall procedure.' }
& sc.exe create ServerPanelV4Agent binPath= ('"' + $binary + '" run --config "' + $config + '"') start= auto obj= LocalSystem | Out-Null
& sc.exe description ServerPanelV4Agent 'Server Panel V4 outbound management agent' | Out-Null
Start-Service ServerPanelV4Agent
Write-Output 'ServerPanelV4Agent installed and started.'
