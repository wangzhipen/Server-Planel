[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $service = Get-Content -Raw internal/aiops/service.go
    foreach ($needle in @('VERIFY_FAILED','Verification','WaitingTask','VERIFICATION_REQUIRED','pendingTask')) {
        if ($service -notmatch [regex]::Escape($needle)) { throw "AI Ops verification control missing: $needle" }
    }
    & go test ./internal/aiops -run 'TestPlanExecuteRequiresBoundConfirmation' -count=1
    if ($LASTEXITCODE -ne 0) { throw 'AI Ops verification tests failed' }
    Write-Host 'AI Ops Verification Gate: PASS'
} finally { Pop-Location }
