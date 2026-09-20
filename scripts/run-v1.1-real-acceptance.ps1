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
        [ValidateSet('PASS_REAL', 'RESOURCE_DETECTED_REAL', 'NOT_EXECUTED_PREEXISTING_PROTECTION', 'FAIL', 'SKIPPED', 'ENV_LIMITATION')]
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
    param([string]$Alias, [ValidateSet('inventory', 'runtime', 'file-smoke', 'marker')][string]$Action, [string]$Role = '')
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

function Add-DetectedResources {
    param([string]$Alias, [string]$EvidencePath)
    $runtime = [string](Get-Content -Raw -LiteralPath $EvidencePath | ConvertFrom-Json).output
    $prefix = 'REAL-' + $Alias.ToUpperInvariant() + '-'
    $checks = @(
        @{ Id = 'PANEL'; Pattern = 'server-panel\.service active=active|process=server-panel\.service pid_present=yes|endpoint=/health response=200\||endpoint=/ready response=200\|'; Label = 'Server Panel service/process or healthy endpoint detected' },
        @{ Id = 'POSTGRES'; Pattern = 'postgresql\.service active=active|server_version='; Label = 'PostgreSQL service or read-only catalog probe detected' },
        @{ Id = 'PROMETHEUS'; Pattern = 'prometheus\.service active=active|endpoint=/-/ready response=200\||endpoint=/api/v1/targets\?state=active response=200\|'; Label = 'Prometheus service or API endpoint detected' },
        @{ Id = 'DOCKER'; Pattern = 'docker\.service active=active|server=[^\r\n]*client=|containers='; Label = 'Docker service or read-only version/info probe detected' },
        @{ Id = 'AGENT'; Pattern = 'server-panel-agent\.service active=active|server-panel-v4-agent\.service active=active|process=server-panel-agent pid_present=yes'; Label = 'Panel Agent service detected' },
        @{ Id = 'RELAY'; Pattern = 'relay\.service active=active|server-panel-relay\.service active=active|process=relay pid_present=yes'; Label = 'Relay service detected' }
    )
    foreach ($check in $checks) {
        if ($runtime -match $check.Pattern) {
            Add-Result ($prefix + $check.Id + '-DETECTED') 'RESOURCE_DETECTED_REAL' $Alias ($check.Label + '; sanitized evidence: ' + $EvidencePath) ''
        }
    }
}

function Add-NonDestructiveRuntimeResults {
    param([string]$Alias, [string]$EvidencePath)
    $runtime = [string](Get-Content -Raw -LiteralPath $EvidencePath | ConvertFrom-Json).output
    $prefix = 'REAL-' + $Alias.ToUpperInvariant() + '-'
    if ($runtime -match 'endpoint=/-/ready response=200\|') {
        Add-Result ($prefix + 'PROMETHEUS-READY') 'PASS_REAL' $Alias 'Prometheus /-/ready returned HTTP 200 from the real node.' ''
    }
    if ($runtime -match 'endpoint=/api/v1/targets\?state=active response=200\|' -and $runtime -match '"health":"up"') {
        Add-Result ($prefix + 'PROMETHEUS-TARGET') 'PASS_REAL' $Alias 'Prometheus active-target API returned a real UP target.' ''
    }
    if ($runtime -match 'endpoint=/api/v1/query\?query=up response=200\|' -and $runtime -match '"result"') {
        Add-Result ($prefix + 'PROMQL-CURRENT') 'PASS_REAL' $Alias 'Prometheus instant query returned a real result.' ''
    }
    if ($runtime -match 'server=\S+ client=\S+' -and $runtime -match 'containers=\d+') {
        Add-Result ($prefix + 'DOCKER-HOST-READ') 'PASS_REAL' $Alias 'Docker version/info/ps read-only probes completed on the real node; no workload mutation was attempted.' ''
    }
    if ($runtime -match 'server_version=[^\r\n]+is_superuser=on') {
        Add-Result ($prefix + 'POSTGRES-CATALOG-READ') 'PASS_REAL' $Alias 'PostgreSQL catalog version/status query completed read-only as the catalog observer.' ''
    }
    if ($runtime -match 'server-panel-agent\.service active=active') {
        Add-Result ($prefix + 'AGENT-SERVICE-READ') 'PASS_REAL' $Alias 'Panel Agent systemd state was observed as active with exit status 0.' ''
    }
    if ($runtime -match 'endpoint=/health response=200\|' -or $runtime -match 'endpoint=/ready response=200\|') {
        Add-Result ($prefix + 'PANEL-HEALTH') 'PASS_REAL' $Alias 'Panel health/readiness endpoint returned HTTP 200 from the real node.' ''
    }
    if ($runtime -match 'endpoint=/metrics response=200\|') {
        Add-Result ($prefix + 'PANEL-METRICS') 'PASS_REAL' $Alias 'Panel metrics endpoint returned HTTP 200 from the real node.' ''
    }
    if ($runtime -match 'process=server-panel\.service pid_present=yes exe=.*node') {
        Add-Result ($prefix + 'PANEL-V11-IDENTITY') 'FAIL' $Alias 'The active server-panel.service resolves to a Node runtime rather than the current Go V1.1 panel binary.' 'RUNTIME_IDENTITY_MISMATCH'
    }
    if ($runtime -match 'process=server-panel\.service pid_present=yes' -and $runtime -match 'sqlite_fd_matches=[1-9]') {
        Add-Result ($prefix + 'SQLITE-RUNTIME-REAL') 'FAIL' $Alias 'The active Panel process holds SQLite database file descriptors; current V1.1 PostgreSQL-only runtime could not be established.' 'SQLITE_RUNTIME_DETECTED'
    } elseif ($runtime -match 'process=server-panel\.service pid_present=yes exe=.*(?:/panel|\\panel)(?:\s|$)' -and $runtime -match 'sqlite_fd_matches=0') {
        Add-Result ($prefix + 'SQLITE-RUNTIME-REAL') 'PASS_REAL' $Alias 'Current Panel process was observed with no SQLite database file descriptors.' ''
    }
    if ($runtime -match '(?m)^LISTEN\s+\S+\s+\S+\s+127\.0\.0\.1:9090\s') {
        Add-Result ($prefix + 'PROMETHEUS-BIND-PRIVATE') 'PASS_REAL' $Alias 'Prometheus is bound to loopback/private address in the real socket inventory.' ''
    } elseif ($runtime -match '(?m)^LISTEN\s+\S+\s+\S+\s+(?:\*|0\.0\.0\.0|\[::\]):9090\s') {
        Add-Result ($prefix + 'PROMETHEUS-BIND-PUBLIC') 'FAIL' $Alias 'Prometheus appears bound beyond loopback/private scope; existing configuration was not modified.' 'PROMETHEUS_PUBLIC_BIND'
    }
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
                $runtimeOk = Invoke-RemotePhaseA $target.Alias 'runtime'
                if ($runtimeOk) {
                    $runtimeEvidence = Join-Path $runRoot ('preflight/' + $target.Alias + '-runtime.json')
                    Add-DetectedResources $target.Alias $runtimeEvidence
                    Add-NonDestructiveRuntimeResults $target.Alias $runtimeEvidence
                }
                $fileSmokeOk = Invoke-RemotePhaseA $target.Alias 'file-smoke'
                if ($fileSmokeOk) {
                    $fileEvidence = Join-Path $runRoot ('preflight/' + $target.Alias + '-file-smoke.json')
                    $fileOutput = [string](Get-Content -Raw -LiteralPath $fileEvidence | ConvertFrom-Json).output
                    if ($fileOutput -match 'create=PASS read=PASS' -and $fileOutput -match 'move=PASS' -and $fileOutput -match 'symlink_escape=REJECTED' -and $fileOutput -match 'cleanup=TRAP') {
                        Add-Result ('REAL-' + $target.Alias.ToUpperInvariant() + '-FILES-SAFE') 'PASS_REAL' $target.Alias 'Acceptance-only file create/read/stat/move/symlink-boundary/cleanup smoke passed below /tmp/server-panel-acceptance.' ''
                    } else {
                        Add-Result ('REAL-' + $target.Alias.ToUpperInvariant() + '-FILES-SAFE') 'FAIL' $target.Alias 'File smoke output did not prove every bounded operation and cleanup.' 'FILES_SAFE_PATH_FAILED'
                    }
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
    if ($Name -eq 'browser') {
        Invoke-BrowserPhase
        return
    }
    $protected = @('postgres', 'bootstrap', 'software', 'offline', 'kubernetes')
    if ($protected -contains $Name) {
        Add-Result ('REAL-' + $Name.ToUpperInvariant()) 'NOT_EXECUTED_PREEXISTING_PROTECTION' ($Name + ' target') 'Existing workloads are present on the authorized nodes; destructive or lifecycle-changing acceptance was intentionally not executed.' 'PREEXISTING_WORKLOAD_PROTECTION'
        return
    }
    # Remaining phases stay fail-closed until their specific read-only adapter
    # is wired to the formal V8 service and acceptance credentials are supplied.
    Add-Result ('REAL-' + $Name.ToUpperInvariant()) 'ENV_LIMITATION' ($Name + ' target') 'No executable V8 business-chain adapter is configured; no remote action was attempted.' 'TARGET_ADAPTER_MISSING'
}

function Invoke-BrowserPhase {
    $browserOutput = Join-Path $runRoot 'browser'
    New-Item -ItemType Directory -Path $browserOutput -Force | Out-Null
    $baseUrl = [Environment]::GetEnvironmentVariable('PANEL_ACCEPTANCE_BASE_URL')
    # Derive the URL only from the real web01 runtime evidence collected in
    # this run. No default localhost or guessed port may produce PASS_REAL.
    if ([string]::IsNullOrWhiteSpace($baseUrl)) {
        $runtimePath = Join-Path $runRoot 'preflight/web01-runtime.json'
        $labRaw = if (Test-Path -LiteralPath $ConfigPath) { Get-Content -Raw -LiteralPath $ConfigPath } else { '' }
        $hostMatch = [regex]::Match($labRaw, '(?im)^\s*host\s*:\s*([^\s#]+)\s*$')
        if (Test-Path -LiteralPath $runtimePath -and $hostMatch.Success) {
            $runtimeOutput = [string](Get-Content -Raw -LiteralPath $runtimePath | ConvertFrom-Json).output
            $redirect = [regex]::Match($runtimeOutput, 'port=\d+\s+endpoint=/health\s+response=308\|[^|]+\|(?<location>https?://[^/|]+)')
            $listen = [regex]::Match($runtimeOutput, '(?m)^LISTEN\s+\S+\s+\S+\s+\*:(?<port>\d+)\s')
            if ($redirect.Success) {
                try {
                    $redirectUrl = [uri]$redirect.Groups['location'].Value
                    $baseUrl = '{0}://{1}:{2}' -f $redirectUrl.Scheme, $hostMatch.Groups[1].Value, $redirectUrl.Port
                } catch { $baseUrl = '' }
            } elseif ($listen.Success) {
                $baseUrl = 'http://{0}:{1}' -f $hostMatch.Groups[1].Value, $listen.Groups['port'].Value
            }
        }
    }
    if ([string]::IsNullOrWhiteSpace($baseUrl)) {
        Add-Result 'BROWSER-LAUNCH' 'ENV_LIMITATION' 'web01' 'No PANEL_ACCEPTANCE_BASE_URL was supplied and the current run did not expose a runtime-derived Panel listener.' 'PANEL_URL_MISSING'
        return
    }
    try { [void]([uri]$baseUrl) } catch {
        Add-Result 'BROWSER-LAUNCH' 'FAIL' 'web01' 'PANEL_ACCEPTANCE_BASE_URL is not a valid absolute URL; no browser connection was attempted.' 'PANEL_URL_INVALID'
        return
    }
    $runner = Join-Path $repo 'acceptance/browser/run-browser-acceptance.mjs'
    if (-not (Test-Path -LiteralPath $runner) -or -not (Test-Path -LiteralPath (Join-Path $repo 'frontend/node_modules/playwright'))) {
        Add-Result 'BROWSER-LAUNCH' 'ENV_LIMITATION' 'web01' 'Playwright runner or dependency is not installed; no browser connection was attempted.' 'PLAYWRIGHT_MISSING'
        return
    }
    $raw = & node $runner '--base-url' $baseUrl '--output' $browserOutput 2>&1 | Out-String
    $exitCode = $LASTEXITCODE
    $summaryPath = Join-Path $browserOutput 'summary.json'
    if (-not (Test-Path -LiteralPath $summaryPath)) {
        Add-Result 'BROWSER-LAUNCH' 'FAIL' 'web01' 'Browser runner did not produce a sanitized summary.' 'BROWSER_SUMMARY_MISSING'
        return
    }
    try { $browserSummary = Get-Content -Raw -LiteralPath $summaryPath | ConvertFrom-Json } catch {
        Add-Result 'BROWSER-LAUNCH' 'FAIL' 'web01' 'Browser runner summary is invalid JSON.' 'BROWSER_SUMMARY_INVALID'
        return
    }
    foreach ($item in @($browserSummary.results)) {
        $status = [string]$item.status
        if ($status -notin @('PASS_REAL', 'FAIL', 'ENV_LIMITATION', 'SKIPPED')) { $status = 'FAIL' }
        $evidence = [string]$item.evidence
        if ($browserSummary.baseURL) { $evidence = $evidence + ' base_origin=' + [string]$browserSummary.baseURL }
        Add-Result ('BROWSER-' + [string]$item.testId) $status 'web01' $evidence ([string]$item.errorCode)
    }
    if (@($browserSummary.results).Count -eq 0) {
        Add-Result 'BROWSER-LAUNCH' 'FAIL' 'web01' 'Browser runner returned an empty result set.' 'BROWSER_EMPTY_RESULTS'
    }
}

try {
    Push-Location $repo
    if ($Phase -eq 'preflight' -or $Phase -eq 'all' -or $Phase -eq 'browser') { Invoke-Preflight }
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
    $protected = @($results | Where-Object Status -eq 'NOT_EXECUTED_PREEXISTING_PROTECTION')
    Write-Host ('Acceptance run: {0}' -f $RunId)
    Write-Host ('Summary: {0}' -f (Join-Path $runRoot 'summary.json'))
    Write-Host ('PASS_REAL={0} RESOURCE_DETECTED_REAL={1} NOT_EXECUTED_PREEXISTING_PROTECTION={2} FAIL={3} ENV_LIMITATION={4} SKIPPED={5}' -f @(
        @($results | Where-Object Status -eq 'PASS_REAL').Count,
        @($results | Where-Object Status -eq 'RESOURCE_DETECTED_REAL').Count,
        $protected.Count,
        $failures.Count,
        $limitations.Count,
        @($results | Where-Object Status -eq 'SKIPPED').Count
    ))
    if ($failures.Count -gt 0) { exit 1 }
    if ($limitations.Count -gt 0 -or $protected.Count -gt 0) { exit 2 }
    exit 0
} finally {
    Pop-Location
}
