[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $moduleLine = Get-Content go.mod | Where-Object { $_ -match '^\s*module\s+([^\s]+)' } | Select-Object -First 1
    if (-not $moduleLine) { throw 'go.mod module path is missing' }
    $module = ([regex]::Match($moduleLine, '^\s*module\s+([^\s]+)')).Groups[1].Value

    $changed = @()
    $gitErrorAction = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    $upstream = @(git rev-parse --verify --quiet '@{upstream}' 2>$null | Select-Object -First 1)
    $mergeBase = $null
    if ($upstream.Count -gt 0 -and $upstream[0]) {
        $mergeBase = @(git merge-base HEAD $upstream[0] 2>$null | Select-Object -First 1)
    }
    if ($mergeBase) {
        $changed += @(git diff --name-only "$mergeBase...HEAD" -- '*.go' 'go.mod' 'go.sum' 2>$null)
    }
    # Always include the current working tree, including unstaged edits, in
    # addition to committed branch changes from the merge-base.
    $changed += @(git diff --name-only HEAD -- '*.go' 'go.mod' 'go.sum' 2>$null)
    $changed += @(git diff --cached --name-only -- '*.go' 'go.mod' 'go.sum' 2>$null)
    $changed += @(git ls-files --others --exclude-standard -- '*.go' 'go.mod' 'go.sum' 2>$null)
    $ErrorActionPreference = $gitErrorAction
    $changed = @($changed | Where-Object { $_ -and $_ -notmatch '^(data|build|frontend/node_modules|web/static)/' } | Sort-Object -Unique)
    if ($changed.Count -eq 0) { exit 0 }
    if ($changed | Where-Object { $_ -in @('go.mod', 'go.sum') -or $_ -match '^(contracts|internal/contract|internal/runtimecontract|internal/api/generated)/' }) {
        './...'
        exit 0
    }

    $files = Get-ChildItem -Path . -Recurse -File -Filter '*.go' | Where-Object {
        $_.FullName -notmatch '[\\/](\.git|build|data|frontend[\\/]node_modules|web[\\/]static)[\\/]'
    }
    $packageByDir = @{}
    $importsByPackage = @{}
    foreach ($file in $files) {
        $dir = $file.DirectoryName
        if (-not $packageByDir.ContainsKey($dir)) {
            $relative = $dir.Substring($repo.Length).TrimStart('\', '/').Replace('\', '/')
            if ($relative -eq '') { $relative = '.' }
            $packageByDir[$dir] = if ($relative -eq '.') { $module } else { "$module/$relative" }
            $importsByPackage[$packageByDir[$dir]] = [Collections.Generic.HashSet[string]]::new()
        }
        $content = Get-Content -Raw -LiteralPath $file.FullName
        foreach ($match in [regex]::Matches($content, '(?m)^\s*"([^"]+)"')) {
            [void]$importsByPackage[$packageByDir[$dir]].Add($match.Groups[1].Value)
        }
        foreach ($match in [regex]::Matches($content, '(?m)^\s*[^/\r\n]*\s+"([^"]+)"')) {
            [void]$importsByPackage[$packageByDir[$dir]].Add($match.Groups[1].Value)
        }
    }

    $changedPackages = [Collections.Generic.HashSet[string]]::new()
    foreach ($path in $changed) {
        $full = Join-Path $repo $path
        if (-not (Test-Path -LiteralPath $full)) { continue }
        $dir = (Get-Item -LiteralPath $full).DirectoryName
        if ($packageByDir.ContainsKey($dir)) { [void]$changedPackages.Add($packageByDir[$dir]) }
    }
    if ($changedPackages.Count -eq 0) { exit 0 }

    # Reverse import graph: if A imports changed B, A's tests are affected.
    $reverse = @{}
    foreach ($pkg in $importsByPackage.Keys) {
        foreach ($dependency in $importsByPackage[$pkg]) {
            if ($dependency.StartsWith($module + '/')) {
                if (-not $reverse.ContainsKey($dependency)) { $reverse[$dependency] = [Collections.Generic.HashSet[string]]::new() }
                [void]$reverse[$dependency].Add($pkg)
            }
        }
    }
    $affected = [Collections.Generic.HashSet[string]]::new()
    $queue = [Collections.Generic.Queue[string]]::new()
    foreach ($pkg in $changedPackages) { [void]$affected.Add($pkg); $queue.Enqueue($pkg) }
    while ($queue.Count -gt 0) {
        $current = $queue.Dequeue()
        if (-not $reverse.ContainsKey($current)) { continue }
        foreach ($parent in $reverse[$current]) {
            if ($affected.Add($parent)) { $queue.Enqueue($parent) }
        }
    }
    $affected | Sort-Object | ForEach-Object {
        if ($_ -eq $module) { './' } else { './' + $_.Substring($module.Length + 1) }
    }
} finally {
    Pop-Location
}
