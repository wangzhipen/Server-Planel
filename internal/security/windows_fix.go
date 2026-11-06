package security

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Windows findings beyond the configuration baseline (attacks, malware,
// persistence), and the one-click fixes the panel can apply. Every fix is a
// fixed PowerShell script; the only value taken from a report is a list of
// IP addresses, each checked by net.ParseIP.

// evaluateWindowsThreats adds the findings that point at an attack or an
// infection rather than a setting.
func evaluateWindowsThreats(facts map[string]string, add func(code, level, title, fix string), ok func(string)) {
	if count, err := strconv.Atoi(facts["logon.fail24h"]); err == nil {
		ips := strings.ReplaceAll(facts["logon.failips"], ";", "、")
		switch {
		case count >= 50:
			add("logon-bruteforce", "high", fmt.Sprintf("24 小时内有 %d 次登录失败，疑似密码爆破（来源 %s）", count, valueOr(ips, "未知")), "一键修复会在 Windows 防火墙中封禁失败 10 次以上的来源 IP；同时请在云安全组中只允许自己的 IP 访问 3389 / SMB。")
		case count >= 10:
			add("logon-failures", "low", fmt.Sprintf("24 小时内有 %d 次登录失败（来源 %s）", count, valueOr(ips, "未知")), "确认是否为自己输错密码；陌生来源可在防火墙中封禁。")
		default:
			ok("24 小时内没有可疑的登录失败")
		}
	}
	if active, err := strconv.Atoi(facts["threats.active"]); err == nil && active > 0 {
		add("defender-threats", "high", fmt.Sprintf("Defender 发现 %d 个尚未清除的威胁：%s", active, valueOr(strings.ReplaceAll(facts["threats.names"], ";", "、"), "名称未知")), "一键修复会让 Defender 清除已发现的威胁并做一次快速扫描；之后排查它从哪里进来（下载、共享、弱口令）。")
	} else if recent, err := strconv.Atoi(facts["threats.30d"]); err == nil {
		if recent > 0 {
			add("defender-history", "low", fmt.Sprintf("近 30 天 Defender 拦截并清除过 %d 次威胁：%s", recent, valueOr(strings.ReplaceAll(facts["threats.names"], ";", "、"), "名称未知")), "威胁已处理；如反复出现，检查共享目录、下载来源和账户密码。")
		} else {
			ok("近 30 天没有发现病毒或威胁")
		}
	}
	if facts["av.realtime"] == "1" && facts["av.tamper"] == "0" {
		add("tamper", "low", "Defender 篡改防护未开启，恶意程序可以关掉杀毒", "在「Windows 安全中心 › 病毒和威胁防护设置」中打开「篡改防护」（只能在本机界面开启）。")
	}
	if users := facts["users.new7d"]; users != "" {
		add("new-users", "medium", "近 7 天新建了本地账户："+strings.ReplaceAll(users, ";", "、"), "确认是自己或面板创建的；不认识的账户立即禁用并修改管理员密码。")
	}
	if admins := strings.Split(facts["admins"], ";"); facts["admins"] != "" && len(admins) > 3 {
		add("admins", "low", fmt.Sprintf("管理员组有 %d 个成员：%s", len(admins), strings.Join(admins, "、")), "只保留必要的管理员，其余在「计算机管理 › 本地用户和组 › 组 › Administrators」中移除。")
	}
	if strings.EqualFold(facts["wu.start"], "Disabled") {
		add("wu-disabled", "medium", "Windows 更新服务已被禁用，系统不会再收到安全补丁", "一键修复会把 Windows Update 服务恢复为手动启动并启动它。")
	}
	switch strings.ToLower(facts["execpolicy"]) {
	case "unrestricted", "bypass":
		add("execpolicy", "low", "PowerShell 执行策略为 "+facts["execpolicy"]+"，任何脚本都能直接运行", "一键修复会改为 RemoteSigned（本地脚本可运行，网上下载的需签名）。")
	}
	if names := facts["autorun.risky"]; names != "" {
		add("autorun", "medium", "开机自启动项指向临时或用户目录（常见于木马）："+strings.ReplaceAll(names, ";", "、"), "在任务管理器「启动」页或注册表 Run 键中确认这些程序；不认识的删除并用 Defender 全盘扫描。")
	}
	if names := facts["tasks.risky"]; names != "" {
		add("tasks", "medium", "计划任务从临时或用户目录运行程序："+strings.ReplaceAll(names, ";", "、"), "在「任务计划程序」中检查这些任务；不认识的禁用并删除对应程序。")
	}
	if names := facts["proc.temp"]; names != "" {
		add("temp-process", "medium", "正在从临时目录运行的进程："+strings.ReplaceAll(names, ";", "、"), "安装程序之外从 Temp 运行的进程很可疑：结束它并用 Defender 扫描。")
	}
	if names := facts["shares.everyone"]; names != "" {
		add("shares", "medium", "这些共享目录允许 Everyone 访问："+strings.ReplaceAll(names, ";", "、"), "在共享属性中删除 Everyone，只授予需要的账户。")
	}
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// windowsFixes are the findings the panel can fix; the scripts run as
// SYSTEM through the Agent.
var windowsFixes = map[string]string{
	// Everything the host serves now stays reachable: remote desktop and the
	// current listening ports are allowed before the firewall starts.
	"firewall": `Enable-NetFirewallRule -DisplayGroup 'Remote Desktop' -ErrorAction SilentlyContinue
$ports = Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue | Where-Object { $_.LocalAddress -notin '127.0.0.1','::1' } | Select-Object -ExpandProperty LocalPort -Unique
if ($ports) { New-NetFirewallRule -DisplayName 'ServerPanel keep current services' -Direction Inbound -Action Allow -Protocol TCP -LocalPort $ports | Out-Null }
Set-NetFirewallProfile -Profile Domain,Private,Public -Enabled True`,
	"antivirus":        `Start-Service -Name WinDefend -ErrorAction SilentlyContinue; Set-MpPreference -DisableRealtimeMonitoring $false`,
	"av-signatures":    `Update-MpSignature`,
	"rdp-nla":          `Set-ItemProperty -Path 'HKLM:\System\CurrentControlSet\Control\Terminal Server\WinStations\RDP-Tcp' -Name UserAuthentication -Value 1`,
	"uac":              `Set-ItemProperty -Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System' -Name EnableLUA -Value 1; 'restart required'`,
	"smb1":             `Set-SmbServerConfiguration -EnableSMB1Protocol $false -Force`,
	"guest":            `Get-LocalUser | Where-Object { $_.SID -like '*-501' } | Disable-LocalUser`,
	"autologon":        `$k = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'; Set-ItemProperty -Path $k -Name AutoAdminLogon -Value '0'; Remove-ItemProperty -Path $k -Name DefaultPassword -ErrorAction SilentlyContinue`,
	"password-length":  `net accounts /minpwlen:8; if ($LASTEXITCODE -ne 0) { throw 'net accounts failed' }`,
	"lockout":          `net accounts /lockoutthreshold:10 /lockoutduration:30 /lockoutwindow:30; if ($LASTEXITCODE -ne 0) { throw 'net accounts failed' }`,
	"wu-disabled":      `Set-Service -Name wuauserv -StartupType Manual; Start-Service -Name wuauserv`,
	"execpolicy":       `Set-ExecutionPolicy -ExecutionPolicy RemoteSigned -Scope LocalMachine -Force`,
	"defender-threats": `Remove-MpThreat; Start-MpScan -ScanType QuickScan`,
	"logon-bruteforce": "", // built from the report's addresses
}

// WindowsFixable reports whether the panel can fix a finding by itself.
func WindowsFixable(code string) bool { _, ok := windowsFixes[code]; return ok }

// bruteforceBlockScript blocks the addresses that failed to sign in ten
// times or more in the last report.
func bruteforceBlockScript(facts map[string]string, spared func(string) bool) (string, error) {
	ips := bruteforceAddresses(facts, spared)
	if len(ips) == 0 {
		return "", errors.New("没有失败 10 次以上的公网来源可以封禁")
	}
	// The block ends by itself after seven days; a scheduled task removes it.
	name := "ServerPanel block brute force " + time.Now().Format("20060102-150405")
	return fmt.Sprintf(`New-NetFirewallRule -DisplayName '%[1]s' -Direction Inbound -Action Block -RemoteAddress @('%[2]s') | Out-Null
$a = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -Command Remove-NetFirewallRule -DisplayName '%[1]s'; Unregister-ScheduledTask -TaskName '%[1]s' -Confirm:`+"`"+`$false"
Register-ScheduledTask -TaskName '%[1]s' -Action $a -Trigger (New-ScheduledTaskTrigger -Once -At (Get-Date).AddDays(7)) -User SYSTEM -RunLevel Highest -Force | Out-Null
'blocked %[3]s for 7 days'`, name, strings.Join(ips, "','"), strings.Join(ips, " ")), nil
}

func bruteforceAddresses(facts map[string]string, spared func(string) bool) []string {
	var ips []string
	for _, item := range strings.Split(facts["logon.failips"], ";") {
		index := strings.LastIndex(item, ":")
		if index < 0 {
			continue
		}
		address, count := item[:index], item[index+1:]
		n, err := strconv.Atoi(count)
		if ip := net.ParseIP(strings.TrimSpace(address)); ip != nil && err == nil && n >= 10 && !ip.IsLoopback() && !ip.IsPrivate() && !spared(ip.String()) {
			ips = append(ips, ip.String())
		}
	}
	return ips
}

// FixWindows applies the fix for one finding ("all" fixes every fixable
// finding of the last check), then checks the host again.
func (s *Service) FixWindows(ctx context.Context, hostID, code string) (string, error) {
	if s.WindowsRunner == nil {
		return "", errors.New("Windows checks are unavailable")
	}
	report, err := s.CollectWindows(ctx, hostID)
	if err != nil {
		return "", err
	}
	var codes []string
	for _, finding := range report.Findings {
		// Turning a firewall on can cut off services, so it is only done when
		// asked for by name.
		if WindowsFixable(finding.Code) && (code == finding.Code || (code == "all" && finding.Code != "firewall")) {
			codes = append(codes, finding.Code)
		}
	}
	if len(codes) == 0 {
		if code != "all" && !WindowsFixable(code) {
			return "", fmt.Errorf("%w: 这个问题需要手动处理", ErrInvalid)
		}
		if code != "all" && !windowsFindingObserved(report.Facts, code) {
			return "", errors.New("无法验证该项目，请先完成安全检查")
		}
		return "没有可自动修复的项目；其他问题请分别处理", nil
	}
	var done, failed []string
	for _, item := range codes {
		script := windowsFixes[item]
		if item == "logon-bruteforce" {
			if script, err = bruteforceBlockScript(report.Facts, func(address string) bool { return s.addressProtected(ctx, hostID, address) }); err != nil {
				failed = append(failed, item+"："+err.Error())
				continue
			}
		}
		output, runErr := s.WindowsRunner(ctx, hostID, "$ErrorActionPreference = 'Stop'\n"+script, 5*time.Minute)
		if runErr != nil {
			failed = append(failed, item+"："+clip(strings.TrimSpace(output+" "+runErr.Error()), 200))
			continue
		}
		done = append(done, item)
	}
	after, err := s.CollectWindows(ctx, hostID)
	if err != nil {
		return fmt.Sprintf("已执行 %d 项，复查失败", len(done)), fmt.Errorf("修复后复查失败，不能确认已修复：%w", err)
	}
	remaining := map[string]bool{}
	for _, finding := range after.Findings {
		remaining[finding.Code] = true
	}
	verified := 0
	for _, item := range done {
		blocked := false
		if item == "logon-bruteforce" && after.Facts["logon.blockedips"] != "unknown" {
			ips := bruteforceAddresses(report.Facts, func(address string) bool { return s.addressProtected(ctx, hostID, address) })
			blocked = len(ips) > 0
			for _, ip := range ips {
				found := false
				for _, got := range strings.Split(after.Facts["logon.blockedips"], ";") {
					if ip == strings.TrimSuffix(got, "/32") || ip == strings.TrimSuffix(got, "/128") {
						found = true
					}
				}
				blocked = blocked && found
			}
		}
		if !blocked && (remaining[item] || !windowsFindingObserved(after.Facts, item)) {
			failed = append(failed, item+"：复查未确认问题已消除")
		} else {
			verified++
		}
	}
	summary := fmt.Sprintf("已验证修复 %d 项；复查：%s", verified, windowsSummary(after))
	if len(failed) > 0 {
		return summary, errors.New(summary + "；失败：" + strings.Join(failed, "；"))
	}
	return summary, nil
}
