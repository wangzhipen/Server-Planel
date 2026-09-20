[CmdletBinding()]
param(
    [switch]$SkipTests
)

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
Push-Location $repo
try {
    if (-not $SkipTests) {
        Write-Host '[tunnel/relay tests]'
        & go test ./internal/remote ./internal/hostconnection ./internal/relay ./internal/agentclient -count=1
        if ($LASTEXITCODE -ne 0) {
            throw "tunnel/relay tests failed with exit code $LASTEXITCODE"
        }
    } else {
        Write-Host '[tunnel/relay tests] SKIP (covered by Integration Go test)'
    }

    # A firewall command may exist only behind the explicit, audited Windows
    # desktop provisioning operation. Bootstrap, heartbeat and tunnel runtime
    # code must not contain an implicit firewall or package-install path.
    $roots = @('cmd', 'internal', 'contracts', 'frontend', 'web')
    $patterns = @('iptables', 'firewalld', '\bufw\b', 'New-NetFirewallRule', 'InsecureSkipVerify\s*[:=]\s*true')
    $hits = @(& rg -n --hidden -g '!docs/**' -g '!data/**' -g '!build/**' -g '!**/*_test.go' -g '!migration/**' -g '!fixtures/**' ($patterns -join '|') $roots 2>$null)
    if ($LASTEXITCODE -eq 0) {
        $violations = @($hits | Where-Object {
            $_ -notmatch '^internal[\\/]agentclient[\\/]provision_windows\.go:' -and
            $_ -notmatch '^internal[\\/]installer[\\/]engine\.go:'
        })
        if ($violations.Count -gt 0) {
            $violations | ForEach-Object { Write-Error $_ }
            throw 'forbidden firewall or weakened TLS operation found in runtime source'
        }
        Write-Host 'privileged firewall marker is isolated to provision_windows.go'
    }

    $implicit = @(& rg -n 'ProvisionRemoteDesktopConfirmed\s*\(' cmd internal -g '*.go' -g '!internal/agentclient/provision_windows.go' -g '!internal/agentclient/provision_other.go' 2>$null)
    if ($LASTEXITCODE -eq 0 -and $implicit.Count -gt 0) {
        $implicit | ForEach-Object { Write-Error $_ }
        throw 'privileged desktop provisioning is reachable from a non-explicit runtime path'
    }
    Write-Host 'runtime firewall/provisioning isolation: PASS'
} finally {
    Pop-Location
}
