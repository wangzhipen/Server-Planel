[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    # High-confidence formats only: field names and short test sentinels are
    # not findings. Documentation, build output, local data and test fixtures
    # are intentionally outside the production runtime scan.
    $roots = @('cmd', 'internal', 'contracts', 'frontend/src', 'frontend/api', 'web/static/generated')
    $patterns = @(
        '-----BEGIN (RSA|EC|OPENSSH|DSA|PGP) PRIVATE KEY-----',
        '\bsk-[A-Za-z0-9]{32,}\b',
        '\bAKIA[0-9A-Z]{16}\b',
        '\b(?:ghp|github_pat)_[A-Za-z0-9_]{30,}\b',
        '(?i:(?:password|api[_-]?key|secret|private[_-]?key|authorization|token)\s*[:=]\s*["''][A-Za-z0-9_+/=-]{16,}["''])'
    )
    $hits = @(& rg -n --hidden -g '!**/*_test.go' -g '!**/*.test.*' -g '!frontend/node_modules/**' -g '!internal/deployment/manifests/**' -- ($patterns -join '|') $roots 2>$null)
    if ($LASTEXITCODE -eq 0 -and $hits.Count -gt 0) {
        $hits | ForEach-Object { Write-Error $_ }
        throw 'high-confidence sensitive literal found in current runtime roots'
    }
    Write-Host 'sensitive scan: PASS (no high-confidence key/private-key/credential literal)'
} finally {
    Pop-Location
}
