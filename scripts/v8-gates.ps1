[CmdletBinding()]
param(
    [ValidateSet('fast', 'integration', 'full')]
    [string]$Gate = 'fast',
    [string[]]$GoPackage = @()
)

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    $gateTimer = [System.Diagnostics.Stopwatch]::StartNew()
    function Invoke-Step([string]$Name, [scriptblock]$Action, [string]$CacheMode = 'normal') {
        $timer = [System.Diagnostics.Stopwatch]::StartNew()
        Write-Host "[$Name]"
        & $Action
        if ($LASTEXITCODE -ne 0) {
            throw "$Name failed with exit code $LASTEXITCODE"
        }
        $timer.Stop()
        Write-Host ("{0}: PASS ({1:n2}s, cache={2})" -f $Name, $timer.Elapsed.TotalSeconds, $CacheMode)
    }
    function Get-ChangedPaths() {
        $paths = @()
        $gitErrorAction = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        $paths += @(git diff --name-only HEAD 2>$null)
        $paths += @(git diff --cached --name-only 2>$null)
        $paths += @(git ls-files --others --exclude-standard 2>$null)
        $ErrorActionPreference = $gitErrorAction
        return @($paths | Where-Object { $_ } | Sort-Object -Unique)
    }
    function Test-ContractDirty([string[]]$Paths) {
        return @($Paths | Where-Object { $_ -match '^(contracts|cmd/contractgen|internal/contract|internal/runtimecontract|internal/api/generated|frontend/api/generated|frontend/src/api/generated|web/static/generated)/' }).Count -gt 0
    }
    function Test-FrontendChanged([string[]]$Paths) {
        return @($Paths | Where-Object { $_ -match '^frontend/' }).Count -gt 0
    }

    if ($Gate -eq 'fast') {
        $changedPaths = Get-ChangedPaths
        if ($GoPackage.Count -eq 0) {
            $resolved = @(& powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/resolve-go-packages.ps1'))
            if ($LASTEXITCODE -ne 0) { throw 'affected Go package resolver failed' }
            $GoPackage = @($resolved | Where-Object { $_ -match '^\./' })
        }
        if ($GoPackage.Count -gt 0) {
            Invoke-Step 'go test (affected packages, cached)' { & go test @GoPackage }
        } else {
            Write-Host '[go test (affected packages)] SKIP (no Go package changed)'
        }
        Push-Location frontend
        try {
            Invoke-Step 'frontend typecheck (incremental)' { & npm run typecheck }
            if (Test-FrontendChanged $changedPaths) {
                Invoke-Step 'frontend tests (changed surface)' { & npm test -- --run }
            } else {
                Write-Host '[frontend tests (changed surface)] SKIP (no frontend file changed)'
            }
        } finally {
            Pop-Location
        }
        if (Test-ContractDirty $changedPaths) {
            Invoke-Step 'contract generation (dirty)' { & go run ./cmd/contractgen }
        }
        Invoke-Step 'contract dirty check' { & go run ./cmd/contractgate }
        Invoke-Step 'V8-only source gate (changed surface)' { & go run ./cmd/v8onlygate }
        $gateTimer.Stop()
        Write-Host ("TOTAL FAST TIME: {0:n2}s" -f $gateTimer.Elapsed.TotalSeconds)
        return
    }

    Invoke-Step 'go test' { & go test ./... }
    Invoke-Step 'go vet' { & go vet ./... }
    # Tests/vet cover library correctness. Build only shippable command
    # targets so Integration does not compile every library package twice.
    Invoke-Step 'release binaries (panel, agent, panelctl)' { & go build ./cmd/panel ./cmd/agent ./cmd/panelctl }

    Push-Location frontend
    try {
        Invoke-Step 'frontend typecheck' { & npm run typecheck }
        Invoke-Step 'frontend tests' { & npm test -- --run }
        Invoke-Step 'frontend build' { & npm run build }
        Invoke-Step 'panel build' { & npm run build:panel }
        Invoke-Step 'panel asset check' { & npm run assets:check }
    } finally {
        Pop-Location
    }
    $changedPaths = Get-ChangedPaths
    if (Test-ContractDirty $changedPaths) {
        Invoke-Step 'contract generation (dirty)' { & go run ./cmd/contractgen }
    } else {
        Write-Host '[contract generation] SKIP (contract inputs unchanged)'
    }
    Invoke-Step 'manifest generation' { & go run ./cmd/manifestgen }
    Invoke-Step 'contract gate' { & go run ./cmd/contractgate }
    Invoke-Step 'V8-only source gate' { & go run ./cmd/v8onlygate }
    $tunnelGateArgs = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $repo 'scripts/tunnel-security-gate.ps1'))
    if ($Gate -eq 'integration') { $tunnelGateArgs += '-SkipTests' }
    Invoke-Step 'tunnel/relay security gate' { & powershell @tunnelGateArgs }

    if ($Gate -eq 'full') {
        Invoke-Step 'go test uncached' { & go test ./... -count=1 } 'uncached'
        $env:CGO_ENABLED = '1'
        Invoke-Step 'go race test' { & go test -race -p 1 ./... -count=1 } 'uncached+races'
        Invoke-Step 'sensitive scan' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/sensitive-scan.ps1') }
    }
    $gateTimer.Stop()
    Write-Host ("TOTAL {0} TIME: {1:n2}s" -f $Gate.ToUpperInvariant(), $gateTimer.Elapsed.TotalSeconds)
} finally {
    Pop-Location
}
