'use strict';

const { version: PANEL_AGENT_VERSION } = require('./package.json');

/**
 * Self-contained Linux Agent bootstrap. The registration token is consumed once;
 * only the Agent credential is persisted with root-only permissions.
 */
function buildAgentInstallScript() {
  return `#!/usr/bin/env bash
set -euo pipefail
SERVER=""; AGENT_ID=""; REGISTRATION_TOKEN=""; TLS_SPKI_SHA256=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --server) SERVER="$2"; shift 2 ;;
    --agent-id) AGENT_ID="$2"; shift 2 ;;
    --token) REGISTRATION_TOKEN="$2"; shift 2 ;;
    --tls-spki-sha256) TLS_SPKI_SHA256="$2"; shift 2 ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done
if [ -z "$SERVER" ] || [ -z "$AGENT_ID" ] || [ -z "$REGISTRATION_TOKEN" ]; then
  echo "缺少 --server、--agent-id 或 --token" >&2; exit 2
fi
case "$SERVER" in https://*) ;; *) echo "面板地址必须使用 HTTPS" >&2; exit 2 ;; esac
command -v curl >/dev/null || { echo "需要 curl" >&2; exit 3; }
command -v python3 >/dev/null || { echo "需要 python3" >&2; exit 3; }
command -v systemctl >/dev/null || { echo "当前系统不支持 systemd" >&2; exit 3; }
command -v openssl >/dev/null || { echo "自签名证书接入需要 openssl" >&2; exit 3; }
umask 077
INSTALL_DIR=/opt/server-panel-agent
mkdir -p "$INSTALL_DIR"
AGENT_CA="$INSTALL_DIR/agent-ca.pem"
CURL_TLS=()
if [ -n "$TLS_SPKI_SHA256" ]; then
  case "$TLS_SPKI_SHA256" in sha256//*) ;; *) echo "TLS 公钥指纹格式无效" >&2; exit 3 ;; esac
  SERVER_HOST=$(python3 -c 'import sys,urllib.parse; print(urllib.parse.urlparse(sys.argv[1]).hostname or "")' "$SERVER")
  SERVER_PORT=$(python3 -c 'import sys,urllib.parse; u=urllib.parse.urlparse(sys.argv[1]); print(u.port or 443)' "$SERVER")
  test -n "$SERVER_HOST" || { echo "无法解析面板地址" >&2; exit 3; }
  openssl s_client -connect "$SERVER_HOST:$SERVER_PORT" -servername "$SERVER_HOST" -showcerts </dev/null 2>/dev/null \
    | awk '/BEGIN CERTIFICATE/{capture=1} capture{print} /END CERTIFICATE/{exit}' > "$AGENT_CA"
  test -s "$AGENT_CA" || { echo "无法获取面板 TLS 证书" >&2; exit 3; }
  ACTUAL_SPKI="sha256//$(openssl x509 -in "$AGENT_CA" -pubkey -noout | openssl pkey -pubin -outform DER 2>/dev/null | openssl dgst -sha256 -binary | openssl base64 -A)"
  test "$ACTUAL_SPKI" = "$TLS_SPKI_SHA256" || { echo "面板 TLS 公钥指纹不匹配，已停止安装" >&2; exit 3; }
  # The SPKI value was verified above with OpenSSL. Keep curl compatible with
  # older enterprise distributions that do not implement --pinnedpubkey.
  CURL_TLS=(--cacert "$AGENT_CA")
fi
export PANEL_AGENT_ID="$AGENT_ID" PANEL_AGENT_REGISTRATION_TOKEN="$REGISTRATION_TOKEN"
REGISTER_PAYLOAD=$(python3 - <<'PY'
import json, os, platform, socket
print(json.dumps({
    'agentId': os.environ['PANEL_AGENT_ID'],
    'registrationToken': os.environ['PANEL_AGENT_REGISTRATION_TOKEN'],
    'version': '${PANEL_AGENT_VERSION}',
    'identity': {'hostname': socket.gethostname(), 'os': platform.system(), 'architecture': platform.machine()},
}, separators=(',', ':')))
PY
)
REGISTER_RESPONSE=$(curl --fail --silent --show-error --connect-timeout 15 --max-time 45 \
  "\${CURL_TLS[@]}" \
  -H 'Content-Type: application/json' \
  --data-binary "$REGISTER_PAYLOAD" \
  "$SERVER/api/agents/register")
AGENT_TOKEN=$(printf '%s' "$REGISTER_RESPONSE" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("agentToken", ""))')
test -n "$AGENT_TOKEN" || { echo "Agent 注册失败" >&2; exit 4; }
printf 'SERVER=%q\nAGENT_ID=%q\nAGENT_TOKEN=%q\nAGENT_CA=%q\n' "$SERVER" "$AGENT_ID" "$AGENT_TOKEN" "$AGENT_CA" > "$INSTALL_DIR/agent.env"
chmod 600 "$INSTALL_DIR/agent.env"
cat > "$INSTALL_DIR/agent.py" <<'PY'
#!/usr/bin/env python3
import json, os, platform, shutil, socket, ssl, subprocess, time, urllib.request

def env_file(path):
    result = {}
    for line in open(path, encoding='utf-8'):
        key, _, value = line.strip().partition('=')
        result[key] = value.strip("'")
    return result

def metrics():
    memory = {}
    try:
        for line in open('/proc/meminfo', encoding='utf-8'):
            key, value = line.split(':', 1); memory[key] = int(value.strip().split()[0]) * 1024
    except Exception: pass
    total = memory.get('MemTotal', 0); available = memory.get('MemAvailable', 0)
    disk = shutil.disk_usage('/')
    load = os.getloadavg() if hasattr(os, 'getloadavg') else (None, None, None)
    def cpu_counters():
        values = [int(value) for value in open('/proc/stat', encoding='utf-8').readline().split()[1:]]
        return sum(values), values[3] + (values[4] if len(values) > 4 else 0)
    def network_counters():
        rx = tx = 0
        for line in open('/proc/net/dev', encoding='utf-8').read().splitlines()[2:]:
            name, values = line.split(':', 1); fields = values.split()
            if name.strip() != 'lo': rx += int(fields[0]); tx += int(fields[8])
        return rx, tx
    try:
        cpu_before = cpu_counters(); net_before = network_counters(); started = time.monotonic(); time.sleep(0.2)
        cpu_after = cpu_counters(); net_after = network_counters(); elapsed = max(time.monotonic() - started, 0.001)
        total_delta = cpu_after[0] - cpu_before[0]; idle_delta = cpu_after[1] - cpu_before[1]
        cpu_percent = round((total_delta - idle_delta) * 100 / total_delta, 2) if total_delta > 0 else None
        network_rx_rate = round((net_after[0] - net_before[0]) / elapsed, 2)
        network_tx_rate = round((net_after[1] - net_before[1]) / elapsed, 2)
    except Exception:
        cpu_percent = network_rx_rate = network_tx_rate = None
    try: process_count = sum(1 for name in os.listdir('/proc') if name.isdigit())
    except Exception: process_count = None
    process_top = []
    try:
        output = subprocess.run(['ps', '-eo', 'pid=,user=,comm=,%cpu=,%mem=,rss=', '--sort=-%cpu'], check=True, capture_output=True, text=True, timeout=5).stdout
        for line in output.splitlines()[:50]:
            fields = line.split(None, 5)
            if len(fields) != 6: continue
            process_top.append({'pid': int(fields[0]), 'user': fields[1], 'name': fields[2], 'cpuPercent': float(fields[3]), 'memoryPercent': float(fields[4]), 'memoryBytes': int(fields[5]) * 1024})
    except Exception: pass
    return {
        'cpuPercent': cpu_percent,
        'memoryTotalBytes': total or None,
        'memoryUsedBytes': (total - available) if total else None,
        'memoryPercent': round((total - available) * 100 / total, 2) if total else None,
        'diskTotalBytes': disk.total,
        'diskUsedBytes': disk.used,
        'diskPercent': round(disk.used * 100 / disk.total, 2) if disk.total else None,
        'disks': [{'mountPoint': '/', 'filesystem': 'root', 'usedBytes': disk.used, 'totalBytes': disk.total, 'freeBytes': disk.free, 'usagePercent': round(disk.used * 100 / disk.total, 2) if disk.total else None}],
        'load1': load[0], 'load5': load[1], 'load15': load[2],
        'networkRxBytesPerSec': network_rx_rate,
        'networkTxBytesPerSec': network_tx_rate,
        'processCount': process_count,
        'processTop': process_top,
        'uptimeSeconds': int(float(open('/proc/uptime').read().split()[0])) if os.path.exists('/proc/uptime') else None,
    }

config = env_file('/opt/server-panel-agent/agent.env')
payload = {
    'version': '${PANEL_AGENT_VERSION}',
    'identity': {'hostname': socket.gethostname(), 'os': platform.platform(), 'architecture': platform.machine()},
    'metrics': metrics(),
}
request = urllib.request.Request(
    config['SERVER'] + '/api/agents/' + config['AGENT_ID'] + '/heartbeat',
    data=json.dumps(payload).encode(), method='POST',
    headers={'Authorization': 'Agent ' + config['AGENT_TOKEN'], 'Content-Type': 'application/json'},
)
tls_context = ssl.create_default_context(cafile=config.get('AGENT_CA') or None)
with urllib.request.urlopen(request, timeout=30, context=tls_context) as response:
    if response.status != 200: raise RuntimeError('heartbeat rejected')
PY
chmod 700 "$INSTALL_DIR/agent.py"
curl --fail --silent --show-error --connect-timeout 15 --max-time 45 \
  "\${CURL_TLS[@]}" "$SERVER/api/agents/runtime.py" -o "$INSTALL_DIR/agent-runtime.py"
chmod 700 "$INSTALL_DIR/agent-runtime.py"
cat > /etc/systemd/system/server-panel-agent.service <<'UNIT'
[Unit]
Description=Server Panel outbound monitoring agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/opt/server-panel-agent/agent-runtime.py
Restart=always
RestartSec=3
User=root
NoNewPrivileges=true
PrivateTmp=false
ProtectSystem=full
ReadWritePaths=/opt/server-panel-agent
UNIT
cat > /etc/systemd/system/server-panel-agent.timer <<'UNIT'
[Unit]
Description=Run Server Panel Agent heartbeat

[Timer]
OnBootSec=10s
OnUnitActiveSec=30s
AccuracySec=2s
Persistent=true

[Install]
WantedBy=timers.target
UNIT
systemctl daemon-reload
systemctl disable --now server-panel-agent.timer 2>/dev/null || true
systemctl enable server-panel-agent.service
systemctl restart server-panel-agent.service
echo "Agent 已安装并完成首次心跳。"
`;
}

function buildWindowsAgentInstallScript() {
  return `param(
  [Parameter(Mandatory=$true)][string]$Server,
  [Parameter(Mandatory=$true)][string]$AgentId,
  [Parameter(Mandatory=$true)][string]$Token,
  [string]$TlsSpkiSha256 = ''
)
$ErrorActionPreference = 'Stop'
if ($Server -notmatch '^https://') { throw 'Server must use HTTPS' }
$InstallDir = Join-Path $env:ProgramFiles 'ServerPanelAgent'
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
$env:PANEL_AGENT_SERVER = $Server; $env:PANEL_AGENT_ID = $AgentId; $env:PANEL_AGENT_TOKEN = $Token
if ($TlsSpkiSha256) { Set-Content -LiteralPath (Join-Path $InstallDir 'tls-pin.txt') -Value $TlsSpkiSha256 -Encoding ascii }
$runtime = @'
param()
$ErrorActionPreference = 'Stop'
$dir = Split-Path -Parent $MyInvocation.MyCommand.Path
$config = Get-Content (Join-Path $dir 'agent.json') | ConvertFrom-Json
function Invoke-PanelJson([string]$Path, [object]$Body) {
  $json = $Body | ConvertTo-Json -Depth 8 -Compress
  Invoke-RestMethod -Method Post -Uri ($config.server + $Path) -Headers @{ Authorization = 'Agent ' + $config.token } -ContentType 'application/json' -Body $json
}
function Get-Metrics {
  $os = Get-CimInstance Win32_OperatingSystem
  $cpu = (Get-CimInstance Win32_Processor | Measure-Object -Property LoadPercentage -Average).Average
  $disks = @(Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" | ForEach-Object { [ordered]@{ name=$_.DeviceID; filesystem=$_.FileSystem; mount=$_.DeviceID; total=$_.Size; used=($_.Size - $_.FreeSpace); free=$_.FreeSpace; usage=if ($_.Size) { [math]::Round((($_.Size-$_.FreeSpace)*100)/$_.Size,2) } else { $null } } })
  $net = @(Get-NetAdapterStatistics -ErrorAction SilentlyContinue | Where-Object Name -NotLike 'Loopback*' | ForEach-Object { [ordered]@{ interface=$_.Name; rxBytes=$_.ReceivedBytes; txBytes=$_.SentBytes } })
  $processes = @(Get-Process | Sort-Object CPU -Descending | Select-Object -First 50 | ForEach-Object { [ordered]@{ pid=$_.Id; name=$_.ProcessName; cpuSeconds=$_.CPU; memoryBytes=$_.WorkingSet64 } })
  return [ordered]@{ timestamp=(Get-Date).ToUniversalTime().ToString('o'); hostname=$env:COMPUTERNAME; os='Windows'; osVersion=$os.Caption; architecture=$env:PROCESSOR_ARCHITECTURE; uptimeSeconds=[int]((Get-Date)-$os.LastBootUpTime).TotalSeconds; cpuPercent=$cpu; logicalCores=(Get-CimInstance Win32_Processor | Measure-Object -Property NumberOfLogicalProcessors -Sum).Sum; memoryTotalBytes=([int64]$os.TotalVisibleMemorySize*1024); memoryUsedBytes=([int64]($os.TotalVisibleMemorySize-$os.FreePhysicalMemory)*1024); disks=$disks; networks=$net; processTop=$processes; processCount=$processes.Count; tcpConnections=@(Get-NetTCPConnection -ErrorAction SilentlyContinue).Count }
}
while ($true) { try { Invoke-PanelJson ('/api/agents/' + $config.agentId + '/heartbeat') ([ordered]@{ version=$config.version; identity=[ordered]@{ hostname=$env:COMPUTERNAME; os='Windows'; architecture=$env:PROCESSOR_ARCHITECTURE }; metrics=(Get-Metrics) }) | Out-Null } catch { } Start-Sleep -Seconds 30 }
'@
Set-Content -LiteralPath (Join-Path $InstallDir 'agent-runtime.ps1') -Value $runtime -Encoding utf8
$config = [ordered]@{ server=$Server; agentId=$AgentId; token=$Token; version='${PANEL_AGENT_VERSION}' } | ConvertTo-Json -Compress
Set-Content -LiteralPath (Join-Path $InstallDir 'agent.json') -Value $config -Encoding utf8
$serviceArgs = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + (Join-Path $InstallDir 'agent-runtime.ps1') + '"'
if (Get-Service -Name 'ServerPanelAgent' -ErrorAction SilentlyContinue) { Stop-Service -Name 'ServerPanelAgent' -Force -ErrorAction SilentlyContinue; sc.exe delete ServerPanelAgent | Out-Null }
New-Service -Name 'ServerPanelAgent' -BinaryPathName ('powershell.exe ' + $serviceArgs) -DisplayName 'Server Panel Agent' -Description 'Outbound monitoring and management Agent' -StartupType Automatic | Out-Null
Start-Service -Name 'ServerPanelAgent'
Write-Output 'Windows Agent installed and heartbeat started.'
`;
}

module.exports = { buildAgentInstallScript, buildWindowsAgentInstallScript };
