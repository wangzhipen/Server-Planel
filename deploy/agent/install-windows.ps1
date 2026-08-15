<#
Installs the V4 Windows Agent as LocalSystem. Run this script from an elevated
PowerShell prompt. It never changes ExecutionPolicy, Defender, or SmartScreen.
#>
param(
    [Parameter(Mandatory = $true)][ValidatePattern('^https://')] [string]$PanelUrl,
    [Parameter(Mandatory = $true)][ValidatePattern('^https://')] [string]$AgentUri,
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
if ((Test-Path -LiteralPath $binary) -or (Test-Path -LiteralPath $config) -or (Get-Service -Name 'ServerPanelV4Agent' -ErrorAction SilentlyContinue)) { throw 'An Agent installation already exists. Use the documented upgrade or uninstall procedure.' }
New-Item -ItemType Directory -Force -Path $installDir, $dataDir | Out-Null
$aclResult = & icacls $dataDir /inheritance:r /grant:r 'SYSTEM:(OI)(CI)F' 'Administrators:(OI)(CI)F'
if ($LASTEXITCODE -ne 0) { throw 'Could not restrict the Agent data directory ACL.' }
$installedCa = ''
if ($CaFile) {
    if (-not (Test-Path -LiteralPath $CaFile -PathType Leaf)) { throw 'CA file does not exist.' }
    $installedCa = Join-Path $dataDir 'ca-cert.pem'
    Copy-Item -LiteralPath $CaFile -Destination $installedCa
}
$temporary = Join-Path $env:TEMP 'server-panel-v4-agent.exe'
Invoke-WebRequest -UseBasicParsing -Uri $AgentUri -OutFile $temporary
$actualHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $temporary).Hash
if ($actualHash -ne $AgentSha256.ToUpperInvariant()) { throw 'Agent download SHA-256 verification failed.' }
Move-Item -LiteralPath $temporary -Destination $binary
$tokenSecret = Read-Host -Prompt 'One-time registration token' -AsSecureString
$tokenPointer = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($tokenSecret)
try { $RegistrationToken = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($tokenPointer) } finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($tokenPointer) }
$tokenSecret = $null
$register = @('register', '--panel-url', $PanelUrl, '--config', $config, '--token-stdin')
if ($installedCa) { $register += @('--ca-file', $installedCa) }
if ($SpkiPin) { $register += @('--spki-pin', $SpkiPin) }
$RegistrationToken | & $binary @register
if ($LASTEXITCODE -ne 0) { throw 'Agent registration failed.' }
$RegistrationToken = $null
# Config includes the Agent credential, so only SYSTEM and Administrators retain access.
& sc.exe create ServerPanelV4Agent binPath= ('"' + $binary + '" run --config "' + $config + '"') start= auto obj= LocalSystem | Out-Null
& sc.exe description ServerPanelV4Agent 'Server Panel V4 outbound management agent' | Out-Null
Start-Service ServerPanelV4Agent
Write-Output 'ServerPanelV4Agent installed and started.'
