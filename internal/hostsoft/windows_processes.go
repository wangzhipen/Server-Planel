package hostsoft

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const windowsTreeScript = `$ErrorActionPreference = 'SilentlyContinue'
$os = Get-CimInstance Win32_OperatingSystem
$totalBytes = if ($os) { [double]$os.TotalVisibleMemorySize * 1024 } else { 1 }
if ($totalBytes -le 0) { $totalBytes = 1 }
$cpuMap = @{}
Get-Process | ForEach-Object { $cpuMap[[int]$_.Id] = [double]$_.CPU }
$items = @(Get-CimInstance Win32_Process | Select-Object -First 2000 | ForEach-Object {
  $pidVal = [int]$_.ProcessId
  $memPct = [math]::Round(([double]$_.WorkingSetSize / $totalBytes) * 100, 1)
  $cmd = if ($_.CommandLine) { [string]$_.CommandLine } else { [string]$_.Name }
  if ($cmd.Length -gt 400) { $cmd = $cmd.Substring(0, 400) + '...' }
  [pscustomobject]@{
    pid = $pidVal
    ppid = [int]$_.ParentProcessId
    user = ''
    cpu = [math]::Round([double]$cpuMap[$pidVal], 1)
    memory = $memPct
    name = [string]$_.Name
    command = $cmd
  }
})
Write-Output '__WIN_TREE_JSON__'
$items | ConvertTo-Json -Depth 3 -Compress
`

const windowsDetailScript = `$ErrorActionPreference = 'SilentlyContinue'
$P = %d
$proc = Get-CimInstance Win32_Process -Filter "ProcessId=$P"
if (-not $proc) { Write-Output "__FAILED__ 进程 $P 不存在，可能已经退出"; exit 0 }
$owner = ''
try {
  $o = Invoke-CimMethod -InputObject $proc -MethodName GetOwner
  if ($o -and $o.ReturnValue -eq 0 -and $o.User) {
    $owner = if ($o.Domain) { "$($o.Domain)\$($o.User)" } else { [string]$o.User }
  }
} catch {}
$svc = @(Get-CimInstance Win32_Service -Filter "ProcessId=$P" | ForEach-Object { $_.Name }) -join ', '
$listen = @()
Get-NetTCPConnection -OwningProcess $P -State Listen | ForEach-Object {
  $listen += [pscustomobject]@{ protocol = 'tcp'; local = "$($_.LocalAddress):$($_.LocalPort)" }
}
Get-NetUDPEndpoint -OwningProcess $P | ForEach-Object {
  $listen += [pscustomobject]@{ protocol = 'udp'; local = "$($_.LocalAddress):$($_.LocalPort)" }
}
$conn = @(Get-NetTCPConnection -OwningProcess $P | Where-Object { $_.State -ne 'Listen' } | Select-Object -First 200 | ForEach-Object {
  [pscustomobject]@{ protocol = 'tcp'; local = "$($_.LocalAddress):$($_.LocalPort)"; peer = "$($_.RemoteAddress):$($_.RemotePort)" }
})
$children = @(Get-CimInstance Win32_Process -Filter "ParentProcessId=$P" | Select-Object -First 50 | ForEach-Object {
  [pscustomobject]@{
    pid = [int]$_.ProcessId
    ppid = [int]$_.ParentProcessId
    user = ''
    cpu = 0
    memory = 0
    name = [string]$_.Name
    command = if ($_.CommandLine) { [string]$_.CommandLine } else { [string]$_.Name }
  }
})
$started = if ($proc.CreationDate) { $proc.CreationDate.ToString('yyyy-MM-dd HH:mm:ss') } else { '' }
$exe = if ($proc.ExecutablePath) { [string]$proc.ExecutablePath } else { '' }
$cwd = if ($exe) { Split-Path -Parent $exe } else { '' }
$payload = [pscustomobject]@{
  pid = [int]$proc.ProcessId
  ppid = [int]$proc.ParentProcessId
  name = [string]$proc.Name
  state = 'Running'
  user = $owner
  threads = [int]$proc.ThreadCount
  rssKb = [int64]([math]::Round([double]$proc.WorkingSetSize / 1024))
  command = if ($proc.CommandLine) { [string]$proc.CommandLine } else { [string]$proc.Name }
  exe = $exe
  cwd = $cwd
  started = $started
  unit = $svc
  listening = $listen
  connections = $conn
  children = $children
}
Write-Output '__WIN_PROC_JSON__'
$payload | ConvertTo-Json -Depth 5 -Compress
`

func (s *Service) isWindows(user hosts.User, hostID string) bool {
	if s == nil || s.OS == nil {
		return false
	}
	osName, err := s.OS(user, hostID)
	return err == nil && strings.Contains(strings.ToLower(osName), "windows")
}

func (s *Service) windowsTree(ctx context.Context, user hosts.User, hostID string) ([]TreeProcess, error) {
	output, err := s.run(ctx, user, hostID, windowsTreeScript, 30*time.Second)
	if err != nil {
		return nil, err
	}
	return parseWindowsTree(output), nil
}

func parseWindowsTree(output string) []TreeProcess {
	_, rest, found := strings.Cut(output, "__WIN_TREE_JSON__")
	if !found {
		return []TreeProcess{}
	}
	raw := strings.TrimSpace(rest)
	start := strings.IndexAny(raw, "[{")
	if start < 0 {
		return []TreeProcess{}
	}
	raw = raw[start:]
	var list []TreeProcess
	if strings.HasPrefix(raw, "[") {
		end := strings.LastIndexByte(raw, ']')
		if end > 0 && json.Unmarshal([]byte(raw[:end+1]), &list) == nil {
			return list
		}
	} else {
		end := strings.LastIndexByte(raw, '}')
		var one TreeProcess
		if end > 0 && json.Unmarshal([]byte(raw[:end+1]), &one) == nil {
			return []TreeProcess{one}
		}
	}
	return []TreeProcess{}
}

func (s *Service) windowsProcess(ctx context.Context, user hosts.User, hostID string, pid int) (ProcessDetail, error) {
	output, err := s.run(ctx, user, hostID, fmt.Sprintf(windowsDetailScript, pid), 30*time.Second)
	if err != nil {
		return ProcessDetail{}, err
	}
	return parseWindowsDetail(pid, output)
}

func parseWindowsDetail(pid int, output string) (ProcessDetail, error) {
	_, rest, found := strings.Cut(output, "__WIN_PROC_JSON__")
	if !found {
		return ProcessDetail{}, fmt.Errorf("unexpected windows process output for pid %s", strconv.Itoa(pid))
	}
	raw := strings.TrimSpace(rest)
	start := strings.IndexByte(raw, '{')
	end := strings.LastIndexByte(raw, '}')
	if start < 0 || end <= start {
		return ProcessDetail{}, fmt.Errorf("windows process json missing")
	}
	detail := ProcessDetail{
		PID:       pid,
		Env:       map[string]string{},
		Listening: []Socket{},
		Connected: []Socket{},
		Files:     []string{},
		Children:  []TreeProcess{},
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &detail); err != nil {
		return ProcessDetail{}, fmt.Errorf("parse windows process detail: %w", err)
	}
	if detail.Env == nil {
		detail.Env = map[string]string{}
	}
	if detail.Listening == nil {
		detail.Listening = []Socket{}
	}
	if detail.Connected == nil {
		detail.Connected = []Socket{}
	}
	if detail.Files == nil {
		detail.Files = []string{}
	}
	if detail.Children == nil {
		detail.Children = []TreeProcess{}
	}
	return detail, nil
}
