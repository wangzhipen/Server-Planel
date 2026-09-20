[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $service = Get-Content -Raw internal/aiops/service.go
    foreach ($needle in @('ErrTargetRequired','ToolAvailable','actor.Role','s.gateway.Invoke')) {
        if ($service -notmatch [regex]::Escape($needle)) { throw "AI Ops safety control missing: $needle" }
    }
    if ($service -match 'exec\.Command|/bin/sh|powershell\.exe') { throw 'AI Ops orchestration must not execute arbitrary shell commands' }
    & go test ./internal/aiops -run 'TestPlanRejectsWriteWithoutExplicitHost|TestPlanOwnershipAndExpiry' -count=1
    if ($LASTEXITCODE -ne 0) { throw 'AI Ops safety tests failed' }
    Write-Host 'AI Ops Safety Gate: PASS'
} finally { Pop-Location }
