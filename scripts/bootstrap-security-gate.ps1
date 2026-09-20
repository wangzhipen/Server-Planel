[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$bootstrap = Join-Path $repo 'deploy/bootstrap.sh'
$goFiles = @(Get-ChildItem (Join-Path $repo 'internal/installer') -Filter '*.go' -File)
if (-not (Test-Path $bootstrap)) { throw 'deploy/bootstrap.sh is missing' }
$text = Get-Content -Raw -LiteralPath $bootstrap
if ($text -match '(?m)^\s*eval\s') { throw 'bootstrap must not use eval' }
if ($text -notmatch 'set -euo pipefail') { throw 'bootstrap must use strict shell mode' }
if ($text -notmatch '--max-redirs 0') { throw 'bootstrap download must reject redirects' }
if ($text -notmatch 'sha256sum --check') { throw 'bootstrap download must verify sha256' }
if ($text -match '(?i)(password|secret|token)\s*=\s*[^$\r\n]+') { throw 'bootstrap must not contain a secret assignment' }
foreach ($file in $goFiles) {
    $source = Get-Content -Raw -LiteralPath $file.FullName
    if ($source -match '(?m)exec\.Command\([^\n]*\+\s*[^\n]*\)') { throw "possible command construction in $($file.Name)" }
    if ($source -match 'fmt\.Print.*password') { throw "possible password output in $($file.Name)" }
}
& go test ./internal/installer
if ($LASTEXITCODE -ne 0) { throw 'installer security tests failed' }
Write-Host 'bootstrap security gate: PASS'
