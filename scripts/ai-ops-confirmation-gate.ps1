[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $service = Get-Content -Raw internal/aiops/service.go
    foreach ($needle in @('WaitingConfirmation','ConfirmationToken','gateway.Plan','gateway.Confirm','ErrConfirmation')) {
        if ($service -notmatch [regex]::Escape($needle)) { throw "AI Ops confirmation control missing: $needle" }
    }
    & go test ./internal/aiops -run 'TestPlanExecuteRequiresBoundConfirmation' -count=1
    if ($LASTEXITCODE -ne 0) { throw 'AI Ops confirmation tests failed' }
    Write-Host 'AI Ops Confirmation Gate: PASS'
} finally { Pop-Location }
