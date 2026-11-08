package panelmigrate

import "strings"

// The scripts take only values checked by NormalizeURL (letters, digits,
// dots, dashes, a port) and the hex secret, so quoting them is enough.

const linuxDir = "/var/lib/server-panel-migration"

// linuxWatch runs detached (a transient systemd unit) with the Agent's
// config, binary, service and current panel host as arguments.
const linuxWatch = `CFG=$1; BIN=$2; SVC=$3; OLDHOST=$4
M=/var/lib/server-panel-migration
NEW='@NEW@'; NEWHOST='@NEWHOST@'; TAG='@TAG@'
st() { printf '%s %s %s\n' "$1" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "${2:-}" > "$M/status"; }
end=$(( $(date +%s) + 604800 ))
st waiting
while [ "$(date +%s)" -lt "$end" ]; do
  n=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
  got=$(curl --noproxy '*' -fsS --connect-timeout 5 -m 10 "$NEW/migration-proof?nonce=$n" 2>/dev/null || true)
  want=$(printf '%s:%s:proof' "$TAG" "$n" | sha256sum | cut -d' ' -f1)
  if [ -n "$got" ] && [ "$got" = "$want" ]; then
    cp -p "$CFG" "$M/config.before.json"
    sed -e "s#\(\"panelUrl\"[[:space:]]*:[[:space:]]*\"\)[^\"]*\"#\1$NEW\"#" "$CFG" > "$M/config.new"
    if [ "$OLDHOST" != "$NEWHOST" ]; then
      OLDRE=$(printf '%s' "$OLDHOST" | sed 's/[.]/\\./g')
      sed -i -e "s#//$OLDRE\([:/\"]\)#//$NEWHOST\1#g" "$M/config.new"
    fi
    cat "$M/config.new" > "$CFG"
    rm -f "$M/config.new"
    if ! grep -q "\"panelUrl\": *\"$NEW\"" "$CFG" || ! "$BIN" check-config --config "$CFG" >/dev/null 2>&1; then
      cat "$M/config.before.json" > "$CFG"
      st failed "the Agent rejected the new configuration; the old one is back"
      exit 1
    fi
    st switched "$NEW"
    systemctl restart "$SVC"
    exit 0
  fi
  sleep 20
done
st expired "the new panel did not answer within 7 days; nothing was changed"
`

func linuxStage(newURL, newHost, tag string) string {
	watch := strings.NewReplacer("@NEW@", newURL, "@NEWHOST@", newHost, "@TAG@", tag).Replace(linuxWatch)
	return `M=` + linuxDir + `
res() { echo "__RESULT__ $*"; exit 0; }
SVC=""
for s in server-panel-agent-v8.service server-panel-agent.service; do
  if systemctl cat "$s" >/dev/null 2>&1; then SVC=$s; break; fi
done
[ -n "$SVC" ] || res failed "no Agent service found"
CFG=""
for f in /etc/server-panel-agent-v8/config.json /etc/server-panel-agent/config.json; do
  if [ -f "$f" ]; then CFG=$f; break; fi
done
[ -n "$CFG" ] || res failed "no Agent configuration found"
PID=$(systemctl show -p MainPID --value "$SVC" 2>/dev/null)
BIN=$(readlink "/proc/$PID/exe" 2>/dev/null || true)
[ -n "$BIN" ] && [ -x "$BIN" ] || res failed "the Agent is not running"
for tool in curl sha256sum od systemd-run; do
  command -v "$tool" >/dev/null 2>&1 || res failed "$tool is missing"
done
CUR=$(sed -n 's/.*"panelUrl"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$CFG" | head -n 1)
OLDHOST=$(printf '%s' "$CUR" | sed 's|^[a-zA-Z]*://||; s|[/?#].*||; s|:[0-9]*$||')
case "$OLDHOST" in 127.*|localhost|"") res local ;; esac
systemctl stop server-panel-migration.service >/dev/null 2>&1 || true
systemctl reset-failed server-panel-migration.service >/dev/null 2>&1 || true
mkdir -p "$M" && chmod 700 "$M" || res failed "cannot create $M"
cat > "$M/watch.sh" <<'SPWATCH'
` + watch + `SPWATCH
chmod 700 "$M/watch.sh"
printf 'staged %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$M/status"
systemd-run --unit=server-panel-migration --collect --quiet /bin/sh "$M/watch.sh" "$CFG" "$BIN" "$SVC" "$OLDHOST" >/dev/null 2>&1 || res failed "cannot start the watcher"
res staged
`
}

const linuxStatus = `M=` + linuxDir + `
if [ ! -f "$M/status" ]; then echo "__RESULT__ none"; exit 0; fi
read -r state at message < "$M/status"
if [ "$state" = waiting ] || [ "$state" = staged ]; then
  systemctl is-active --quiet server-panel-migration.service || { echo "__RESULT__ failed the watcher stopped"; exit 0; }
fi
echo "__RESULT__ $state $message"
`

const linuxCancel = `systemctl stop server-panel-migration.service >/dev/null 2>&1 || true
systemctl reset-failed server-panel-migration.service >/dev/null 2>&1 || true
rm -rf ` + linuxDir + `
echo "__RESULT__ cancelled"
`

const windowsWatch = `param($Cfg, $Bin, $OldHost)
$ErrorActionPreference = 'Stop'
$dir = Join-Path $env:ProgramData 'ServerPanel\Agent\Migration'
$New = '@NEW@'; $NewHost = '@NEWHOST@'; $Tag = '@TAG@'
function St($state, $message) { [IO.File]::WriteAllText((Join-Path $dir 'status'), ($state + ' ' + (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ') + ' ' + $message)) }
$end = (Get-Date).AddDays(7)
$sha = [Security.Cryptography.SHA256]::Create()
$rng = [Security.Cryptography.RandomNumberGenerator]::Create()
St 'waiting' ''
while ((Get-Date) -lt $end) {
  $bytes = New-Object byte[] 16; $rng.GetBytes($bytes)
  $n = -join ($bytes | ForEach-Object { $_.ToString('x2') })
  $got = ''
  try {
    $request = [Net.HttpWebRequest]::Create($New + '/migration-proof?nonce=' + $n)
    $request.Proxy = $null; $request.Timeout = 10000; $request.ReadWriteTimeout = 10000
    $response = $request.GetResponse()
    try { $reader = New-Object IO.StreamReader($response.GetResponseStream()); $got = $reader.ReadToEnd().Trim() } finally { $response.Dispose() }
  } catch { $got = '' }
  $want = -join ($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($Tag + ':' + $n + ':proof')) | ForEach-Object { $_.ToString('x2') })
  if ($got -and $got -eq $want) {
    $before = Join-Path $dir 'config.before.json'
    Copy-Item -LiteralPath $Cfg -Destination $before -Force
    $d = [IO.File]::ReadAllText($Cfg) | ConvertFrom-Json
    $d.panelUrl = $New
    if ($OldHost -ne $NewHost -and $d.relayEndpoints) {
      $pattern = '//' + [regex]::Escape($OldHost) + '(?=[:/]|$)'
      $d.relayEndpoints = @($d.relayEndpoints | ForEach-Object { [regex]::Replace($_, $pattern, '//' + $NewHost) })
    }
    $tmp = $Cfg + '.migration'
    [IO.File]::WriteAllText($tmp, ($d | ConvertTo-Json -Depth 20), (New-Object Text.UTF8Encoding($false)))
    Set-Acl -LiteralPath $tmp -AclObject (Get-Acl -LiteralPath $Cfg)
    Move-Item -LiteralPath $tmp -Destination $Cfg -Force
    & $Bin check-config --config $Cfg *> $null
    if ($LASTEXITCODE -ne 0) {
      Copy-Item -LiteralPath $before -Destination $Cfg -Force
      St 'failed' 'the Agent rejected the new configuration; the old one is back'
      exit 1
    }
    St 'switched' $New
    Restart-Service -Name ServerPanelAgent -Force
    exit 0
  }
  Start-Sleep -Seconds 20
}
St 'expired' 'the new panel did not answer within 7 days; nothing was changed'
`

func windowsStage(newURL, newHost, tag string) string {
	watch := strings.NewReplacer("@NEW@", newURL, "@NEWHOST@", newHost, "@TAG@", tag).Replace(windowsWatch)
	return `$ErrorActionPreference = 'Stop'
function Res($text) { Write-Output ('__RESULT__ ' + $text) }
try {
  $svc = Get-CimInstance Win32_Service -Filter "Name='ServerPanelAgent'"
  if (-not $svc) { Res 'failed no Agent service found'; return }
  $m = [regex]::Match($svc.PathName, '^"([^"]+)"\s+run\s+--config\s+"([^"]+)"')
  if (-not $m.Success) { Res 'failed cannot read the Agent service command line'; return }
  $bin = $m.Groups[1].Value; $cfg = $m.Groups[2].Value
  $d = [IO.File]::ReadAllText($cfg) | ConvertFrom-Json
  $oldHost = ([Uri]$d.panelUrl).Host
  if ($oldHost -eq 'localhost' -or $oldHost.StartsWith('127.')) { Res 'local'; return }
  $dir = Join-Path $env:ProgramData 'ServerPanel\Agent\Migration'
  Unregister-ScheduledTask -TaskName 'ServerPanel-Migration' -Confirm:$false -ErrorAction SilentlyContinue
  New-Item -ItemType Directory -Path $dir -Force | Out-Null
  $script = Join-Path $dir 'watch.ps1'
  [IO.File]::WriteAllText($script, @'
` + watch + `'@, (New-Object Text.UTF8Encoding($true)))
  [IO.File]::WriteAllText((Join-Path $dir 'status'), ('staged ' + (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')))
  $arguments = '-NoLogo -NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $script + '" -Cfg "' + $cfg + '" -Bin "' + $bin + '" -OldHost "' + $oldHost + '"'
  $action = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument $arguments
  $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
  $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Days 8) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
  Register-ScheduledTask -TaskName 'ServerPanel-Migration' -Action $action -Principal $principal -Settings $settings -Force | Out-Null
  Start-ScheduledTask -TaskName 'ServerPanel-Migration'
  Res 'staged'
} catch { Res ('failed ' + $_.Exception.Message) }
`
}

const windowsStatus = `$dir = Join-Path $env:ProgramData 'ServerPanel\Agent\Migration'
$path = Join-Path $dir 'status'
if (-not (Test-Path -LiteralPath $path)) { Write-Output '__RESULT__ none'; return }
$parts = ([IO.File]::ReadAllText($path)).Trim().Split(' ', 3)
$state = $parts[0]; $message = ''
if ($parts.Length -gt 2) { $message = $parts[2] }
if ($state -eq 'waiting' -or $state -eq 'staged') {
  $task = Get-ScheduledTask -TaskName 'ServerPanel-Migration' -ErrorAction SilentlyContinue
  if (-not $task -or $task.State -ne 'Running') { Write-Output '__RESULT__ failed the watcher stopped'; return }
}
Write-Output ('__RESULT__ ' + $state + ' ' + $message)
`

const windowsCancel = `Stop-ScheduledTask -TaskName 'ServerPanel-Migration' -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName 'ServerPanel-Migration' -Confirm:$false -ErrorAction SilentlyContinue
Remove-Item -LiteralPath (Join-Path $env:ProgramData 'ServerPanel\Agent\Migration') -Recurse -Force -ErrorAction SilentlyContinue
Write-Output '__RESULT__ cancelled'
`
