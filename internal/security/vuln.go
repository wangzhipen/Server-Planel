package security

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Vulnerabilities and security updates. Every finding says how it was
// detected; none of it is exploit verification:
//   advisory  the distribution's security advisories (dnf/yum updateinfo)
//             matched against installed package versions
//   repo      updates offered by the distribution's security repository
//             (apt *-security pockets)
//   version   versions compared with known end-of-support dates or with
//             available updates that carry no security metadata
//   config    state read from the host (a newer kernel waiting for reboot)

const (
	MethodAdvisory = "advisory"
	MethodRepo     = "repo"
	MethodVersion  = "version"
	MethodConfig   = "config"
)

// MethodLabels names each detection method for people.
var MethodLabels = map[string]string{
	MethodAdvisory: "安全公告匹配（发行版公告 × 已安装版本，未做利用验证）",
	MethodRepo:     "安全仓库匹配（发行版 security 仓库提供的更新）",
	MethodVersion:  "版本匹配（版本号与支持周期 / 可用更新比对）",
	MethodConfig:   "配置检查（读取主机当前状态）",
	"signature":    "特征码匹配（ClamAV 病毒库）",
	"log":          "日志分析",
	MethodBaseline: "基线比对（与已确认的快照比较）",
	"package":      "软件包校验（rpm -V / dpkg -V）",
	"process":      "进程检查（采集时刻的进程快照）",
}

const vulnJobBody = `. /etc/os-release 2>/dev/null; printf 'OS\t%s\t%s\t%s\n' "$ID" "$VERSION_ID" "$PRETTY_NAME"
printf 'KR\t%s\n' "$(uname -r)"
if command -v dnf >/dev/null 2>&1; then PM=dnf; elif command -v yum >/dev/null 2>&1; then PM=yum; elif command -v apt-get >/dev/null 2>&1; then PM=apt; elif command -v apk >/dev/null 2>&1; then PM=apk; else PM=none; fi
printf 'PM\t%s\n' "$PM"
case $PM in
dnf|yum)
  if [ $PM = dnf ]; then dnf -q updateinfo list --security 2>&1; else yum -q updateinfo list security 2>&1; fi | awk 'NF>=3 && ($2 ~ /\/Sec\.$/ || $2 == "security") {print "A\t"$0}' | head -n 2000
  $PM -q check-update 2>/dev/null | awk 'NF==3 && $1 ~ /\./ {print "U\t"$1"\t"$2"\t"$3}' | head -n 2000
  printf 'KL\t%s\n' "$(rpm -q --last kernel kernel-core 2>/dev/null | head -n 1 | awk '{print $1}')"
  command -v needs-restarting >/dev/null 2>&1 && { needs-restarting -r >/dev/null 2>&1; [ $? -eq 1 ] && printf 'RB\t1\n'; } ;;
apt)
  apt-get update -qq >/dev/null 2>&1 || printf 'WARN\tapt-get update failed; package lists may be stale\n'
  apt-get -s upgrade 2>/dev/null | grep '^Inst ' | sed 's/^/AP\t/' | head -n 2000 ;;
apk)
  apk update -q >/dev/null 2>&1; apk version -l '<' 2>/dev/null | awk 'NR>1 {print "U\t"$1"\t"$3"\t"}' | head -n 2000 ;;
esac
[ -f /var/run/reboot-required ] && printf 'RB\t1\n'
echo __END__
`

// patchJobBody installs only the distribution's security updates.
const patchJobBody = `if command -v dnf >/dev/null 2>&1; then dnf -y upgrade --security 2>&1 | tail -n 40
elif command -v yum >/dev/null 2>&1; then yum -y update --security 2>&1 | tail -n 40
elif command -v apt-get >/dev/null 2>&1; then
  apt-get update -qq >/dev/null 2>&1
  P=$(apt-get -s upgrade 2>/dev/null | awk '/^Inst / && /-security/ {print $2}')
  if [ -z "$P" ]; then echo "No security updates"; else DEBIAN_FRONTEND=noninteractive apt-get -y -o Dpkg::Options::=--force-confold install --only-upgrade $P 2>&1 | tail -n 40; fi
else echo "__UNSUPPORTED__ this package manager does not mark security updates"; exit 3; fi
`

type Advisory struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // critical | important | moderate | low | unknown
	Package  string `json:"package"`
}

type PackageUpdate struct {
	Name      string `json:"name"`
	Current   string `json:"current,omitempty"`
	Available string `json:"available"`
	Repo      string `json:"repo,omitempty"`
	Security  bool   `json:"security"`
}

type VulnFinding struct {
	Key      string   `json:"key"`
	Severity Severity `json:"severity"`
	Method   string   `json:"method"`
	Title    string   `json:"title"`
	Detail   string   `json:"detail"`
}

type VulnReport struct {
	OS             string          `json:"os"`
	OSID           string          `json:"osId"`
	OSVersion      string          `json:"osVersion"`
	PackageManager string          `json:"packageManager"`
	Kernel         string          `json:"kernel"`
	LatestKernel   string          `json:"latestKernel,omitempty"`
	RebootRequired bool            `json:"rebootRequired"`
	Advisories     []Advisory      `json:"advisories"`
	Updates        []PackageUpdate `json:"updates"`
	SecurityData   bool            `json:"securityData"` // the host supplied security metadata
	Findings       []VulnFinding   `json:"findings"`
	Warnings       []string        `json:"warnings"`
	Note           string          `json:"note"`
}

const vulnNote = "基于包管理器元数据与发行版安全公告的比对结果，不包含漏洞利用验证；未通过包管理器安装的软件（源码编译、二进制、容器镜像内）不在检测范围。"

var advisoryID = regexp.MustCompile(`^[A-Za-z0-9]+(-[A-Za-z]+)*-[0-9]{4}[:\-][0-9A-Za-z:.\-]+$`)

func parseVulnReport(output string) (VulnReport, bool) {
	report := VulnReport{Advisories: []Advisory{}, Updates: []PackageUpdate{}, Findings: []VulnFinding{}, Warnings: []string{}, Note: vulnNote}
	if !strings.Contains(output, "__END__") {
		return report, false
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "OS":
			if len(fields) >= 4 {
				report.OSID, report.OSVersion, report.OS = strings.ToLower(fields[1]), fields[2], fields[3]
			}
		case "KR":
			report.Kernel = fields[1]
		case "KL":
			report.LatestKernel = strings.TrimSpace(fields[1])
		case "PM":
			report.PackageManager = fields[1]
		case "RB":
			report.RebootRequired = true
		case "WARN":
			report.Warnings = append(report.Warnings, fields[1])
		case "A":
			if advisory, ok := parseAdvisoryLine(fields[1]); ok && !seen[advisory.ID+"|"+advisory.Package] {
				seen[advisory.ID+"|"+advisory.Package] = true
				report.Advisories = append(report.Advisories, advisory)
			}
		case "U":
			if len(fields) >= 3 {
				update := PackageUpdate{Name: fields[1], Available: fields[2]}
				if len(fields) > 3 {
					update.Repo = fields[3]
				}
				report.Updates = append(report.Updates, update)
			}
		case "AP":
			if update, ok := parseAptInst(fields[1]); ok {
				report.Updates = append(report.Updates, update)
			}
		}
	}
	report.SecurityData = report.PackageManager == "apt" || len(report.Advisories) > 0
	if report.PackageManager == "dnf" || report.PackageManager == "yum" {
		// Mark the updates that an advisory covers.
		names := map[string]bool{}
		for _, advisory := range report.Advisories {
			names[rpmName(advisory.Package)] = true
		}
		for index := range report.Updates {
			name := report.Updates[index].Name
			if dot := strings.LastIndex(name, "."); dot > 0 {
				name = name[:dot]
			}
			report.Updates[index].Security = names[name]
		}
	}
	report.Findings = vulnFindings(report, time.Now())
	return report, true
}

// parseAdvisoryLine reads "ALSA-2024:1234 Important/Sec. openssl-3.0.7-27.el9.x86_64"
// (dnf 4 / yum) and "ALSA-2024:1234 security Important openssl-... 2024-05-01" (dnf 5).
func parseAdvisoryLine(line string) (Advisory, bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 || !advisoryID.MatchString(fields[0]) {
		return Advisory{}, false
	}
	advisory := Advisory{ID: fields[0], Severity: "unknown", Package: fields[2]}
	if before, ok := strings.CutSuffix(fields[1], "/Sec."); ok {
		advisory.Severity = strings.ToLower(before)
	} else if fields[1] == "security" && len(fields) >= 4 {
		advisory.Severity, advisory.Package = strings.ToLower(fields[2]), fields[3]
	} else {
		return Advisory{}, false
	}
	if advisory.Severity == "none" || advisory.Severity == "" {
		advisory.Severity = "unknown"
	}
	return advisory, true
}

// rpmName strips version, release and arch: openssl-libs-3.0.7-27.el9.x86_64 -> openssl-libs.
func rpmName(nevra string) string {
	parts := strings.Split(nevra, "-")
	if len(parts) < 3 {
		return nevra
	}
	return strings.Join(parts[:len(parts)-2], "-")
}

var aptInst = regexp.MustCompile(`^Inst (\S+)(?: \[([^\]]+)\])? \((\S+) ([^)\[]+)`)

func parseAptInst(line string) (PackageUpdate, bool) {
	match := aptInst.FindStringSubmatch(line)
	if match == nil {
		return PackageUpdate{}, false
	}
	return PackageUpdate{Name: match[1], Current: match[2], Available: match[3], Repo: strings.TrimSpace(match[4]), Security: strings.Contains(match[4], "-security")}, true
}

// endOfSupport lists distributions whose security updates have ended.
var endOfSupport = map[string]string{
	"centos 7": "2024-06-30", "centos 8": "2021-12-31", "rhel 7": "2024-06-30",
	"ubuntu 14.04": "2019-04-30", "ubuntu 16.04": "2021-04-30", "ubuntu 18.04": "2023-05-31", "ubuntu 20.04": "2025-05-31",
	"debian 8": "2018-06-17", "debian 9": "2020-07-06", "debian 10": "2022-09-10", "debian 11": "2024-08-14",
	"alinux 2": "2024-03-31", "almalinux 8": "2029-03-01", "rocky 8": "2029-05-31",
}

func vulnFindings(report VulnReport, now time.Time) []VulnFinding {
	findings := []VulnFinding{}
	version := report.OSVersion
	if report.OSID == "centos" || report.OSID == "rhel" || report.OSID == "almalinux" || report.OSID == "rocky" || report.OSID == "debian" {
		version, _, _ = strings.Cut(version, ".")
	}
	if end, ok := endOfSupport[report.OSID+" "+version]; ok {
		if date, err := time.Parse("2006-01-02", end); err == nil && now.After(date) {
			findings = append(findings, VulnFinding{"vuln.eol", High, MethodVersion, fmt.Sprintf("%s 已停止维护", firstNonEmpty(report.OS, report.OSID+" "+report.OSVersion)),
				fmt.Sprintf("该版本的官方安全更新已于 %s 结束，之后公开的漏洞不会再有官方修复。建议迁移到仍在维护的版本。", end)})
		}
	}
	counts := map[string]int{}
	for _, advisory := range report.Advisories {
		counts[advisory.Severity]++
	}
	security := 0
	for _, update := range report.Updates {
		if update.Security {
			security++
		}
	}
	switch {
	case len(report.Advisories) > 0:
		// Advisories become individual events (see vulnEvents).
	case report.PackageManager == "apt" && security > 0:
		findings = append(findings, VulnFinding{"vuln.security-repo", Medium, MethodRepo, fmt.Sprintf("%d 个软件包有安全更新", security),
			"这些更新来自发行版的 security 仓库。可在安全中心批量执行「安装安全更新」，完成后会自动复测。"})
	case len(report.Updates) > 0 && !report.SecurityData:
		findings = append(findings, VulnFinding{"vuln.updates", Low, MethodVersion, fmt.Sprintf("%d 个软件包有可用更新", len(report.Updates)),
			"该系统的软件源没有提供安全公告数据，无法判断其中哪些是安全修复；建议在维护窗口内评估后更新。"})
	}
	latest := strings.TrimPrefix(strings.TrimPrefix(report.LatestKernel, "kernel-core-"), "kernel-")
	if report.RebootRequired || (latest != "" && report.Kernel != "" && !strings.HasPrefix(latest, report.Kernel) && !strings.HasPrefix(report.Kernel, latest)) {
		findings = append(findings, VulnFinding{"vuln.reboot", Low, MethodConfig, "已安装的更新需要重启后生效",
			fmt.Sprintf("当前运行内核 %s，已安装的最新内核 %s。重启主机后安全修复才会生效。", report.Kernel, firstNonEmpty(latest, "（见包管理器）"))})
	}
	return findings
}

func advisorySeverity(value string) Severity {
	switch value {
	case "critical":
		return Critical
	case "important":
		return High
	case "moderate":
		return Medium
	}
	return Low
}

func vulnEvents(hostID string, report VulnReport) []Event {
	events := []Event{}
	for _, finding := range report.Findings {
		events = append(events, Event{Category: CategoryVulnerability, Rule: finding.Key, Severity: finding.Severity, HostID: hostID,
			Fingerprint: "vuln|" + hostID + "|" + finding.Key, Title: finding.Title, Detail: finding.Detail,
			Evidence: map[string]string{"method": finding.Method, "os": report.OS, "packageManager": report.PackageManager}})
	}
	// One event per severity level, listing its advisories: dozens of
	// advisories are fixed by the same "install security updates" run, so one
	// event each would only bury the rest of the list.
	type advisoryGroup struct {
		ids      []string
		packages map[string]bool
	}
	levels := map[Severity]*advisoryGroup{}
	seen := map[string]bool{}
	for _, advisory := range report.Advisories {
		level := advisorySeverity(advisory.Severity)
		group := levels[level]
		if group == nil {
			group = &advisoryGroup{packages: map[string]bool{}}
			levels[level] = group
		}
		if !seen[advisory.ID] {
			seen[advisory.ID] = true
			group.ids = append(group.ids, advisory.ID)
		}
		group.packages[rpmName(advisory.Package)] = true
	}
	labels := map[Severity]string{Critical: "严重", High: "高危", Medium: "中危", Low: "低危"}
	for _, level := range []Severity{Critical, High, Medium, Low} {
		group := levels[level]
		if group == nil {
			continue
		}
		sort.Sort(sort.Reverse(sort.StringSlice(group.ids)))
		names := make([]string, 0, len(group.packages))
		for name := range group.packages {
			names = append(names, name)
		}
		sort.Strings(names)
		events = append(events, Event{Category: CategoryVulnerability, Rule: "vuln.advisory", Severity: level, HostID: hostID,
			Fingerprint: "vuln|" + hostID + "|advisories|" + string(level),
			Title:       fmt.Sprintf("%d 条%s安全公告待修复：%s", len(group.ids), labels[level], clip(strings.Join(names, ", "), 100)),
			Detail: fmt.Sprintf("发行版安全公告与本机已安装的版本比对，%d 条%s公告适用，涉及软件包：%s。公告编号：%s。可执行「安装安全更新」一次修复，完成后自动复测，修复的公告会自动从这里消失。检测方式：安全公告与已安装版本比对，未做利用验证。",
				len(group.ids), labels[level], clip(strings.Join(names, ", "), 600), clip(strings.Join(group.ids, ", "), 800)),
			Evidence: map[string]string{"method": MethodAdvisory, "advisories": strconv.Itoa(len(group.ids)), "packages": strconv.Itoa(len(names)), "advisory": clip(strings.Join(group.ids, ", "), 300)}})
	}
	return events
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

func vulnSummary(report VulnReport) map[string]int {
	security := 0
	for _, update := range report.Updates {
		if update.Security {
			security++
		}
	}
	return map[string]int{"advisories": len(report.Advisories), "updates": len(report.Updates), "securityUpdates": security, "findings": len(report.Findings)}
}

// startJob starts a background job; bodies too large for one terminal line
// are uploaded first.
func (s *Service) startJob(ctx context.Context, hostID, jobID, body string) error {
	script, err := startJobScript(jobID, body)
	if err != nil {
		return err
	}
	if len(script) > 3800 {
		if err := s.putFile(ctx, hostID, workDir+"/"+jobID+".body", "D="+workDir+"\nJ="+jobID+"\n"+body); err != nil {
			return err
		}
		script, err = startJobScript(jobID, `. "$D/$J.body"`)
		if err != nil {
			return err
		}
	}
	output, _, err := s.run(ctx, hostID, script, 40*time.Second)
	if err != nil {
		return err
	}
	if !strings.Contains(output, "__STARTED__") {
		return fmt.Errorf("the job did not start: %s", clip(output, 200))
	}
	return nil
}
