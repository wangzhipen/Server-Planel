[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path

# The panel production composition root is PostgreSQL-only. SQLite is allowed
# only for migration sources, fixtures and tests. The legacy file-copy backup
# implementation is retained solely for isolated compatibility tests; panel
# startup must use NewPostgresService and never NewService.
$runtimeRoots = @(
    'cmd/panel',
    'internal/aiops',
    'internal/ai',
    'internal/taskcenter',
    'internal/web',
    'internal/service',
    'internal/repository',
    'internal/postgres'
) | ForEach-Object { Join-Path $repo $_ }
$forbidden = 'modernc\.org/sqlite|mattn/go-sqlite3|sql\.Open\s*\(\s*"sqlite"|VACUUM\s+INTO|sqlite\.(Backup|NewRestore)'
$violations = @()
foreach ($root in $runtimeRoots) {
    if (-not (Test-Path $root)) { continue }
    $violations += @(Get-ChildItem -LiteralPath $root -Recurse -File -Filter '*.go' |
        Where-Object { $_.Name -notlike '*_test.go' -and $_.FullName -notlike '*internal\postgres\migrate.go' } |
        Select-String -Pattern $forbidden)
}
if ($violations.Count -gt 0) {
    $violations | ForEach-Object { Write-Error ("SQLite runtime reference: {0}:{1}: {2}" -f $_.Path, $_.LineNumber, $_.Line.Trim()) }
    exit 1
}

$panelMain = Join-Path $repo 'cmd/panel/main.go'
$panelText = Get-Content -Raw -LiteralPath $panelMain
if ($panelText -notmatch 'backup\.NewPostgresService\(' -or $panelText -match 'backup\.NewService\(') {
    throw 'panel composition must use PostgreSQL backup service and cannot wire the SQLite compatibility constructor'
}

$compatPath = Join-Path $repo 'internal/backup/service.go'
$compatHits = @()
if (Test-Path $compatPath) {
    $compatHits = @(Select-String -LiteralPath $compatPath -Pattern $forbidden)
}
Write-Host ("sqlite runtime gate: PASS (production direct SQLite references=0; compatibility-only backup references={0}; migration/fixture/test references excluded)" -f $compatHits.Count)
