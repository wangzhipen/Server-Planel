[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    Write-Host '[module-ai-readiness] descriptor completeness'
    & go test ./internal/mcp ./internal/aireadiness -run 'Readiness|Descriptor' -count=1
    if ($LASTEXITCODE -ne 0) { throw 'module AI readiness tests failed' }

    $source = Get-Content (Join-Path $repo 'internal/aireadiness/registry.go') -Raw
    foreach ($module in @('host', 'terminal', 'files', 'system', 'docker', 'website', 'database', 'backup', 'software', 'monitoring', 'task', 'applications', 'remote_desktop', 'ai_mcp')) {
        if ($source -notmatch ('"' + [regex]::Escape($module) + '"\s*:')) {
            throw "readiness registry is missing module: $module"
        }
    }
    Write-Host 'module AI readiness gate: PASS (code/descriptor gate; real fixture status remains runtime data)'
} finally {
    Pop-Location
}
