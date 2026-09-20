[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $builder = Get-Content 'internal/ai/context_builder.go' -Raw
    foreach ($required in @('DefaultContextBudget', 'boundedRecentMessages', 'MemoryChars', 'ToolSchemaChars', 'EvidenceChars')) {
        if ($builder -notmatch [regex]::Escape($required)) { throw "context budget control missing: $required" }
    }
    if ($builder -notmatch 'Limit:\s*12') { throw 'relevant memory retrieval is not bounded' }
    & go test ./internal/ai -run 'TestMemory|TestStream|TestContext' -count=1
    if ($LASTEXITCODE -ne 0) { throw 'AI context budget tests failed' }
    Write-Host 'AI context budget gate: PASS'
} finally {
    Pop-Location
}
