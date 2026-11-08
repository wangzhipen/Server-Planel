package security

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The CIS gap report maps what the panel already checks on each Linux host
// (SSH settings, kernel parameters and file permissions, the firewall,
// fail2ban, file integrity, security updates) to CIS Benchmark
// recommendations. It reads stored check results only; a control whose
// check has not run is "unknown", not a pass. Recommendation numbers differ
// between distributions, so controls name their chapter and title.

const (
	CISPass    = "pass"
	CISFail    = "fail"
	CISUnknown = "unknown"
)

type CISControl struct {
	ID      string   `json:"id"`
	Chapter string   `json:"chapter"` // 1 initial setup | 3 network | 5 access | 6 maintenance
	Title   string   `json:"title"`
	Want    string   `json:"want"`
	Fix     string   `json:"fix"`   // hardening | ssh | firewall | fail2ban | integrity | vuln | keys
	Extra   bool     `json:"extra"` // not a CIS recommendation, a common addition
	Weight  Severity `json:"severity"`
}

type CISResult struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Current string `json:"current,omitempty"`
}

type CISHost struct {
	HostID    string      `json:"hostId"`
	Name      string      `json:"name"`
	Pass      int         `json:"pass"`
	Fail      int         `json:"fail"`
	Unknown   int         `json:"unknown"`
	Percent   int         `json:"percent"` // passes among the controls checked; -1 when none was
	CheckedAt *time.Time  `json:"checkedAt,omitempty"`
	Results   []CISResult `json:"results"`
}

type CISReport struct {
	GeneratedAt time.Time    `json:"generatedAt"`
	Controls    []CISControl `json:"controls"`
	Hosts       []CISHost    `json:"hosts"`
	Skipped     []string     `json:"skipped"` // Windows or disabled hosts, by name
	Pass        int          `json:"pass"`
	Fail        int          `json:"fail"`
	Unknown     int          `json:"unknown"`
}

// CISControls lists the mapped controls in report order.
var CISControls = []CISControl{
	{"aslr", "1", "开启地址空间随机化（ASLR）", "kernel.randomize_va_space = 2", "hardening", false, Medium},
	{"core_dumps", "1", "限制特权程序的内存转储", "fs.suid_dumpable = 0", "hardening", false, Low},
	{"integrity", "1", "启用文件完整性检查", "已建立完整性基线", "integrity", false, Medium},
	{"updates", "1", "安装全部安全更新", "没有待装的安全更新", "vuln", false, High},
	{"source_route", "3", "拒绝源路由数据包", "net.ipv4.conf.all.accept_source_route = 0", "hardening", false, Low},
	{"redirects", "3", "不接受 ICMP 重定向", "accept_redirects = 0（IPv4 全部与默认、IPv6）", "hardening", false, Low},
	{"send_redirects", "3", "不发送 ICMP 重定向", "net.ipv4.conf.all.send_redirects = 0", "hardening", false, Low},
	{"log_martians", "3", "记录可疑来源地址的数据包", "net.ipv4.conf.all.log_martians = 1", "hardening", false, Low},
	{"icmp_broadcasts", "3", "忽略广播 ICMP 请求", "net.ipv4.icmp_echo_ignore_broadcasts = 1", "hardening", false, Low},
	{"bogus_icmp", "3", "忽略伪造的 ICMP 错误响应", "net.ipv4.icmp_ignore_bogus_error_responses = 1", "hardening", false, Low},
	{"syncookies", "3", "开启 TCP SYN Cookies", "net.ipv4.tcp_syncookies = 1", "hardening", false, Medium},
	{"firewall", "3", "启用防火墙并默认拒绝入站", "有防火墙且其他入站默认拒绝", "firewall", false, High},
	{"cron_perms", "5", "计划任务配置仅 root 可访问", "/etc/crontab、/etc/cron.d 去掉组和其他用户权限", "hardening", false, Low},
	{"sshd_config_perms", "5", "SSH 配置文件仅 root 可读写", "/etc/ssh/sshd_config 去掉组和其他用户权限", "hardening", false, Low},
	{"ssh_root", "5", "禁止 root 用密码登录 SSH", "PermitRootLogin 不为 yes", "ssh", false, Medium},
	{"ssh_empty", "5", "禁止空密码登录 SSH", "PermitEmptyPasswords no", "ssh", false, Critical},
	{"ssh_maxauthtries", "5", "限制 SSH 单次连接的认证次数", "MaxAuthTries ≤ 4", "ssh", false, Low},
	{"ssh_x11", "5", "关闭 SSH X11 转发", "X11Forwarding no", "ssh", false, Low},
	{"ssh_loglevel", "5", "SSH 日志级别足够审计", "LogLevel INFO 或 VERBOSE", "ssh", false, Low},
	{"ssh_grace", "5", "缩短 SSH 登录等待时间", "LoginGraceTime ≤ 60 秒", "ssh", false, Low},
	{"ssh_idle", "5", "设置 SSH 空闲超时", "ClientAliveInterval 大于 0", "ssh", false, Low},
	{"sudoers_perms", "5", "sudo 配置仅 root 可读", "/etc/sudoers 去掉其他用户权限", "hardening", false, Low},
	{"brute_force", "5", "防暴力破解（fail2ban 运行中）", "fail2ban 已安装并运行", "fail2ban", true, Medium},
	{"ssh_weak_keys", "5", "不使用弱 SSH 公钥", "没有 DSA 或小于 2048 位的 RSA 公钥", "keys", true, Medium},
	{"passwd_perms", "6", "/etc/passwd 只允许 root 修改", "去掉组和其他用户的写权限", "hardening", false, Medium},
	{"shadow_perms", "6", "其他用户不可访问 /etc/shadow 和 /etc/gshadow", "去掉其他用户权限", "hardening", false, Medium},
}

// cisHardening maps a control to the hardening items that must all pass.
var cisHardening = map[string][]string{
	"aslr":              {"sysctl.aslr"},
	"core_dumps":        {"sysctl.suid_dumpable"},
	"source_route":      {"sysctl.source_route"},
	"redirects":         {"sysctl.accept_redirects", "sysctl.default_accept_redirects", "sysctl.ipv6_accept_redirects"},
	"send_redirects":    {"sysctl.send_redirects"},
	"log_martians":      {"sysctl.log_martians"},
	"icmp_broadcasts":   {"sysctl.icmp_broadcasts"},
	"bogus_icmp":        {"sysctl.bogus_icmp"},
	"syncookies":        {"sysctl.syncookies"},
	"cron_perms":        {"mode.crontab", "mode.cron_d"},
	"sshd_config_perms": {"mode.sshd_config"},
	"sudoers_perms":     {"mode.sudoers"},
	"passwd_perms":      {"mode.passwd"},
	"shadow_perms":      {"mode.shadow", "mode.gshadow"},
}

// cisInputs are one host's stored check results; nil means never checked.
type cisInputs struct {
	Hardening *HardeningReport
	SSH       *SSHReport
	Firewall  *FirewallReport
	Fail2ban  *Fail2banStatus
	Integrity *IntegrityReport
	// SecurityUpdates is the latest finished vuln check's count; -1 when none ran.
	SecurityUpdates int
	CheckedAt       time.Time
}

func cisEvaluate(id string, in cisInputs) CISResult {
	result := CISResult{ID: id, Status: CISUnknown}
	verdict := func(ok bool, current string) CISResult {
		result.Status, result.Current = CISFail, current
		if ok {
			result.Status = CISPass
		}
		return result
	}
	if items, ok := cisHardening[id]; ok {
		if in.Hardening == nil {
			return result
		}
		failed := []string{}
		seen := 0
		for _, item := range in.Hardening.Items {
			for _, want := range items {
				// A value the check could not read (or a file this system lacks) says nothing.
				if item.ID != want || item.Missing {
					continue
				}
				seen++
				if !item.OK {
					failed = append(failed, item.Target+" = "+item.Current)
				}
			}
		}
		if seen == 0 {
			return result
		}
		return verdict(len(failed) == 0, strings.Join(failed, "；"))
	}
	ssh := func(key string) (string, bool) {
		if in.SSH == nil || !in.SSH.Available {
			return "", false
		}
		value, ok := in.SSH.Settings[key]
		return strings.ToLower(strings.TrimSpace(value)), ok
	}
	sshCheck := func(key string, ok func(string) bool) CISResult {
		value, present := ssh(key)
		if !present {
			return result
		}
		return verdict(ok(value), key+" "+value)
	}
	number := func(value string) int {
		n, err := strconv.Atoi(strings.TrimSuffix(value, "s"))
		if err != nil {
			return -1
		}
		return n
	}
	switch id {
	case "ssh_root":
		return sshCheck("permitrootlogin", func(v string) bool { return v != "yes" })
	case "ssh_empty":
		return sshCheck("permitemptypasswords", func(v string) bool { return v == "no" })
	case "ssh_maxauthtries":
		return sshCheck("maxauthtries", func(v string) bool { n := number(v); return n > 0 && n <= 4 })
	case "ssh_x11":
		return sshCheck("x11forwarding", func(v string) bool { return v == "no" })
	case "ssh_loglevel":
		return sshCheck("loglevel", func(v string) bool { return v == "info" || v == "verbose" })
	case "ssh_grace":
		return sshCheck("logingracetime", func(v string) bool { n := number(v); return n > 0 && n <= 60 })
	case "ssh_idle":
		return sshCheck("clientaliveinterval", func(v string) bool { return number(v) > 0 })
	case "ssh_weak_keys":
		if in.SSH == nil || in.SSH.KeyList == nil {
			return result
		}
		weak := []string{}
		for _, key := range in.SSH.KeyList {
			if key.Weak {
				weak = append(weak, fmt.Sprintf("%s %s %d", key.User, key.Type, key.Bits))
			}
		}
		return verdict(len(weak) == 0, strings.Join(weak, "；"))
	case "firewall":
		if in.Firewall == nil {
			return result
		}
		backend, policy := in.Firewall.Backend, in.Firewall.Default
		current := backend
		if policy != "" {
			current += "，默认 " + policy
		}
		switch {
		case backend == "" || backend == "none":
			return verdict(false, "没有启用防火墙")
		case backend == "iptables":
			return verdict(policy == "drop" || policy == "reject", current)
		case backend == "firewalld":
			return verdict(policy != "accept", current)
		case backend == "ufw":
			return verdict(policy != "allow", current)
		}
		return verdict(true, current)
	case "brute_force":
		if in.Fail2ban == nil {
			return result
		}
		state := map[bool]string{true: "运行中", false: "未运行"}[in.Fail2ban.Running]
		if !in.Fail2ban.Installed {
			state = "未安装"
		}
		return verdict(in.Fail2ban.Running, state)
	case "integrity":
		if in.Integrity == nil {
			return verdict(false, "还没有建立基线")
		}
		return verdict(in.Integrity.BaselineAt != "" || in.Integrity.BaselineCreated, "基线 "+in.Integrity.BaselineAt)
	case "updates":
		if in.SecurityUpdates < 0 {
			return result
		}
		return verdict(in.SecurityUpdates == 0, fmt.Sprintf("待装安全更新 %d 个", in.SecurityUpdates))
	}
	return result
}

func buildCISHost(host HostRef, in cisInputs) CISHost {
	out := CISHost{HostID: host.ID, Name: host.Name, Percent: -1, Results: make([]CISResult, 0, len(CISControls))}
	if !in.CheckedAt.IsZero() {
		at := in.CheckedAt.UTC()
		out.CheckedAt = &at
	}
	for _, control := range CISControls {
		result := cisEvaluate(control.ID, in)
		switch result.Status {
		case CISPass:
			out.Pass++
		case CISFail:
			out.Fail++
		default:
			out.Unknown++
		}
		out.Results = append(out.Results, result)
	}
	if checked := out.Pass + out.Fail; checked > 0 {
		out.Percent = out.Pass * 100 / checked
	}
	return out
}

func cisLinux(host HostRef) bool {
	return host.Enabled && !strings.Contains(strings.ToLower(host.OS), "windows")
}

// CISGap builds the gap report for every enabled Linux host from the stored
// check results.
func (s *Service) CISGap(ctx context.Context) (CISReport, error) {
	report := CISReport{GeneratedAt: s.now().UTC(), Controls: CISControls, Hosts: []CISHost{}, Skipped: []string{}}
	for _, host := range s.hostsList(ctx) {
		if !cisLinux(host) {
			report.Skipped = append(report.Skipped, host.Name)
			continue
		}
		in := cisInputs{SecurityUpdates: -1}
		load := func(tool string, into any) bool {
			raw, at, err := s.Store.Report(ctx, host.ID, tool)
			if err != nil || len(raw) == 0 || json.Unmarshal(raw, into) != nil {
				return false
			}
			if at.After(in.CheckedAt) {
				in.CheckedAt = at
			}
			return true
		}
		var hardening HardeningReport
		if load("hardening", &hardening) {
			in.Hardening = &hardening
		}
		var ssh SSHReport
		if load("ssh", &ssh) {
			in.SSH = &ssh
		}
		var firewall FirewallReport
		if load("firewall", &firewall) {
			in.Firewall = &firewall
		}
		var fail2ban Fail2banStatus
		if load("fail2ban", &fail2ban) {
			in.Fail2ban = &fail2ban
		}
		var integrity IntegrityReport
		if load("integrity", &integrity) {
			in.Integrity = &integrity
		}
		if jobs, err := s.Store.Jobs(ctx, host.ID, false, 50); err == nil {
			for _, job := range jobs {
				if job.Tool != "vuln" || job.Status != "done" {
					continue
				}
				var summary map[string]int
				if json.Unmarshal(job.Summary, &summary) == nil {
					in.SecurityUpdates = summary["securityUpdates"]
					if job.FinishedAt != nil && job.FinishedAt.After(in.CheckedAt) {
						in.CheckedAt = *job.FinishedAt
					}
				}
				break
			}
		}
		item := buildCISHost(host, in)
		report.Pass, report.Fail, report.Unknown = report.Pass+item.Pass, report.Fail+item.Fail, report.Unknown+item.Unknown
		report.Hosts = append(report.Hosts, item)
	}
	sort.SliceStable(report.Hosts, func(i, j int) bool { return report.Hosts[i].Name < report.Hosts[j].Name })
	sort.Strings(report.Skipped)
	return report, nil
}
