[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $required = @('internal/aiops/model.go','internal/aiops/service.go','internal/aiops/store.go','contracts/ai.yaml')
    foreach ($path in $required) { if (-not (Test-Path $path)) { throw "AI Ops plan surface missing: $path" } }
    $contract = Get-Content -Raw contracts/ai.yaml
    foreach ($route in @('ai.ops.plan','ai.ops.detail','ai.ops.execute','ai.ops.observe','ai.ops.cancel')) {
        if ($contract -notmatch [regex]::Escape($route)) { throw "AI Ops route missing from contract: $route" }
    }
    & go test ./internal/aiops -run 'TestPlan' -count=1
    if ($LASTEXITCODE -ne 0) { throw 'AI Ops plan tests failed' }
    Write-Host 'AI Ops Plan Gate: PASS'
} finally { Pop-Location }
