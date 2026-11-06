package security

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Missing probes must not erase risks reported by a previous scan.
var windowsRequirements = map[string][]string{
	"firewall":  {"fw.Domain", "fw.Private", "fw.Public"},
	"antivirus": {"av.realtime"}, "av-signatures": {"av.sigage"},
	"rdp-port": {"rdp.enabled", "rdp.port"}, "rdp-nla": {"rdp.enabled", "rdp.nla"},
	"uac": {"uac"}, "smb1": {"smb1"}, "guest": {"guest"},
	"no-password": {"users.nopassword"}, "autologon": {"autologon"},
	"password-length": {"policy.MinimumPasswordLength"}, "lockout": {"policy.LockoutBadCount"},
	"updates": {"update.last"}, "reboot": {"reboot.pending"}, "exposed-ports": {"listen"},
	"logon-bruteforce": {"logon.fail24h"}, "logon-failures": {"logon.fail24h"},
	"defender-threats": {"threats.active"}, "defender-history": {"threats.30d"},
	"tamper": {"av.tamper"}, "new-users": {"users.new7d"}, "admins": {"admins"},
	"wu-disabled": {"wu.start"}, "execpolicy": {"execpolicy"}, "autorun": {"autorun.risky"},
	"tasks": {"tasks.risky"}, "temp-process": {"proc.temp"}, "shares": {"shares.everyone"},
}

func windowsFindingObserved(facts map[string]string, code string) bool {
	if (code == "rdp-nla" || code == "rdp-port") && facts["rdp.enabled"] == "0" {
		return true
	}
	if code == "antivirus" && facts["av.health"] == "0" {
		return true
	}
	if code == "av-signatures" && facts["av.health"] == "0" && facts["av.realtime"] != "1" {
		return true
	}
	keys, ok := windowsRequirements[code]
	if !ok {
		return false
	}
	for _, key := range keys {
		value, seen := facts[key]
		if !seen || value == "unknown" {
			return false
		}
		switch key {
		case "fw.Domain", "fw.Private", "fw.Public", "av.realtime", "rdp.enabled", "rdp.nla", "uac", "smb1", "guest", "autologon", "reboot.pending", "av.tamper":
			if value != "0" && value != "1" {
				return false
			}
		case "av.sigage", "policy.MinimumPasswordLength", "policy.LockoutBadCount", "logon.fail24h", "threats.active", "threats.30d":
			if n, err := strconv.Atoi(value); err != nil || n < 0 {
				return false
			}
		case "update.last", "rdp.port", "admins", "wu.start", "execpolicy":
			if value == "" {
				return false
			}
		}
	}
	return true
}

func windowsUnknown(facts map[string]string) []string {
	groups := []struct{ code, label string }{
		{"firewall", "防火墙"}, {"antivirus", "防病毒保护"}, {"rdp-nla", "远程桌面身份验证"},
		{"uac", "UAC"}, {"smb1", "SMBv1"}, {"guest", "来宾账户"}, {"no-password", "账户密码要求"},
		{"autologon", "自动登录"}, {"password-length", "密码长度"}, {"lockout", "账户锁定"},
		{"updates", "系统更新"}, {"exposed-ports", "监听端口"}, {"logon-bruteforce", "失败登录日志"},
		{"defender-threats", "Defender 威胁记录"}, {"new-users", "新建账户日志"},
		{"admins", "管理员组"}, {"wu-disabled", "更新服务"}, {"execpolicy", "脚本执行策略"},
		{"autorun", "自启动项"}, {"tasks", "计划任务"}, {"temp-process", "临时目录进程"}, {"shares", "共享目录"},
	}
	unknown := []string{}
	for _, group := range groups {
		if !windowsFindingObserved(facts, group.code) {
			unknown = append(unknown, group.label)
		}
	}
	return unknown
}

func (s *Service) recordWindows(ctx context.Context, hostID string, report WindowsReport) error {
	prefix := "win|" + hostID + "|"
	still := map[string]bool{}
	for code := range windowsRequirements {
		if !windowsFindingObserved(report.Facts, code) {
			still[prefix+code] = true
		}
	}
	for _, finding := range report.Findings {
		category := CategoryBaseline
		switch finding.Code {
		case "defender-threats", "defender-history", "autorun", "tasks", "temp-process":
			category = CategoryMalware
		case "logon-bruteforce", "logon-failures", "new-users":
			category = CategoryLogin
		case "exposed-ports", "rdp-port":
			category = CategoryExposure
		}
		event := Event{HostID: hostID, Category: category, Rule: "windows." + finding.Code, Fingerprint: prefix + finding.Code,
			Severity: Severity(finding.Level), Title: finding.Title, Detail: finding.Fix,
			Evidence: map[string]string{"method": "windows", "code": finding.Code, "checkedAt": report.CheckedAt.Format("2006-01-02T15:04:05Z07:00")}}
		still[event.Fingerprint] = true
		if _, _, err := s.Record(ctx, event); err != nil {
			return fmt.Errorf("record Windows finding %s: %w", finding.Code, err)
		}
	}
	if len(report.Unknown) > 0 {
		event := Event{HostID: hostID, Category: CategorySystem, Rule: "windows.coverage", Fingerprint: prefix + "coverage", Severity: Medium,
			Title: "Windows 安全检查不完整", Detail: "未能验证：" + strings.Join(report.Unknown, "、") + "。请检查 Agent 权限和系统支持后重新检查。"}
		still[event.Fingerprint] = true
		if _, _, err := s.Record(ctx, event); err != nil {
			return err
		}
	}
	_, err := s.Store.ResolveMissing(ctx, prefix, still, s.now())
	return err
}
