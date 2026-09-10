[CmdletBinding()]
param(
    [ValidateSet('fast', 'integration', 'full')]
    [string]$Gate = 'fast',
    [string[]]$GoPackage = @('./internal/...')
)

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    function Invoke-Step([string]$Name, [scriptblock]$Action) {
        $timer = [System.Diagnostics.Stopwatch]::StartNew()
        Write-Host "[$Name]"
        & $Action
        if ($LASTEXITCODE -ne 0) {
            throw "$Name failed with exit code $LASTEXITCODE"
        }
        $timer.Stop()
        Write-Host ("{0}: PASS ({1:n2}s)" -f $Name, $timer.Elapsed.TotalSeconds)
    }

    if ($Gate -eq 'fast') {
        Invoke-Step 'go test (affected packages)' { & go test @GoPackage }
        Push-Location frontend
        try {
            Invoke-Step 'frontend typecheck' { & npm run typecheck }
        } finally {
            Pop-Location
        }
        return
    }

    Invoke-Step 'go test' { & go test ./... }
    Invoke-Step 'go vet' { & go vet ./... }
    Invoke-Step 'go build' { & go build ./... }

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
    Invoke-Step 'contract generation' { & go run ./cmd/contractgen }
    Invoke-Step 'manifest generation' { & go run ./cmd/manifestgen }
    Invoke-Step 'contract gate' { & go run ./cmd/contractgate }
    Invoke-Step 'V8-only source gate' { & go run ./cmd/v8onlygate }

    if ($Gate -eq 'full') {
        Invoke-Step 'go test uncached' { & go test ./... -count=1 }
        $env:CGO_ENABLED = '1'
        Invoke-Step 'go race test' { & go test -race -p 1 ./... -count=1 }
    }
} finally {
    Pop-Location
}
