[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $memory = Get-Content 'internal/ai/memory.go' -Raw
    $handler = Get-Content 'internal/api/ai_handler.go' -Raw
    $service = Get-Content 'internal/service/ai/service.go' -Raw
    foreach ($required in @('ErrMemorySensitive', 'deleted_at', 'expires_at', 'Retrieve', 'scope_id')) {
        if ($memory -notmatch [regex]::Escape($required)) { throw "memory security control missing: $required" }
    }
    if ($memory -match 'SELECT\s+\*\s+FROM\s+ai_memory_entries') { throw 'memory retrieval must use an explicit projection' }
    if ($handler -notmatch 'ListMemory' -or $handler -notmatch 'DeleteMemory') { throw 'memory API handlers missing' }
    if ($service -notmatch 'AuthorizeHost' -and $service -notmatch 'authorizeHost') { throw 'memory host authorization missing' }
    Write-Host 'AI memory security gate: PASS'
} finally {
    Pop-Location
}
