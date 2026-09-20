[CmdletBinding()]
param(
    [ValidateSet('preflight', 'postgres', 'bootstrap', 'monitoring', 'agent', 'software', 'offline', 'ai', 'ai-ops', 'kubernetes', 'browser', 'security', 'all')]
    [string]$Phase = 'preflight',
    [string]$ConfigPath = '',
    [string]$OutputRoot = '',
    [string]$RunId = '',
    [switch]$CreateMarkers
)

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if ([string]::IsNullOrWhiteSpace($ConfigPath)) { $ConfigPath = Join-Path $repo 'acceptance/lab.local.yaml' }
if ([string]::IsNullOrWhiteSpace($OutputRoot)) { $OutputRoot = Join-Path $repo 'acceptance-results' }
if ([string]::IsNullOrWhiteSpace($RunId)) { $RunId = (Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssfffZ') }
if ($RunId -notmatch '^[A-Za-z0-9._-]+$') { throw 'RunId contains unsupported characters' }

$outputParent = if ([IO.Path]::IsPathRooted($OutputRoot)) { $OutputRoot } else { Join-Path $repo $OutputRoot }
if (-not (Test-Path $outputParent)) { New-Item -ItemType Directory -Path $outputParent -Force | Out-Null }
$runRoot = Join-Path ((Resolve-Path $outputParent).Path) $RunId
New-Item -ItemType Directory -Path $runRoot -Force | Out-Null

$startedAt = (Get-Date).ToUniversalTime()
$results = [System.Collections.Generic.List[object]]::new()
$capabilities = [ordered]@{}
$phaseNames = @('postgres', 'bootstrap', 'monitoring', 'agent', 'software', 'offline', 'ai', 'ai-ops', 'kubernetes', 'browser', 'security')

function Add-Result {
    param(
        [string]$TestId,
        [ValidateSet('PASS_REAL', 'FAIL', 'SKIPPED', 'ENV_LIMITATION')]
        [string]$Status,
        [string]$TargetRole,
        [string]$Evidence,
        [string]$ErrorCode = ''
    )
    $now = (Get-Date).ToUniversalTime()
    $results.Add([ordered]@{
        TestId = $TestId
        Status = $Status
        StartedAt = $startedAt.ToString('o')
        FinishedAt = $now.ToString('o')
        TargetRole = $TargetRole
        Evidence = $Evidence
        ErrorCode = $ErrorCode
    })
}

function Write-SafeJson {
    param([string]$Path, [object]$Value)
    $parent = Split-Path $Path -Parent
    if (-not (Test-Path $parent)) { New-Item -ItemType Directory -Path $parent -Force | Out-Null }
    $Value | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $Path -Encoding utf8
}

function Test-CommandAvailable([string]$Name, [string[]]$ProbeArgs = @()) {
    $command = Get-Command $Name -ErrorAction SilentlyContinue
    $probeExitCode = $null
    if ($command -and $ProbeArgs.Count -gt 0) {
        & $command.Source @ProbeArgs *> $null
        $probeExitCode = $LASTEXITCODE
    }
    $usable = [bool]$command -and ($ProbeArgs.Count -eq 0 -or $probeExitCode -eq 0)
    return [ordered]@{
        name = $Name
        commandAvailable = [bool]$command
        probePassed = if ($ProbeArgs.Count -eq 0) { $null } else { $probeExitCode -eq 0 }
        available = $usable
        source = if ($command) { [string]$command.Source } else { '' }
    }
}

function Read-LabSafety {
    if (-not (Test-Path -LiteralPath $ConfigPath)) {
        return [ordered]@{ exists = $false; safe = $false; reason = 'LAB_CONFIG_MISSING' }
    }
    $raw = Get-Content -LiteralPath $ConfigPath -Raw
    $production = [regex]::Match($raw, '(?im)^\s*isProduction\s*:\s*(true|false)\s*$')
    $marker = [regex]::Match($raw, '(?im)^\s*acceptanceMarkerRequired\s*:\s*(true|false)\s*$')
    if (-not $production.Success -or $production.Groups[1].Value.ToLowerInvariant() -ne 'false') {
        return [ordered]@{ exists = $true; safe = $false; reason = 'PRODUCTION_FLAG_NOT_FALSE' }
    }
    if (-not $marker.Success -or $marker.Groups[1].Value.ToLowerInvariant() -ne 'true') {
        return [ordered]@{ exists = $true; safe = $false; reason = 'ACCEPTANCE_MARKER_REQUIRED' }
    }
    if ($raw -match '(?im)^\s*(password|token|api[_-]?key|private[_-]?key|dsn)\s*:') {
        return [ordered]@{ exists = $true; safe = $false; reason = 'SECRET_FIELD_IN_CONFIG' }
    }
    return [ordered]@{ exists = $true; safe = $true; reason = '' }
}

function Invoke-RemotePhaseA {
    param([string]$Alias, [ValidateSet('inventory', 'marker')][string]$Action, [string]$Role = '')
    $args = @('run', './cmd/panel-acceptance', '-action', $Action, '-host', $Alias)
    if ($Role) { $args += @('-role', $Role) }
    $raw = & go @args 2>&1 | Out-String
    if ($LASTEXITCODE -ne 0) {
        Add-Result ('REAL-' + $Alias.ToUpperInvariant() + '-' + $Action.ToUpperInvariant()) 'FAIL' $Alias 'Acceptance transport process failed without recording command output.' 'TRANSPORT_PROCESS_FAILED'
        return $false
    }
    try { $response = $raw | ConvertFrom-Json } catch {
        Add-Result ('REAL-' + $Alias.ToUpperInvariant() + '-' + $Action.ToUpperInvariant()) 'FAIL' $Alias 'Acceptance transport returned invalid JSON.' 'TRANSPORT_INVALID_OUTPUT'
        return $false
    }
    if ($response.status -ne 'PASS_REAL') {
        $code = if ($response.errorCode) { [string]$response.errorCode } else { 'TRANSPORT_FAILED' }
        Add-Result ('REAL-' + $Alias.ToUpperInvariant() + '-' + $Action.ToUpperInvariant()) 'FAIL' $Alias ('Acceptance transport failed: ' + $code) $code
        return $false
    }
    $evidencePath = Join-Path $runRoot ('preflight/' + $Alias + '-' + $Action + '.json')
    Write-SafeJson $evidencePath $response
    Add-Result ('REAL-' + $Alias.ToUpperInvariant() + '-' + $Action.ToUpperInvariant()) 'PASS_REAL' $Alias ('Sanitized evidence: ' + $evidencePath) ''
    return $true
}

function Invoke-Preflight {
    $names = @('docker', 'podman', 'wsl', 'wsl.exe', 'ssh', 'scp', 'postgres', 'psql', 'pg_dump', 'pg_restore', 'prometheus', 'kubectl', 'kind', 'minikube', 'vboxmanage', 'vmrun')
    foreach ($name in $names) {
        $probeArgs = if ($name -in @('wsl', 'wsl.exe')) { @('--status') } else { @() }
        $capabilities[$name] = Test-CommandAvailable $name $probeArgs
    }
    $capabilities['services'] = @(Get-Service -ErrorAction SilentlyContinue |
        Where-Object { $_.Name -match 'postgres|prometheus|docker|containerd' } |
        Select-Object Name, Status, StartType)
    $lab = Read-LabSafety
    $capabilities['lab'] = $lab
    $capabilities['productionTargetRefused'] = $true
    Write-SafeJson (Join-Path $runRoot 'preflight/capabilities.json') $capabilities
    if ($lab.safe) {
        Add-Result 'PRE-001' 'PASS_REAL' 'local acceptance runner' 'Configuration explicitly marks the lab non-production and requires an acceptance marker.'
    } else {
        Add-Result 'PRE-001' 'ENV_LIMITATION' 'local acceptance runner' ('Safe disposable lab is not configured: ' + $lab.reason) $lab.reason
    }
    foreach ($entry in $capabilities.GetEnumerator() | Where-Object { $_.Value -is [hashtable] -or $_.Value -is [System.Collections.Specialized.OrderedDictionary] }) {
        if ($entry.Key -eq 'lab') { continue }
        $status = if ($entry.Value.available) { 'PASS_REAL' } else { 'ENV_LIMITATION' }
        $errorCode = if ($entry.Value.available) { '' } else { 'CAPABILITY_MISSING' }
        $evidence = if (-not $entry.Value.commandAvailable) {
            'Command not found by Get-Command'
        } elseif ($entry.Value.probePassed -eq $false) {
            'Command discovered but safe capability probe failed: ' + $entry.Value.source
        } else {
            'Command discovered by Get-Command: ' + $entry.Value.source
        }
        Add-Result ('PRE-CAP-' + $entry.Key.Replace('.', '-')) $status 'local build host' $evidence $errorCode
    }
    $credentialsPresent = @('WEB01', 'LB01' | ForEach-Object {
        [bool][Environment]::GetEnvironmentVariable(("SP_ACCEPT_{0}_USER" -f $_)) -and [bool][Environment]::GetEnvironmentVariable(("SP_ACCEPT_{0}_PASSWORD" -f $_))
    })
    if ($lab.safe -and ($credentialsPresent -contains $true)) {
        foreach ($target in @(@{Alias='web01'; Role='PANEL_NODE'}, @{Alias='lb01'; Role='MANAGED_LINUX_NODE'})) {
            if (-not [bool][Environment]::GetEnvironmentVariable(("SP_ACCEPT_{0}_PASSWORD" -f $target.Alias.ToUpperInvariant()))) {
                Add-Result ('REAL-' + $target.Alias.ToUpperInvariant() + '-CONNECTIVITY') 'ENV_LIMITATION' $target.Alias 'Credential environment variable is missing; no connection attempted.' 'CREDENTIAL_MISSING'
                continue
            }
            $inventoryOk = Invoke-RemotePhaseA $target.Alias 'inventory'
            if ($inventoryOk) {
                $inventoryPath = Join-Path $runRoot ('preflight/' + $target.Alias + '-inventory.json')
                $inventory = Get-Content -Raw -LiteralPath $inventoryPath | ConvertFrom-Json
                $markerPresent = $inventory.output -match '---PANEL_MARKER---\s*SERVER_PANEL_ACCEPTANCE_ONLY'
                if ($markerPresent) {
                    Add-Result ('REAL-' + $target.Alias.ToUpperInvariant() + '-MARKER') 'PASS_REAL' $target.Alias 'Acceptance marker was present in read-only inventory.' ''
                } elseif ($CreateMarkers) {
                    [void](Invoke-RemotePhaseA $target.Alias 'marker' $target.Role)
                } else {
                    Add-Result ('REAL-' + $target.Alias.ToUpperInvariant() + '-MARKER') 'ENV_LIMITATION' $target.Alias 'Acceptance marker is missing; rerun with -CreateMarkers after reviewing inventory.' 'MARKER_MISSING'
                }
            }
        }
    } else {
        foreach ($target in @('web01', 'lb01')) {
            Add-Result ('REAL-' + $target.ToUpperInvariant() + '-CONNECTIVITY') 'ENV_LIMITATION' $target 'Disposable lab credentials were not supplied through environment; no connection attempted.' 'CREDENTIAL_MISSING'
        }
    }
}

function Invoke-Phase([string]$Name) {
    $lab = Read-LabSafety
    if (-not $lab.safe) {
        Add-Result ('REAL-' + $Name.ToUpperInvariant()) 'ENV_LIMITATION' ($Name + ' target') ('Real phase refused before any connection or mutation: ' + $lab.reason) $lab.reason
        return
    }
    # Real phase adapters are deliberately fail-closed until a target with the
    # required marker and credentials supplied outside Git is configured. This
    # prevents an automated acceptance run from turning an AUTO test into a
    # false PASS_REAL or connecting to an unknown host.
    Add-Result ('REAL-' + $Name.ToUpperInvariant()) 'ENV_LIMITATION' ($Name + ' target') 'No executable disposable target adapter is configured; no remote action was attempted.' 'TARGET_ADAPTER_MISSING'
}

try {
    Push-Location $repo
    if ($Phase -eq 'preflight' -or $Phase -eq 'all') { Invoke-Preflight }
    $requested = if ($Phase -eq 'all') { $phaseNames } elseif ($Phase -eq 'preflight') { @() } else { @($Phase) }
    foreach ($name in $requested) { Invoke-Phase $name }
    $finishedAt = (Get-Date).ToUniversalTime()
    $summary = [ordered]@{
        runId = $RunId
        phase = $Phase
        startedAt = $startedAt.ToString('o')
        finishedAt = $finishedAt.ToString('o')
        configPath = $ConfigPath
        secretsRecorded = $false
        productionTargetRefused = $true
        capabilities = $capabilities
        results = @($results)
    }
    Write-SafeJson (Join-Path $runRoot 'summary.json') $summary
    foreach ($group in $results | Group-Object { $_.TestId.Split('-')[0].ToLowerInvariant() }) {
        Write-SafeJson (Join-Path $runRoot ($group.Name + '/summary.json')) ([ordered]@{ results = @($group.Group) })
    }
    $failures = @($results | Where-Object Status -eq 'FAIL')
    $limitations = @($results | Where-Object Status -eq 'ENV_LIMITATION')
    Write-Host ('Acceptance run: {0}' -f $RunId)
    Write-Host ('Summary: {0}' -f (Join-Path $runRoot 'summary.json'))
    Write-Host ('PASS_REAL={0} FAIL={1} ENV_LIMITATION={2} SKIPPED={3}' -f @(
        @($results | Where-Object Status -eq 'PASS_REAL').Count,
        $failures.Count,
        $limitations.Count,
        @($results | Where-Object Status -eq 'SKIPPED').Count
    ))
    if ($failures.Count -gt 0) { exit 1 }
    if ($limitations.Count -gt 0) { exit 2 }
    exit 0
} finally {
    Pop-Location
}
