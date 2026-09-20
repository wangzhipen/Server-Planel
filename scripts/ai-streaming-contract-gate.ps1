[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $stream = Get-Content 'internal/ai/stream.go' -Raw
    $handler = Get-Content 'internal/api/ai_handler.go' -Raw
    foreach ($required in @('v8-ping', 'Flush', 'context.Canceled', 'RequestID', 'provider_first_byte')) {
        if ($stream -notmatch [regex]::Escape($required)) { throw "streaming contract control missing: $required" }
    }
    if ($handler -notmatch 'text/event-stream') { throw 'AI endpoint does not declare SSE content type' }
    & go test ./internal/ai ./internal/api -run 'TestStream|TestMCPStream|TestChat' -count=1
    if ($LASTEXITCODE -ne 0) { throw 'AI streaming contract tests failed' }
    Write-Host 'AI streaming contract gate: PASS'
} finally {
    Pop-Location
}
