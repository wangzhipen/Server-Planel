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
    function Invoke-ParallelGoSteps {
        param([string]$CacheMode = 'normal')

        # Go test, vet and release-target compilation share read-only source and
        # cache inputs. Running these independent checks together removes the
        # serial wait while preserving every command and its failure semantics.
        $cpuCount = [Environment]::ProcessorCount
        $freeMemoryGB = $null
        try {
            $freeMemoryKB = (Get-CimInstance -ClassName Win32_OperatingSystem -ErrorAction Stop).FreePhysicalMemory
            if ($freeMemoryKB) { $freeMemoryGB = [double]$freeMemoryKB / 1MB }
        } catch {
            # Non-Windows shells may not expose Win32_OperatingSystem; CPU-only
            # gating still provides a conservative fallback.
        }
        if ($cpuCount -lt 4 -or $null -eq $freeMemoryGB -or $freeMemoryGB -lt 2) {
            Write-Host ("parallel Go steps disabled (cpu={0}, freeMemoryGB={1}); using bounded serial execution" -f $cpuCount, $freeMemoryGB)
            Invoke-Step 'go test' { & go test ./... } $CacheMode
            Invoke-Step 'go vet' { & go vet ./... } $CacheMode
            Invoke-Step 'release binaries (panel, agent, panelctl)' { & go build ./cmd/panel ./cmd/agent ./cmd/panelctl } $CacheMode
            return
        }
        $jobs = @(
            (Start-Job -ArgumentList @($repo, 'go test', 'test') -ScriptBlock {
                param($root, $step, $kind)
                $timer = [Diagnostics.Stopwatch]::StartNew()
                Set-Location $root
                $output = & go test ./... 2>&1
                $exitCode = $LASTEXITCODE
                $timer.Stop()
                [pscustomobject]@{ Step = $step; Kind = $kind; ExitCode = $exitCode; Seconds = $timer.Elapsed.TotalSeconds; Output = ($output | Out-String) }
            })
            (Start-Job -ArgumentList @($repo, 'go vet', 'vet') -ScriptBlock {
                param($root, $step, $kind)
                $timer = [Diagnostics.Stopwatch]::StartNew()
                Set-Location $root
                $output = & go vet ./... 2>&1
                $exitCode = $LASTEXITCODE
                $timer.Stop()
                [pscustomobject]@{ Step = $step; Kind = $kind; ExitCode = $exitCode; Seconds = $timer.Elapsed.TotalSeconds; Output = ($output | Out-String) }
            })
            (Start-Job -ArgumentList @($repo, 'release binaries (panel, agent, panelctl)', 'build') -ScriptBlock {
                param($root, $step, $kind)
                $timer = [Diagnostics.Stopwatch]::StartNew()
                Set-Location $root
                $output = & go build ./cmd/panel ./cmd/agent ./cmd/panelctl 2>&1
                $exitCode = $LASTEXITCODE
                $timer.Stop()
                [pscustomobject]@{ Step = $step; Kind = $kind; ExitCode = $exitCode; Seconds = $timer.Elapsed.TotalSeconds; Output = ($output | Out-String) }
            })
        )
        $completed = @(Wait-Job -Job $jobs -Timeout 900)
        $pending = @($jobs | Where-Object { $_.State -notin @('Completed', 'Failed', 'Stopped') })
        if ($pending.Count -gt 0) {
            $pending | Stop-Job -ErrorAction SilentlyContinue
            $pending | Remove-Job -Force -ErrorAction SilentlyContinue
            $jobs | Where-Object { $_ -notin $pending } | Remove-Job -Force -ErrorAction SilentlyContinue
            throw ("parallel Go steps timed out after 900s: " + (($pending | ForEach-Object Name) -join ', '))
        }
        $failed = @()
        foreach ($job in $jobs) {
            $result = @(Receive-Job -Job $job) | Where-Object { $_.PSObject.Properties.Name -contains 'ExitCode' } | Select-Object -Last 1
            if (-not $result) {
                $failed += $job.Name
                Write-Host ("{0}: FAIL (no result)" -f $job.Name)
            } elseif ($result.ExitCode -ne 0) {
                $failed += $result.Step
                Write-Host ("{0}: FAIL ({1:n2}s, cache={2})`n{3}" -f $result.Step, $result.Seconds, $CacheMode, $result.Output)
            } else {
                Write-Host ("{0}: PASS ({1:n2}s, cache={2})" -f $result.Step, $result.Seconds, $CacheMode)
            }
            Remove-Job -Job $job -Force
        }
        if ($failed.Count -gt 0) { throw ("parallel Go steps failed: " + ($failed -join ', ')) }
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
    function Get-AffectedRacePackages {
        $resolved = @(& powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/resolve-go-packages.ps1'))
        if ($LASTEXITCODE -ne 0) { throw 'affected Go package resolver failed while selecting targeted race packages' }
        if ($resolved -contains './...') {
            $raceRoots = @('./internal/agentclient', './internal/agenttunnel', './internal/hostconnection', './internal/relay', './internal/remote', './internal/taskcenter', './internal/terminal')
            return @($raceRoots | Where-Object { Test-Path (Join-Path $repo $_) })
        }
        return @($resolved | Where-Object { $_ -match '^\./internal/(hostconnection|agenttunnel|agentclient|relay|runtimeevent|taskcenter|remote|terminal)(/|$)' } | Sort-Object -Unique)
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
        Invoke-Step 'module AI readiness gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/module-ai-readiness-gate.ps1') }
        Invoke-Step 'AI memory security gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-memory-security-gate.ps1') }
        Invoke-Step 'AI context budget gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-context-budget-gate.ps1') }
        Invoke-Step 'AI streaming contract gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-streaming-contract-gate.ps1') }
        Invoke-Step 'AI Ops plan gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-ops-plan-gate.ps1') }
        Invoke-Step 'AI Ops confirmation gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-ops-confirmation-gate.ps1') }
        Invoke-Step 'AI Ops verification gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-ops-verification-gate.ps1') }
        Invoke-Step 'AI Ops safety gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-ops-safety-gate.ps1') }
        Invoke-Step 'SQLite runtime gate (changed surface)' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/check-sqlite-runtime.ps1') }
        $gateTimer.Stop()
        Write-Host ("TOTAL FAST TIME: {0:n2}s" -f $gateTimer.Elapsed.TotalSeconds)
        return
    }

    Invoke-ParallelGoSteps

    if ($Gate -eq 'integration') {
        $racePackages = @(Get-AffectedRacePackages)
        if ($racePackages.Count -gt 0) {
            $env:CGO_ENABLED = '1'
            Invoke-Step ('targeted race (' + ($racePackages -join ', ') + ')') { & go test -race -p 1 @racePackages -count=1 } 'uncached+races'
        } else {
            Write-Host '[targeted race] SKIP (no high-risk Go package changed)'
        }
    }

    Push-Location frontend
    try {
        Invoke-Step 'frontend typecheck' { & npm run typecheck }
        Invoke-Step 'frontend tests' { & npm test -- --run }
        Invoke-Step 'measured performance gate (isolated)' { & npm run performance:gate }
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
    Invoke-Step 'module AI readiness gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/module-ai-readiness-gate.ps1') }
    Invoke-Step 'AI memory security gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-memory-security-gate.ps1') }
    Invoke-Step 'AI context budget gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-context-budget-gate.ps1') }
    Invoke-Step 'AI streaming contract gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-streaming-contract-gate.ps1') }
    Invoke-Step 'AI Ops plan gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-ops-plan-gate.ps1') }
    Invoke-Step 'AI Ops confirmation gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-ops-confirmation-gate.ps1') }
    Invoke-Step 'AI Ops verification gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-ops-verification-gate.ps1') }
    Invoke-Step 'AI Ops safety gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/ai-ops-safety-gate.ps1') }
    Invoke-Step 'SQLite runtime gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/check-sqlite-runtime.ps1') }
    Invoke-Step 'bootstrap security gate' { & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $repo 'scripts/bootstrap-security-gate.ps1') }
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
