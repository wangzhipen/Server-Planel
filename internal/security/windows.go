package security

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Windows hosts have no Lynis, ClamAV or fail2ban; the panel checks the
// Windows baseline itself with one read-only PowerShell script: firewall
// profiles, Defender, Remote Desktop, accounts, password policy, updates,
// SMBv1, UAC and ports listening on every interface.

// WindowsReport is the stored result of a Windows security check.
type WindowsReport struct {
	OS        string            `json:"os"`
	Facts     map[string]string `json:"facts"`
	Findings  []WindowsFinding  `json:"findings"`
	Passed    []string          `json:"passed"`
	Unknown   []string          `json:"unknown"`
	CheckedAt time.Time         `json:"checkedAt"`
}

// WindowsFinding is one problem with a plain-language fix.
type WindowsFinding struct {
	Code  string `json:"code"`
	Level string `json:"level"` // high | medium | low
	Title string `json:"title"`
	Fix   string `json:"fix"`
	// Auto: the panel can fix this itself (FixWindows).
	Auto bool `json:"auto,omitempty"`
}

var ErrNotWindows = errors.New("this check is for Windows hosts")

// The script prints key=value lines; every probe is best-effort so one
// missing cmdlet (Home editions, Server Core) never hides the others.
const windowsCheckScript = `$ErrorActionPreference = 'SilentlyContinue'
function o($k, $v) { Write-Output ("{0}={1}" -f $k, $v) }
function events($id, $since, $max) {
  try { @(Get-WinEvent -FilterHashtable @{LogName='Security'; Id=$id; StartTime=$since} -MaxEvents $max -ErrorAction Stop) }
  catch { if ($_.FullyQualifiedErrorId -notlike 'NoMatchingEventsFound*') { throw } }
}
o 'os' (Get-CimInstance Win32_OperatingSystem).Caption
Get-NetFirewallProfile | ForEach-Object { o ('fw.' + $_.Name) ([int][bool]$_.Enabled) }
$m = Get-MpComputerStatus
if ($m) { o 'av.realtime' ([int][bool]$m.RealTimeProtectionEnabled); o 'av.sigage' $m.AntivirusSignatureAge } else { o 'av.realtime' 'unknown' }
$av = Get-CimInstance -Namespace root/SecurityCenter2 -ClassName AntiVirusProduct
if ($av) { o 'av.products' (($av | ForEach-Object { $_.displayName }) -join ';') }
try {
  Add-Type -TypeDefinition 'using System.Runtime.InteropServices; public static class SPWscHealth { [DllImport("wscapi.dll")] public static extern int WscGetSecurityProviderHealth(uint providers, out int health); }' -ErrorAction Stop
  $health = 1; $hr = [SPWscHealth]::WscGetSecurityProviderHealth(4, [ref]$health)
  if ($hr -eq 0) { o 'av.health' $health } else { o 'av.health' 'unknown' }
} catch { o 'av.health' 'unknown' }
$ts = Get-ItemProperty 'HKLM:\System\CurrentControlSet\Control\Terminal Server'
if ($null -ne $ts.fDenyTSConnections) { o 'rdp.enabled' ([int]($ts.fDenyTSConnections -eq 0)) }
$rdp = Get-ItemProperty 'HKLM:\System\CurrentControlSet\Control\Terminal Server\WinStations\RDP-Tcp'
o 'rdp.nla' $rdp.UserAuthentication
o 'rdp.port' $rdp.PortNumber
o 'uac' (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System').EnableLUA
$smb = Get-SmbServerConfiguration
if ($smb) { o 'smb1' ([int][bool]$smb.EnableSMB1Protocol) }
$users = Get-LocalUser
if ($null -ne $users) {
  o 'guest' ([int][bool](($users | Where-Object { $_.SID -like '*-501' }).Enabled))
  o 'builtin.admin' ([int][bool](($users | Where-Object { $_.SID -like '*-500' }).Enabled))
  o 'users.nopassword' (($users | Where-Object { $_.Enabled -and -not $_.PasswordRequired } | ForEach-Object { $_.Name }) -join ';')
}
$wl = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
if ($wl) { o 'autologon' ([int]($wl.AutoAdminLogon -eq '1')) }
$cfg = Join-Path $env:TEMP ('sp-secpol-' + [guid]::NewGuid().ToString('N') + '.inf')
secedit /export /cfg $cfg /areas SECURITYPOLICY | Out-Null
if (Test-Path $cfg) {
  Get-Content $cfg | ForEach-Object { if ($_ -match '^(MinimumPasswordLength|LockoutBadCount|PasswordComplexity|MaximumPasswordAge)\s*=\s*(-?\d+)') { o ('policy.' + $matches[1]) $matches[2] } }
  Remove-Item $cfg -Force
}
$hf = Get-HotFix | Where-Object { $_.InstalledOn } | Sort-Object InstalledOn -Descending | Select-Object -First 1
if ($hf) { o 'update.last' $hf.InstalledOn.ToString('yyyy-MM-dd') }
o 'reboot.pending' ([int](Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired'))
try { o 'listen' ((Get-NetTCPConnection -State Listen -ErrorAction Stop | Where-Object { $_.LocalAddress -eq '0.0.0.0' -or $_.LocalAddress -eq '::' } | ForEach-Object { $_.LocalPort } | Sort-Object -Unique) -join ',') } catch { o 'listen' 'unknown' }
if ($m) { o 'av.tamper' ([int][bool]$m.IsTamperProtected); o 'av.service' ([int][bool]$m.AMServiceEnabled) }
try {
  $det = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -gt (Get-Date).AddDays(-30) })
  $names = @{}; Get-MpThreat -ErrorAction Stop | ForEach-Object { $names[[string]$_.ThreatID] = $_.ThreatName }
  o 'threats.30d' $det.Count
  $active = @($det | Where-Object { $_.ThreatStatusID -in 0,1,102,103,105,107 }); o 'threats.active' $active.Count
  o 'threats.names' (($det | ForEach-Object { $names[[string]$_.ThreatID] } | Where-Object { $_ } | Sort-Object -Unique | Select-Object -First 5) -join ';')
} catch { o 'threats.active' 'unknown'; o 'threats.30d' 'unknown' }
$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
try {
  if (-not $admin) { throw 'administrator access required' }
  $fail = @(events 4625 (Get-Date).AddHours(-24) 5000)
  o 'logon.fail24h' $fail.Count
  o 'logon.failips' (($fail | ForEach-Object { $_.Properties[19].Value } | Where-Object { $_ -and $_ -ne '-' -and $_ -ne '127.0.0.1' -and $_ -ne '::1' } | Group-Object | Sort-Object Count -Descending | Select-Object -First 5 | ForEach-Object { $_.Name + ':' + $_.Count }) -join ';')
  o 'users.new7d' ((@(events 4720 (Get-Date).AddDays(-7) 50) | ForEach-Object { $_.Properties[0].Value } | Sort-Object -Unique) -join ';')
} catch { o 'logon.fail24h' 'unknown'; o 'users.new7d' 'unknown' }
try {
  $profiles = @(Get-NetFirewallProfile -ErrorAction Stop)
  if ($profiles.Count -ne 3 -or @($profiles | Where-Object { -not $_.Enabled }).Count -gt 0) { throw 'firewall not fully enabled' }
  o 'logon.blockedips' ((Get-NetFirewallRule -PolicyStore ActiveStore -ErrorAction Stop | Where-Object { $_.DisplayName -like 'ServerPanel block brute force *' -and $_.Enabled -eq 'True' -and $_.Action -eq 'Block' -and $_.Direction -eq 'Inbound' } | Get-NetFirewallAddressFilter -ErrorAction Stop | ForEach-Object { $_.RemoteAddress }) -join ';')
} catch { o 'logon.blockedips' 'unknown' }
o 'admins' ((Get-LocalGroupMember -SID 'S-1-5-32-544' | ForEach-Object { ($_.Name -split '\\')[-1] }) -join ';')
o 'wu.start' (Get-Service -Name wuauserv).StartType
o 'execpolicy' (Get-ExecutionPolicy -Scope LocalMachine)
$risky = '\\AppData\\|\\Temp\\|\\Users\\Public\\|\\ProgramData\\[^\\]+\.exe'
$run = foreach ($k in 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Run','HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Run') { $p = Get-ItemProperty $k; if ($p) { $p.PSObject.Properties | Where-Object { $_.Name -notlike 'PS*' -and [string]$_.Value -match $risky } | ForEach-Object { $_.Name } } }
o 'autorun.risky' (@($run) -join ';')
try { o 'tasks.risky' ((Get-ScheduledTask -ErrorAction Stop | Where-Object { $_.State -ne 'Disabled' -and $_.TaskPath -notlike '\Microsoft\*' -and (@($_.Actions | ForEach-Object { $_.Execute }) -join ' ') -match $risky } | Select-Object -First 8 | ForEach-Object { $_.TaskName }) -join ';') } catch { o 'tasks.risky' 'unknown' }
try { o 'proc.temp' ((Get-Process -ErrorAction Stop | Where-Object { $_.Path -match '\\Temp\\|\\AppData\\Local\\Temp\\' } | ForEach-Object { $_.ProcessName } | Sort-Object -Unique | Select-Object -First 8) -join ';') } catch { o 'proc.temp' 'unknown' }
try { o 'shares.everyone' ((Get-SmbShare -ErrorAction Stop | Where-Object { $_.Name -notmatch '\$$' } | Where-Object { Get-SmbShareAccess -Name $_.Name -ErrorAction Stop | Where-Object { $_.AccountName -match 'Everyone|所有人' -and $_.AccessControlType -eq 'Allow' } } | ForEach-Object { $_.Name }) -join ';') } catch { o 'shares.everyone' 'unknown' }
`

// windowsExposedPorts are services that should not answer on every
// interface of an Internet-facing machine.
var windowsExposedPorts = map[string]string{"135": "RPC", "139": "NetBIOS", "445": "SMB 文件共享", "1433": "SQL Server", "3306": "MySQL", "5432": "PostgreSQL", "5985": "WinRM", "5986": "WinRM", "6379": "Redis", "27017": "MongoDB"}

func parseWindowsFacts(output string) map[string]string {
	facts := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok && key != "" && !strings.ContainsAny(key, " \t") {
			facts[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return facts
}

// evaluateWindows turns the collected facts into findings and passed checks.
func evaluateWindows(facts map[string]string, now time.Time) ([]WindowsFinding, []string) {
	findings, passed := []WindowsFinding{}, []string{}
	add := func(code, level, title, fix string) {
		findings = append(findings, WindowsFinding{Code: code, Level: level, Title: title, Fix: fix, Auto: WindowsFixable(code)})
	}
	ok := func(title string) { passed = append(passed, title) }

	fwOff := []string{}
	fwSeen := false
	for _, profile := range []string{"Domain", "Private", "Public"} {
		if value, seen := facts["fw."+profile]; seen {
			fwSeen = true
			if value == "0" {
				fwOff = append(fwOff, map[string]string{"Domain": "域", "Private": "专用", "Public": "公用"}[profile])
			}
		}
	}
	switch {
	case len(fwOff) > 0:
		add("firewall", "high", "Windows 防火墙已关闭："+strings.Join(fwOff, "、")+"网络", "在「Windows 安全中心 › 防火墙和网络保护」中打开所有网络的防火墙，需要开放的端口单独加入站规则。")
	case fwSeen && windowsFindingObserved(facts, "firewall"):
		ok("防火墙已开启")
	}

	switch {
	case facts["av.realtime"] == "1":
		ok("Defender 实时保护已开启")
		if age, err := strconv.Atoi(facts["av.sigage"]); err == nil && age > 7 {
			add("av-signatures", "medium", fmt.Sprintf("病毒库已有 %d 天没有更新", age), "运行 Windows 更新，或在 Defender 中点「检查更新」。")
		}
	case facts["av.health"] == "0":
		ok("Windows 安全中心确认防病毒保护正常")
	case facts["av.realtime"] != "0" && facts["av.health"] != "2" && facts["av.health"] != "3":
		// Missing protection data is reported as unknown, never passed.
	default:
		add("antivirus", "high", "没有开启实时防病毒保护", "在「Windows 安全中心 › 病毒和威胁防护」中打开实时保护，或安装其他杀毒软件。")
	}

	if facts["rdp.enabled"] == "1" {
		if facts["rdp.nla"] == "0" {
			add("rdp-nla", "high", "远程桌面没有要求网络级别身份验证（NLA）", "系统属性 › 远程 › 勾选「仅允许运行使用网络级别身份验证的远程桌面的计算机连接」。")
		} else if facts["rdp.nla"] == "1" {
			ok("远程桌面已要求网络级别身份验证")
		}
		if facts["rdp.port"] == "3389" {
			add("rdp-port", "low", "远程桌面使用默认端口 3389，是自动化爆破的首要目标", "在云安全组 / 防火墙中只允许自己的 IP 访问 3389，或通过面板的远程桌面使用。")
		}
	} else if facts["rdp.enabled"] == "0" {
		ok("远程桌面未开启")
	}

	if facts["uac"] == "0" {
		add("uac", "medium", "用户账户控制（UAC）已关闭", "控制面板 › 用户账户 › 更改用户账户控制设置，调回默认级别后重启。")
	} else if facts["uac"] == "1" {
		ok("用户账户控制已开启")
	}
	if facts["smb1"] == "1" {
		add("smb1", "high", "启用了已淘汰的 SMBv1 协议（永恒之蓝类漏洞）", "以管理员运行：Set-SmbServerConfiguration -EnableSMB1Protocol $false -Force")
	} else if facts["smb1"] == "0" {
		ok("SMBv1 已关闭")
	}
	if facts["guest"] == "1" {
		add("guest", "high", "来宾（Guest）账户已启用", "计算机管理 › 本地用户和组 › 用户 › 禁用 Guest。")
	}
	if names := facts["users.nopassword"]; names != "" {
		add("no-password", "high", "这些账户可以不设密码："+strings.ReplaceAll(names, ";", "、"), "为这些账户设置密码，或在「本地用户和组」中取消「用户不能更改密码 / 密码永不过期」并要求密码。")
	}
	if facts["autologon"] == "1" {
		add("autologon", "medium", "开机自动登录已开启，密码以明文保存在注册表", "运行 netplwiz，勾选「要使用本计算机，用户必须输入用户名和密码」。")
	}
	if value, seen := facts["policy.MinimumPasswordLength"]; seen {
		if length, err := strconv.Atoi(value); err == nil && length < 8 {
			add("password-length", "medium", fmt.Sprintf("密码最短长度只有 %d 位", length), "secpol.msc › 账户策略 › 密码策略 › 密码长度最小值设为 8 或以上。")
		} else if err == nil {
			ok("密码最短长度符合要求")
		}
	}
	if value, seen := facts["policy.LockoutBadCount"]; seen {
		if value == "0" {
			add("lockout", "medium", "没有设置账户锁定，密码可被无限次尝试", "secpol.msc › 账户策略 › 账户锁定策略 › 账户锁定阈值设为 5～10 次。")
		} else {
			ok("已设置账户锁定阈值")
		}
	}
	if last, err := time.Parse("2006-01-02", facts["update.last"]); err == nil {
		days := int(now.Sub(last).Hours() / 24)
		if days > 60 {
			add("updates", "medium", fmt.Sprintf("已有 %d 天没有安装系统更新", days), "打开「设置 › Windows 更新」检查并安装更新。")
		} else {
			ok(fmt.Sprintf("最近 %d 天内安装过系统更新", days))
		}
	}
	if facts["reboot.pending"] == "1" {
		add("reboot", "low", "有更新等待重启才能生效", "在维护时间重启这台服务器。")
	}
	exposed := []string{}
	for _, port := range strings.Split(facts["listen"], ",") {
		if name := windowsExposedPorts[strings.TrimSpace(port)]; name != "" {
			exposed = append(exposed, name+" ("+port+")")
		}
	}
	if len(exposed) > 0 {
		add("exposed-ports", "medium", "这些服务监听在所有网卡上："+strings.Join(exposed, "、"), "确认防火墙 / 云安全组只允许需要的来源访问，不需要的服务关闭或改为只监听本机。")
	}
	evaluateWindowsThreats(facts, add, ok)
	return findings, passed
}

// CollectWindows runs the Windows baseline check on a host and stores it.
func (s *Service) CollectWindows(ctx context.Context, hostID string) (WindowsReport, error) {
	if s.WindowsRunner == nil {
		return WindowsReport{}, errors.New("Windows checks are unavailable")
	}
	output, err := s.WindowsRunner(ctx, hostID, windowsCheckScript, 120*time.Second)
	if err != nil {
		return WindowsReport{}, err
	}
	facts := parseWindowsFacts(output)
	if facts["os"] == "" {
		return WindowsReport{}, errors.New("the Windows check returned no data: " + clip(strings.TrimSpace(output), 300))
	}
	now := s.now()
	findings, passed := evaluateWindows(facts, now)
	report := WindowsReport{OS: facts["os"], Facts: facts, Findings: findings, Passed: passed, Unknown: windowsUnknown(facts), CheckedAt: now}
	if err := s.Store.SaveReport(ctx, hostID, "windows", report, now); err != nil {
		return report, fmt.Errorf("save Windows report: %w", err)
	}
	if err := s.recordWindows(ctx, hostID, report); err != nil {
		return report, fmt.Errorf("synchronize Windows events: %w", err)
	}
	return report, nil
}

func (s *Service) hostIsWindows(ctx context.Context, hostID string) bool {
	if s.Hosts == nil {
		return false
	}
	for _, host := range s.Hosts(ctx) {
		if host.ID == hostID {
			return strings.Contains(strings.ToLower(host.OS), "windows")
		}
	}
	return false
}

func windowsSummary(report WindowsReport) string {
	high := 0
	for _, item := range report.Findings {
		if item.Level == "high" {
			high++
		}
	}
	if len(report.Unknown) > 0 {
		return fmt.Sprintf("%s · %d 个问题（高危 %d）· %d 项未能验证", report.OS, len(report.Findings), high, len(report.Unknown))
	}
	if len(report.Findings) == 0 {
		return fmt.Sprintf("%s · %d 项检查全部通过", report.OS, len(report.Passed))
	}
	return fmt.Sprintf("%s · 发现 %d 个问题（高危 %d）· 通过 %d 项", report.OS, len(report.Findings), high, len(report.Passed))
}
