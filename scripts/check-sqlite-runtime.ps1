[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$roots = @('cmd/panel', 'internal/service', 'internal/web') | ForEach-Object { Join-Path $repo $_ }
$forbidden = 'sql\.Open\s*\(\s*"sqlite"|modernc\.org/sqlite|NewSQLite[A-Za-z0-9_]*\('
$violations = @()
foreach ($root in $roots) {
    if (-not (Test-Path $root)) { continue }
    $violations += @(Get-ChildItem -LiteralPath $root -Recurse -File -Filter '*.go' |
        Where-Object { $_.Name -notlike '*_test.go' } |
        Select-String -Pattern $forbidden)
}
if ($violations.Count -gt 0) {
    $violations | ForEach-Object { Write-Error ("SQLite runtime reference: {0}:{1}: {2}" -f $_.Path, $_.LineNumber, $_.Line.Trim()) }
    exit 1
}
Write-Host 'sqlite runtime gate: PASS (no SQLite runtime constructor/open in panel wiring, service, or web)'
