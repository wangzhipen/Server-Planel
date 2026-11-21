package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// System hardening: kernel network parameters and permissions of sensitive
// files. Only items that do not change how services behave are offered
// (no ip_forward, rp_filter, password ageing or service changes). Every
// apply records the previous values on the host so it can be rolled back.

type HardeningItem struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // sysctl | mode
	Target   string   `json:"target"`
	Want     string   `json:"want"` // sysctl value, or the permission bits that must be cleared (e.g. "o-rwx")
	Title    string   `json:"title"`
	Why      string   `json:"why"`
	Severity Severity `json:"severity"`
}

// HardeningCatalog lists every item the panel can apply.
var HardeningCatalog = []HardeningItem{
	{"sysctl.syncookies", "sysctl", "net.ipv4.tcp_syncookies", "1", "开启 SYN Cookies", "抵御 SYN 洪水攻击，连接队列满时仍能接受正常连接。", Medium},
	{"sysctl.accept_redirects", "sysctl", "net.ipv4.conf.all.accept_redirects", "0", "不接受 ICMP 重定向", "防止攻击者通过伪造的重定向篡改路由。", Low},
	{"sysctl.default_accept_redirects", "sysctl", "net.ipv4.conf.default.accept_redirects", "0", "新网卡默认不接受 ICMP 重定向", "同上，对之后创建的网卡生效。", Low},
	{"sysctl.ipv6_accept_redirects", "sysctl", "net.ipv6.conf.all.accept_redirects", "0", "IPv6 不接受 ICMP 重定向", "防止 IPv6 路由被篡改。", Low},
	{"sysctl.send_redirects", "sysctl", "net.ipv4.conf.all.send_redirects", "0", "不发送 ICMP 重定向", "服务器不是路由器，不需要发送重定向。", Low},
	{"sysctl.source_route", "sysctl", "net.ipv4.conf.all.accept_source_route", "0", "拒绝源路由数据包", "源路由可被用来绕过网络访问控制。", Low},
	{"sysctl.log_martians", "sysctl", "net.ipv4.conf.all.log_martians", "1", "记录异常来源地址的数据包", "便于发现地址伪造。", Low},
	{"sysctl.icmp_broadcasts", "sysctl", "net.ipv4.icmp_echo_ignore_broadcasts", "1", "忽略广播 ping", "防止被用作 Smurf 放大攻击的反射点。", Low},
	{"sysctl.bogus_icmp", "sysctl", "net.ipv4.icmp_ignore_bogus_error_responses", "1", "忽略伪造的 ICMP 错误", "减少无用日志与干扰。", Low},
	{"sysctl.aslr", "sysctl", "kernel.randomize_va_space", "2", "完全开启地址空间随机化（ASLR）", "提高内存漏洞的利用难度。", Medium},
	{"sysctl.kptr_restrict", "sysctl", "kernel.kptr_restrict", "1", "隐藏内核地址", "防止普通用户读取内核指针辅助提权。", Low},
	{"sysctl.dmesg_restrict", "sysctl", "kernel.dmesg_restrict", "1", "限制普通用户读取内核日志", "内核日志可能泄露辅助提权的信息。", Low},
	{"sysctl.hardlinks", "sysctl", "fs.protected_hardlinks", "1", "保护硬链接", "阻止利用硬链接的提权攻击。", Low},
	{"sysctl.symlinks", "sysctl", "fs.protected_symlinks", "1", "保护符号链接", "阻止 /tmp 等目录中的符号链接攻击。", Low},
	{"sysctl.suid_dumpable", "sysctl", "fs.suid_dumpable", "0", "禁止特权程序生成内存转储", "内存转储可能包含密码等敏感数据。", Low},
	{"mode.shadow", "mode", "/etc/shadow", "o-rwx", "其他用户不可访问 /etc/shadow", "该文件保存密码哈希。", Medium},
	{"mode.gshadow", "mode", "/etc/gshadow", "o-rwx", "其他用户不可访问 /etc/gshadow", "该文件保存组密码。", Low},
	{"mode.passwd", "mode", "/etc/passwd", "go-w", "/etc/passwd 只允许 root 修改", "防止账号被篡改。", Medium},
	{"mode.sshd_config", "mode", "/etc/ssh/sshd_config", "go-rwx", "SSH 配置仅 root 可读写", "避免泄露 SSH 配置细节。", Low},
	{"mode.crontab", "mode", "/etc/crontab", "go-rwx", "系统计划任务仅 root 可读写", "防止其他用户查看或利用计划任务。", Low},
	{"mode.cron_d", "mode", "/etc/cron.d", "go-rwx", "/etc/cron.d 仅 root 可访问", "同上。", Low},
	{"mode.sudoers", "mode", "/etc/sudoers", "o-rwx", "其他用户不可读取 sudo 配置", "sudo 配置透露可提权的路径。", Low},
}

func hardeningItem(id string) (HardeningItem, bool) {
	for _, item := range HardeningCatalog {
		if item.ID == id {
			return item, true
		}
	}
	return HardeningItem{}, false
}

// modeBits converts "go-rwx" into the octal bits that must be clear.
func modeBits(want string) (int, bool) {
	who, perms, ok := strings.Cut(want, "-")
	if !ok || who == "" || perms == "" {
		return 0, false
	}
	value := 0
	for _, w := range who {
		shift := map[rune]int{'u': 6, 'g': 3, 'o': 0}[w]
		if w != 'u' && w != 'g' && w != 'o' {
			return 0, false
		}
		for _, p := range perms {
			bit := map[rune]int{'r': 4, 'w': 2, 'x': 1}[p]
			if bit == 0 {
				return 0, false
			}
			value |= bit << shift
		}
	}
	return value, true
}

const hardeningCheckScript = `for k in %s; do printf 'S\t%%s\t%%s\n' "$k" "$(sysctl -n "$k" 2>/dev/null)"; done
for f in %s; do [ -e "$f" ] && printf 'F\t%%s\t%%s\n' "$f" "$(stat -c %%a "$f")"; done
echo __END__`

func hardeningTargets() (sysctls, files []string) {
	for _, item := range HardeningCatalog {
		if item.Kind == "sysctl" {
			sysctls = append(sysctls, item.Target)
		} else {
			files = append(files, item.Target)
		}
	}
	return
}

type HardeningResult struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Why      string   `json:"why"`
	Kind     string   `json:"kind"`
	Target   string   `json:"target"`
	Current  string   `json:"current"`
	Want     string   `json:"want"`
	OK       bool     `json:"ok"`
	Missing  bool     `json:"missing"` // not present on this system
	Severity Severity `json:"severity"`
}

type HardeningReport struct {
	Items     []HardeningResult `json:"items"`
	Passed    int               `json:"passed"`
	Failed    int               `json:"failed"`
	LastApply string            `json:"lastApply,omitempty"` // backup token of the last apply
	Note      string            `json:"note"`
}

func parseHardening(output string) (map[string]string, map[string]string, bool) {
	sysctls, files := map[string]string{}, map[string]string{}
	if !strings.Contains(output, "__END__") {
		return nil, nil, false
	}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		switch fields[0] {
		case "S":
			sysctls[fields[1]] = strings.TrimSpace(fields[2])
		case "F":
			files[fields[1]] = strings.TrimSpace(fields[2])
		}
	}
	return sysctls, files, true
}

func evaluateHardening(sysctls, files map[string]string) HardeningReport {
	report := HardeningReport{Items: []HardeningResult{}, Note: "检查内核参数与敏感文件权限的当前值；加固会记录原值，可一键回滚。"}
	for _, item := range HardeningCatalog {
		result := HardeningResult{ID: item.ID, Title: item.Title, Why: item.Why, Kind: item.Kind, Target: item.Target, Want: item.Want, Severity: item.Severity}
		if item.Kind == "sysctl" {
			result.Current = sysctls[item.Target]
			result.Missing = result.Current == ""
			result.OK = result.Current == item.Want
		} else {
			mode, ok := files[item.Target]
			result.Current, result.Missing = mode, !ok
			if ok {
				var value int
				_, err := fmt.Sscanf(mode, "%o", &value)
				bits, _ := modeBits(item.Want)
				result.OK = err == nil && value&bits == 0
			}
		}
		if result.Missing {
			result.OK = true // nothing to harden on this system
		}
		if result.OK {
			report.Passed++
		} else {
			report.Failed++
		}
		report.Items = append(report.Items, result)
	}
	return report
}

func hardeningEvents(hostID string, report HardeningReport) []Event {
	events := []Event{}
	for _, item := range report.Items {
		if item.OK {
			continue
		}
		events = append(events, Event{Category: CategoryBaseline, Rule: "hardening." + item.ID, Severity: item.Severity, HostID: hostID,
			Fingerprint: "hard|" + hostID + "|" + item.ID, Title: "加固项未满足：" + item.Title,
			Detail:   fmt.Sprintf("%s 当前为 %s，建议 %s。%s 可在「策略管理 → 系统加固」中预览并一键应用，支持回滚。", item.Target, firstNonEmpty(item.Current, "（未设置）"), item.Want, item.Why),
			Evidence: map[string]string{"method": MethodConfig, "target": item.Target, "current": item.Current, "want": item.Want}})
	}
	return events
}

// CheckHardening reads the current values (read-only).
func (s *Service) CheckHardening(ctx context.Context, hostID string) (HardeningReport, error) {
	sysctls, files := hardeningTargets()
	output, err := s.runScript(ctx, hostID, "hardening-check", fmt.Sprintf(hardeningCheckScript, strings.Join(sysctls, " "), strings.Join(files, " ")), 60*time.Second)
	if err != nil {
		return HardeningReport{}, err
	}
	currentSysctl, currentFiles, ok := parseHardening(output)
	if !ok {
		return HardeningReport{}, fmt.Errorf("the hardening check returned nothing: %s", clip(strings.TrimSpace(output), 200))
	}
	report := evaluateHardening(currentSysctl, currentFiles)
	if raw, _, err := s.Store.Report(ctx, hostID, "hardening"); err == nil {
		var previous HardeningReport
		if json.Unmarshal(raw, &previous) == nil {
			report.LastApply = previous.LastApply
		}
	}
	_ = s.Store.SaveReport(ctx, hostID, "hardening", report, s.now())
	s.recordAll(ctx, hardeningEvents(hostID, report), "hard|"+hostID+"|")
	return report, nil
}

// HardeningPolicy selects catalog items to apply.
type HardeningPolicy struct {
	Items []string `json:"items"`
}

func DefaultHardeningPolicy() HardeningPolicy {
	policy := HardeningPolicy{}
	for _, item := range HardeningCatalog {
		policy.Items = append(policy.Items, item.ID)
	}
	return policy
}

func (p HardeningPolicy) Validate() error {
	if len(p.Items) == 0 {
		return fmt.Errorf("%w: choose at least one item", ErrInvalid)
	}
	seen := map[string]bool{}
	for _, id := range p.Items {
		if _, ok := hardeningItem(id); !ok || seen[id] {
			return fmt.Errorf("%w: unknown or repeated item %q", ErrInvalid, id)
		}
		seen[id] = true
	}
	return nil
}

func (s *Service) SaveHardeningPolicy(ctx context.Context, policy HardeningPolicy, note, by string) (PolicyVersion, error) {
	sort.Strings(policy.Items)
	if err := policy.Validate(); err != nil {
		return PolicyVersion{}, err
	}
	return s.Store.SavePolicy(ctx, "hardening", policy, note, by, s.now())
}

func (s *Service) hardeningPolicyVersion(ctx context.Context, version int) (HardeningPolicy, error) {
	item, err := s.Store.Policy(ctx, "hardening", version)
	if err != nil {
		return HardeningPolicy{}, err
	}
	var policy HardeningPolicy
	if err := json.Unmarshal(item.Content, &policy); err != nil {
		return HardeningPolicy{}, err
	}
	return policy, policy.Validate()
}

// PreviewHardeningPolicy lists what a version would change on a host.
func (s *Service) PreviewHardeningPolicy(ctx context.Context, hostID string, version int) ([]PolicyChange, []string, []string, error) {
	policy, err := s.hardeningPolicyVersion(ctx, version)
	if err != nil {
		return nil, nil, nil, err
	}
	raw, _, err := s.Store.Report(ctx, hostID, "hardening")
	if err != nil {
		return []PolicyChange{}, []string{"还没有这台主机的加固检查结果，请先执行「系统加固检查」。"}, []string{}, nil
	}
	var report HardeningReport
	_ = json.Unmarshal(raw, &report)
	return hardeningChanges(policy, report), []string{}, []string{}, nil
}

func hardeningChanges(policy HardeningPolicy, report HardeningReport) []PolicyChange {
	selected := map[string]bool{}
	for _, id := range policy.Items {
		selected[id] = true
	}
	changes := []PolicyChange{}
	for _, item := range report.Items {
		if selected[item.ID] && !item.OK {
			changes = append(changes, PolicyChange{Setting: item.Title + "（" + item.Target + "）", Current: firstNonEmpty(item.Current, "未设置"), Target: item.Want})
		}
	}
	return changes
}

const sysctlFile = "/etc/sysctl.d/90-server-panel-hardening.conf"

// hardeningApplyScript backs up the previous values, applies the items and
// verifies them; a failed verification restores the backup.
func hardeningApplyScript(token string, items []HardeningItem) (string, error) {
	if !jobIDPattern.MatchString(token) {
		return "", ErrInvalid
	}
	var sysctls, sysctlLines, modes strings.Builder
	for _, item := range items {
		switch item.Kind {
		case "sysctl":
			fmt.Fprintf(&sysctls, " %s", item.Target)
			fmt.Fprintf(&sysctlLines, "%s = %s\n", item.Target, item.Want)
		case "mode":
			fmt.Fprintf(&modes, "%s %s\n", item.Target, item.Want)
		}
	}
	return fmt.Sprintf(`B=%s/%s; F=%s; mkdir -p %s
: > "$B.bak"
for k in%s; do v=$(sysctl -n "$k" 2>/dev/null) && printf 'S %%s %%s\n' "$k" "$v" >> "$B.bak"; done
printf '%%s' %s | while read -r f m; do [ -e "$f" ] && printf 'F %%s %%s\n' "$f" "$(stat -c %%a "$f")" >> "$B.bak"; done
if [ -f "$F" ]; then cp -p "$F" "$B.conf"; else : > "$B.noconf"; fi
restore() {
  while read -r t a b; do case $t in S) sysctl -q -w "$a=$b" >/dev/null 2>&1 ;; F) chmod "$b" "$a" ;; esac; done < "$B.bak"
  if [ -f "$B.conf" ]; then cp -p "$B.conf" "$F"; else rm -f "$F"; fi
}
bad=""
{ grep -v '^# server-panel' "$F" 2>/dev/null | grep -v -E "^($(printf '%%s' %s | awk '{printf "%%s%%s", (NR>1?"|":""), $1}' | sed 's/\./\\./g'))[[:space:]]*="; printf '# server-panel hardening (managed by Server Panel Security Center)\n%%s' %s; } > "$F.new" && mv "$F.new" "$F" && chmod 644 "$F"
printf '%%s' %s | while read -r k eq v; do sysctl -q -w "$k=$v" >/dev/null 2>&1; done
printf '%%s' %s | while read -r k eq v; do [ -n "$(sysctl -n "$k" 2>/dev/null)" ] || continue; [ "$(sysctl -n "$k")" = "$v" ] || echo "$k" >> "$B.bad"; done
printf '%%s' %s | while read -r f m; do [ -e "$f" ] && { chmod "$m" "$f" || echo "$f" >> "$B.bad"; }; done
if [ -s "$B.bad" ]; then bad=$(tr '\n' ' ' < "$B.bad"); restore; echo "__FAILED__ not effective: $bad"; exit 1; fi
echo __APPLIED__`, workDir, token, sysctlFile, workDir, sysctls.String(), shellQuote(modes.String()), shellQuote(sysctlLines.String()), shellQuote(sysctlLines.String()), shellQuote(sysctlLines.String()), shellQuote(sysctlLines.String()), shellQuote(modes.String())), nil
}

func hardeningRollbackScript(token string) (string, error) {
	if !jobIDPattern.MatchString(token) {
		return "", ErrInvalid
	}
	return fmt.Sprintf(`B=%s/%s; F=%s
[ -f "$B.bak" ] || { echo "__FAILED__ no backup"; exit 1; }
while read -r t a b; do case $t in S) sysctl -q -w "$a=$b" >/dev/null 2>&1 ;; F) chmod "$b" "$a" ;; esac; done < "$B.bak"
if [ -f "$B.conf" ]; then cp -p "$B.conf" "$F"; else rm -f "$F"; fi
echo __RESTORED__`, workDir, token, sysctlFile), nil
}

// ApplyHardeningPolicy applies a version to one host and re-checks.
func (s *Service) ApplyHardeningPolicy(ctx context.Context, hostID string, version int) (string, error) {
	policy, err := s.hardeningPolicyVersion(ctx, version)
	if err != nil {
		return "", err
	}
	record := func(status, message string) {
		_ = s.Store.SetPolicyHost(ctx, PolicyHostState{HostID: hostID, Kind: "hardening", Version: version, Status: status, Message: message, AppliedAt: s.now()})
	}
	before, err := s.CheckHardening(ctx, hostID)
	if err != nil {
		record("failed", err.Error())
		return "", err
	}
	selected := map[string]bool{}
	for _, id := range policy.Items {
		selected[id] = true
	}
	items := []HardeningItem{}
	outside := 0
	for _, result := range before.Items {
		if selected[result.ID] && !result.OK {
			item, _ := hardeningItem(result.ID)
			items = append(items, item)
		} else if !selected[result.ID] && !result.OK {
			outside++
		}
	}
	if len(items) == 0 {
		// Say what the policy covers (S-02): "nothing to change" while the
		// check still listed failures read as a broken button.
		message := fmt.Sprintf("策略包含的 %d 项都已满足，无需变更", len(policy.Items))
		if outside > 0 {
			message += fmt.Sprintf("；另有 %d 项未满足但不在策略里，可在「策略管理」中加入", outside)
		}
		record("applied", message)
		return fmt.Sprintf("系统加固 v%d：%s", version, message), nil
	}
	token := "hard-" + newID()
	script, err := hardeningApplyScript(token, items)
	if err != nil {
		return "", err
	}
	output, err := s.runScript(ctx, hostID, "hardening-apply", script, 90*time.Second)
	if err != nil {
		record("failed", err.Error())
		return "", err
	}
	if !strings.Contains(output, "__APPLIED__") {
		message := strings.TrimSpace(output)
		if index := strings.Index(message, "__FAILED__"); index >= 0 {
			message = strings.TrimSpace(message[index+len("__FAILED__"):])
		}
		record("failed", "已恢复原值："+clip(message, 400))
		return "", fmt.Errorf("hardening was not applied and the previous values are back: %s", clip(message, 300))
	}
	after, err := s.CheckHardening(ctx, hostID)
	if err == nil {
		after.LastApply = token
		_ = s.Store.SaveReport(ctx, hostID, "hardening", after, s.now())
	}
	record("applied", fmt.Sprintf("已应用并验证 %d 项（备份 %s，可回滚）", len(items), token))
	return fmt.Sprintf("系统加固 v%d 已应用并验证 %d 项", version, len(items)), nil
}

// RollbackHardening restores the values recorded before the last apply.
func (s *Service) RollbackHardening(ctx context.Context, hostID string) (string, error) {
	raw, _, err := s.Store.Report(ctx, hostID, "hardening")
	if err != nil {
		return "", errors.New("no hardening has been applied to this host")
	}
	var report HardeningReport
	_ = json.Unmarshal(raw, &report)
	if report.LastApply == "" {
		return "", errors.New("no hardening has been applied to this host")
	}
	script, err := hardeningRollbackScript(report.LastApply)
	if err != nil {
		return "", err
	}
	output, err := s.runScript(ctx, hostID, "hardening-rollback", script, 60*time.Second)
	if err != nil {
		return "", err
	}
	if !strings.Contains(output, "__RESTORED__") {
		return "", errors.New(clip(strings.TrimSpace(output), 300))
	}
	_ = s.Store.SetPolicyHost(ctx, PolicyHostState{HostID: hostID, Kind: "hardening", Status: "rolled_back", Message: "已回滚到加固前的值（" + report.LastApply + "）", AppliedAt: s.now()})
	after, err := s.CheckHardening(ctx, hostID)
	if err == nil {
		after.LastApply = ""
		_ = s.Store.SaveReport(ctx, hostID, "hardening", after, s.now())
	}
	return "已回滚系统加固", nil
}
