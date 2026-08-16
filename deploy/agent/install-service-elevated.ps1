<#
Installs the already registered V4 Agent as a Windows Service. Run from an
elevated PowerShell session after Console Mode has created the config file.
#>
param(
    [Parameter(Mandatory = $true)][string]$BinaryPath,
    [Parameter(Mandatory = $true)][string]$ConfigPath,
    [string]$AcceptancePath = 'C:\ServerPanel-V4-Test\service-acceptance.json'
)
$ErrorActionPreference = 'Stop'
if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Run from an elevated Administrator PowerShell session.' }
if (-not (Test-Path -LiteralPath $BinaryPath -PathType Leaf) -or -not (Test-Path -LiteralPath $ConfigPath -PathType Leaf)) { throw 'Registered Agent binary and config are required.' }
if (Get-Service -Name 'ServerPanelV4Agent' -ErrorAction SilentlyContinue) { throw 'ServerPanelV4Agent already exists; no overwrite or deletion is performed.' }
$serviceConfigDirectory = Join-Path $env:ProgramData 'ServerPanel\Agent'
$serviceConfigPath = Join-Path $serviceConfigDirectory 'config.json'
New-Item -ItemType Directory -Force -Path $serviceConfigDirectory | Out-Null
Copy-Item -LiteralPath $ConfigPath -Destination $serviceConfigPath -Force
& icacls $serviceConfigDirectory /inheritance:r /grant:r 'SYSTEM:(OI)(CI)F' 'Administrators:(OI)(CI)F' | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Failed to restrict Agent config ACL.' }
& sc.exe create ServerPanelV4Agent binPath= ('"' + $BinaryPath + '" run --config "' + $serviceConfigPath + '"') start= auto obj= LocalSystem | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Failed to create ServerPanelV4Agent.' }
Start-Service ServerPanelV4Agent
$service = Get-Service ServerPanelV4Agent
@{ service = $service.Name; status = [string]$service.Status; startType = [string]$service.StartType; verifiedAt = (Get-Date).ToUniversalTime().ToString('o') } | ConvertTo-Json | Set-Content -LiteralPath $AcceptancePath -Encoding utf8
if ($service.Status -ne 'Running' -or $service.StartType -ne 'Automatic') { throw 'Service did not reach the expected Running/Automatic state.' }
