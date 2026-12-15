package security

import (
	"context"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Web intrusion detection from access logs: the host pre-filters the last
// lines of each access log with broad patterns; the panel classifies the
// requests, groups them by source address and records events. A matched
// request shows an attempt; the response status shows only how the server
// answered, not whether an attack worked.

const weblogScript = `for f in /var/log/nginx/*access*.log /var/log/nginx/*/*access*.log /var/log/httpd/*access_log /var/log/apache2/*access*.log /www/wwwlogs/*.log; do
  [ -f "$f" ] || continue
  printf '@F\t%%s\n' "$f"
  tail -n 20000 "$f" | grep -aiE "%s" | tail -n 3000 | cut -c1-600
done
echo __END__`

// The host filter is deliberately broad; classification happens below.
const weblogFilter = `union|select|sleep\(|benchmark\(|information_schema|extractvalue|updatexml|<script|%%3cscript|javascript:|onerror|onload|<svg|alert\(|\.\./|%%2e%%2e|etc/passwd|win\.ini|proc/self|/\.env|/\.git|/\.svn|wp-config|\.bak|\.sql|phpmyadmin|jndi|eval\(|base64_decode|wget|curl|/bin/sh|cmd=|exec|system\(|passthru|shell|wso|c99|r57|b374k|sqlmap|nikto|nmap|masscan|zgrab|acunetix|nuclei|dirbuster|gobuster|wpscan|nessus|openvas|xray|fscan|%%27|or%%201=1`

var weblogLine = regexp.MustCompile(`^(\S+) \S+ \S+ \[([^\]]+)\] "(\S+) (\S+)[^"]*" (\d{3}) \S+(?: "[^"]*" "([^"]*)")?`)

type webRule struct {
	category string
	field    string // uri | ua
	pattern  *regexp.Regexp
}

var webRules = []webRule{
	{"rce", "uri", regexp.MustCompile(`(?i)\$\{jndi:|eval\(|base64_decode\(|;\s*(wget|curl)\s|\|\s*(sh|bash)\b|/bin/(sh|bash)|(cmd|exec|command)=|system\(|passthru\(|shell_exec`)},
	{"webshell", "uri", regexp.MustCompile(`(?i)/(shell|wso|c99|r57|b374k|alfa|indoxploit)[a-z0-9_-]*\.(php|jsp|asp|aspx)`)},
	{"sqli", "uri", regexp.MustCompile(`(?i)union(\s|\+|/\*.*\*/)+(all(\s|\+)+)?select|select(\s|\+)+.+(\s|\+)+from(\s|\+)|sleep\(\s*\d|benchmark\(|information_schema|extractvalue\(|updatexml\(|'\s*or\s*'?\d*'?\s*=\s*'?\d|\bor\s+1\s*=\s*1`)},
	{"xss", "uri", regexp.MustCompile(`(?i)<script|javascript:|onerror\s*=|onload\s*=|<svg|alert\(`)},
	{"traversal", "uri", regexp.MustCompile(`(?i)\.\./|/etc/passwd|win\.ini|/proc/self/`)},
	{"sensitive", "uri", regexp.MustCompile(`(?i)/\.env\b|/\.git/|/\.svn/|wp-config\.php|\.(bak|sql|old|swp)(\?|$)|/phpmyadmin`)},
	{"scanner", "ua", regexp.MustCompile(`(?i)sqlmap|nikto|nmap|masscan|zgrab|acunetix|nuclei|dirbuster|gobuster|wpscan|nessus|openvas|xray|fscan`)},
}

var webCategoryNames = map[string]string{
	"rce": "命令执行", "webshell": "Webshell 访问", "sqli": "SQL 注入", "xss": "跨站脚本（XSS）",
	"traversal": "目录穿越", "sensitive": "敏感文件探测", "scanner": "扫描器",
}

type WebAttacker struct {
	IP         string         `json:"ip"`
	Log        string         `json:"log"`
	Total      int            `json:"total"`
	Categories map[string]int `json:"categories"`
	Statuses   map[string]int `json:"statuses"` // 2xx / 3xx / 4xx / 5xx
	FirstSeen  string         `json:"firstSeen"`
	LastSeen   string         `json:"lastSeen"`
	Samples    []string       `json:"samples"`
	UserAgent  string         `json:"userAgent,omitempty"`
}

type WebLogReport struct {
	Logs      []string      `json:"logs"`
	Attackers []WebAttacker `json:"attackers"`
	Requests  int           `json:"requests"`
	Note      string        `json:"note"`
}

const weblogNote = "分析每个访问日志最近 2 万行，按攻击特征匹配（日志特征匹配）。命中只说明有人尝试，响应状态码仅表示服务器如何应答，不代表攻击成功。"

func classifyWebRequest(uri, agent string) []string {
	decoded := uri
	for range 2 {
		if value, err := url.QueryUnescape(decoded); err == nil {
			decoded = value
		}
	}
	categories := []string{}
	for _, rule := range webRules {
		subject := decoded
		if rule.field == "ua" {
			subject = agent
		}
		if rule.pattern.MatchString(subject) {
			categories = append(categories, rule.category)
		}
	}
	return categories
}

func parseWebLog(output string) (WebLogReport, bool) {
	report := WebLogReport{Logs: []string{}, Attackers: []WebAttacker{}, Note: weblogNote}
	if !strings.Contains(output, "__END__") {
		return report, false
	}
	byKey := map[string]*WebAttacker{}
	logFile := ""
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if strings.HasPrefix(line, "@F\t") {
			logFile = strings.TrimPrefix(line, "@F\t")
			report.Logs = append(report.Logs, logFile)
			continue
		}
		match := weblogLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		categories := classifyWebRequest(match[4], match[6])
		if len(categories) == 0 {
			continue
		}
		report.Requests++
		key := logFile + "|" + match[1]
		attacker := byKey[key]
		if attacker == nil {
			attacker = &WebAttacker{IP: match[1], Log: logFile, Categories: map[string]int{}, Statuses: map[string]int{}, FirstSeen: match[2], Samples: []string{}}
			byKey[key] = attacker
		}
		attacker.Total++
		attacker.LastSeen = match[2]
		attacker.Statuses[match[5][:1]+"xx"]++
		for _, category := range categories {
			attacker.Categories[category]++
		}
		if len(attacker.Samples) < 3 {
			attacker.Samples = append(attacker.Samples, clip(match[3]+" "+match[4]+" → "+match[5], 200))
		}
		if match[6] != "" {
			attacker.UserAgent = clip(match[6], 160)
		}
	}
	for _, attacker := range byKey {
		report.Attackers = append(report.Attackers, *attacker)
	}
	sort.Slice(report.Attackers, func(i, j int) bool { return report.Attackers[i].Total > report.Attackers[j].Total })
	if len(report.Attackers) > 200 {
		report.Attackers = report.Attackers[:200]
	}
	return report, true
}

func webAttackSeverity(attacker WebAttacker) Severity {
	switch {
	case attacker.Categories["rce"] > 0 || attacker.Categories["webshell"] > 0:
		return High
	case attacker.Categories["sqli"] >= 20 || attacker.Categories["traversal"] >= 20:
		return High
	case attacker.Categories["sqli"] > 0 || attacker.Categories["traversal"] > 0 || attacker.Categories["xss"] > 0:
		return Medium
	case attacker.Total >= 100:
		return Medium
	}
	return Low
}

func webLogEvents(hostID string, report WebLogReport) []Event {
	events := []Event{}
	for _, attacker := range report.Attackers {
		names := []string{}
		keys := make([]string, 0, len(attacker.Categories))
		for key := range attacker.Categories {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool { return attacker.Categories[keys[i]] > attacker.Categories[keys[j]] })
		for _, key := range keys {
			names = append(names, fmt.Sprintf("%s %d", webCategoryNames[key], attacker.Categories[key]))
		}
		statuses := []string{}
		for _, code := range []string{"2xx", "3xx", "4xx", "5xx"} {
			if attacker.Statuses[code] > 0 {
				statuses = append(statuses, fmt.Sprintf("%s %d", code, attacker.Statuses[code]))
			}
		}
		events = append(events, Event{Category: CategoryIntrusion, Rule: "web.attack", Severity: webAttackSeverity(attacker), HostID: hostID, SourceIP: attacker.IP, UserAgent: attacker.UserAgent,
			Fingerprint: "web|" + hostID + "|" + attacker.IP, Title: fmt.Sprintf("Web 攻击尝试：%s（%s）", attacker.IP, strings.Join(names, "、")),
			Detail: fmt.Sprintf("来源 %s 在 %s 中有 %d 次可疑请求（%s ~ %s），服务器响应：%s。示例：%s。可在此封禁该地址或加入白名单。%s",
				attacker.IP, attacker.Log, attacker.Total, attacker.FirstSeen, attacker.LastSeen, strings.Join(statuses, "，"), strings.Join(attacker.Samples, "；"), weblogNote),
			Evidence: map[string]string{"method": "log", "log": attacker.Log, "requests": strconv.Itoa(attacker.Total)}})
	}
	return events
}

// ScanWebLogs analyses the host's web access logs.
func (s *Service) ScanWebLogs(ctx context.Context, hostID string) (WebLogReport, error) {
	output, err := s.runScript(cmdledger.WithRoutine(ctx, true), hostID, "weblog", weblogScriptText(), 90*time.Second)
	if err != nil {
		return WebLogReport{}, err
	}
	report, ok := parseWebLog(output)
	if !ok {
		return WebLogReport{}, fmt.Errorf("the log scan returned nothing: %s", clip(strings.TrimSpace(output), 200))
	}
	_ = s.Store.SaveReport(ctx, hostID, "weblog", report, s.now())
	s.recordAll(ctx, webLogEvents(hostID, report), "web|"+hostID+"|")
	return report, nil
}

func (s *Service) scanSiteLogs(ctx context.Context, hostID string) (string, error) {
	report, err := s.ScanWebLogs(ctx, hostID)
	if err != nil {
		return "", err
	}
	if len(report.Logs) == 0 {
		return "skip:主机上没有找到网站访问日志", nil
	}
	return fmt.Sprintf("%d 个日志 · 可疑请求 %d 次 · 来源 %d 个", len(report.Logs), report.Requests, len(report.Attackers)), nil
}

func weblogScriptText() string { return fmt.Sprintf(weblogScript, weblogFilter) }
