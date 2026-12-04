package sitessl

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The site's request filters (guard.go) grew three things:
//   - observe mode: a filter only records what it would have stopped, so a
//     rule can be tried on a live site before it blocks anyone;
//   - a request rate limit per client IP (CC attacks), answered with 429;
//   - a block log of every request a filter hit, read back as a report.
//
// The filters mark a request with $sp_waf; one access_log line in combined
// format, written only when $sp_waf is set, is the block log. Which rule hit
// is worked out again here from the logged request, so the log needs no
// log_format of its own. The rate limit's zone lives in http context, in
// its own file in conf.d, written and removed with waf.conf.

// WafMode: "" blocks, "observe" only records.
const WafObserve = "observe"

// CCLimit caps requests per client IP.
type CCLimit struct {
	// Rate is the requests per second one IP may keep up.
	Rate int `json:"rate"`
	// Burst is how many requests over the rate are let through at once
	// before the rest get 429.
	Burst int `json:"burst"`
}

const (
	wafLogRoot  = "/var/log/nginx/server-panel-waf"
	ccZoneRoot  = "/etc/nginx/conf.d/0-server-panel-waf-"
	maxCCRate   = 1000
	maxCCBurst  = 1000
	reportLines = 5000
)

func wafLogFile(slug string) string { return wafLogRoot + "/" + slug + ".log" }
func ccZoneFile(slug string) string { return ccZoneRoot + slug + ".conf" }
func ccZoneName(slug string) string { return "sp_cc_" + slug }

func normalizeWafMode(mode string) (string, error) {
	switch strings.TrimSpace(mode) {
	case "", "block":
		return "", nil
	case WafObserve:
		return WafObserve, nil
	}
	return "", invalid("防护模式只能是拦截或观察")
}

func normalizeCC(value *CCLimit) (*CCLimit, error) {
	if value == nil || value.Rate == 0 {
		return nil, nil
	}
	if value.Rate < 1 || value.Rate > maxCCRate {
		return nil, invalid("每个 IP 每秒请求数需在 1–%d 之间", maxCCRate)
	}
	if value.Burst < 0 || value.Burst > maxCCBurst {
		return nil, invalid("突发请求数需在 0–%d 之间", maxCCBurst)
	}
	return &CCLimit{Rate: value.Rate, Burst: value.Burst}, nil
}

// wafMark is the first line of waf.conf. The rules alone are still written
// as the plain list older panels wrote, so a downgrade reads them back.
type wafMark struct {
	Rules []string `json:"rules"`
	Mode  string   `json:"mode,omitempty"`
	CC    *CCLimit `json:"cc,omitempty"`
}

func parseWafMark(data string, settings *Settings) {
	var rules []string
	if json.Unmarshal([]byte(data), &rules) == nil {
		settings.Waf, _ = normalizeWaf(rules)
		return
	}
	var mark wafMark
	if json.Unmarshal([]byte(data), &mark) != nil {
		return
	}
	settings.Waf, _ = normalizeWaf(mark.Rules)
	settings.WafMode, _ = normalizeWafMode(mark.Mode)
	settings.CC, _ = normalizeCC(mark.CC)
}

// The tests of each rule. They mark the request; the block itself comes after
// all of them, so observe mode changes only that last part.
var wafTests = map[string]string{
	"sqli":      `if ($query_string ~* "(union(\s|%20|\+|/\*.*\*/)+(all(\s|%20|\+)+)?select|select.+from.+information_schema|(sleep|benchmark|pg_sleep)(\s|%20)*\(|load_file\(|into(\s|%20|\+)+(out|dump)file|'(\s|%20)*or(\s|%20)*'?1'?(\s|%20)*=(\s|%20)*'?1)") { set $sp_waf sqli; }`,
	"xss":       `if ($query_string ~* "((<|%3c)(\s|%20)*(script|iframe|object|embed|svg)|javascript(:|%3a)|on(error|load|mouseover)(\s|%20)*(=|%3d))") { set $sp_waf xss; }`,
	"traversal": `if ($request_uri ~* "(\.\./|\.\.%2f|%2e%2e/|/etc/passwd|/proc/self/)") { set $sp_waf traversal; }` + "\n" + `if ($uri ~* "(/\.(git|svn|hg|env|htpasswd|DS_Store)(/|$)|\.(bak|old|orig|swp|sql|sql\.gz|tar\.gz)$)") { set $sp_waf traversal; }`,
	"scanners":  `if ($http_user_agent ~* "(sqlmap|nikto|nmap|masscan|zgrab|acunetix|nessus|dirbuster|gobuster|wpscan|nuclei|havij|fimap)") { set $sp_waf scanners; }`,
	"methods":   `if ($request_method !~ ^(GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS)$) { set $sp_waf methods; }`,
}

// The same tests in Go, to name the rule of a logged request.
var wafMatchers = []struct {
	rule  string
	query *regexp.Regexp
	path  *regexp.Regexp
	agent *regexp.Regexp
}{
	{rule: "sqli", query: regexp.MustCompile(`(?i)(union(\s|%20|\+|/\*.*\*/)+(all(\s|%20|\+)+)?select|select.+from.+information_schema|(sleep|benchmark|pg_sleep)(\s|%20)*\(|load_file\(|into(\s|%20|\+)+(out|dump)file|'(\s|%20)*or(\s|%20)*'?1'?(\s|%20)*=(\s|%20)*'?1)`)},
	{rule: "xss", query: regexp.MustCompile(`(?i)((<|%3c)(\s|%20)*(script|iframe|object|embed|svg)|javascript(:|%3a)|on(error|load|mouseover)(\s|%20)*(=|%3d))`)},
	{rule: "traversal", path: regexp.MustCompile(`(?i)(\.\./|\.\.%2f|%2e%2e/|/etc/passwd|/proc/self/|/\.(git|svn|hg|env|htpasswd|DS_Store)(/|$|\?)|\.(bak|old|orig|swp|sql|sql\.gz|tar\.gz)($|\?))`)},
	{rule: "scanners", agent: regexp.MustCompile(`(?i)(sqlmap|nikto|nmap|masscan|zgrab|acunetix|nessus|dirbuster|gobuster|wpscan|nuclei|havij|fimap)`)},
}

var commonMethods = map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "OPTIONS": true}

func classifyRequest(method, target, agent string) string {
	query := ""
	if _, after, ok := strings.Cut(target, "?"); ok {
		query = after
	}
	for _, matcher := range wafMatchers {
		switch {
		case matcher.query != nil && matcher.query.MatchString(query),
			matcher.path != nil && matcher.path.MatchString(target),
			matcher.agent != nil && matcher.agent.MatchString(agent):
			return matcher.rule
		}
	}
	if method != "" && !commonMethods[method] {
		return "methods"
	}
	return "other"
}

func renderWafFile(slug string, rules []string, mode string, cc *CCLimit) string {
	if len(rules) == 0 && cc == nil {
		return ""
	}
	var b strings.Builder
	if mode == "" && cc == nil {
		b.WriteString(markLine(rules))
	} else {
		b.WriteString(markLine(wafMark{Rules: rules, Mode: mode, CC: cc}))
	}
	if len(rules) > 0 {
		b.WriteString("set $sp_waf \"\";\n")
		for _, rule := range rules {
			b.WriteString(wafTests[rule] + "\n")
		}
		if mode != WafObserve {
			b.WriteString("if ($sp_waf = methods) { return 405; }\nif ($sp_waf) { return 403; }\n")
		}
		// Removed by the write script when the site has no access log of its
		// own: a first access_log here would stop it inheriting nginx's.
		b.WriteString("access_log " + wafLogFile(slug) + " combined if=$sp_waf;\n")
	}
	if cc != nil {
		fmt.Fprintf(&b, "limit_req zone=%s burst=%d nodelay;\nlimit_req_status 429;\nlimit_req_log_level warn;\n", ccZoneName(slug), cc.Burst)
		if mode == WafObserve {
			b.WriteString("limit_req_dry_run on;\n")
		}
	}
	return b.String()
}

// wafScript writes the rate limit's zone, keeps the block log's folder and
// drops the block log line from a site that logs nowhere of its own. It runs
// after waf.conf is written, before nginx -t; restore() puts the zone back.
func wafScript(slug string, cc *CCLimit) string {
	zone := "rm -f \"$Z\"\n"
	if cc != nil {
		zone = fmt.Sprintf("printf '%%s\\n' %s > \"$Z\"\n", shellQuote(fmt.Sprintf("limit_req_zone $binary_remote_addr zone=%s:10m rate=%dr/s;", ccZoneName(slug), cc.Rate)))
	}
	return zone + fmt.Sprintf(`if [ -f "$D/waf.conf" ]; then mkdir -p %[1]s && chmod 755 %[1]s
  grep -q '^[[:space:]]*access_log[[:space:]]' "$C" || sed -i '\#%[1]s/#d' "$D/waf.conf"
fi
`, wafLogRoot)
}

// WafEntry is one request a filter or the rate limit hit.
type WafEntry struct {
	Time    string `json:"time"`
	IP      string `json:"ip"`
	Rule    string `json:"rule"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Status  int    `json:"status"`
	Blocked bool   `json:"blocked"`
}

// WafCount is one row of a ranking.
type WafCount struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// WafReport sums up the recent block log of one site.
type WafReport struct {
	Rules   []string       `json:"rules"`
	Mode    string         `json:"mode"`
	CC      *CCLimit       `json:"cc,omitempty"`
	Total   int            `json:"total"`
	Blocked int            `json:"blocked"`
	ByRule  map[string]int `json:"byRule"`
	ByDay   []WafCount     `json:"byDay"`
	TopIPs  []WafCount     `json:"topIps"`
	TopPath []WafCount     `json:"topPaths"`
	Recent  []WafEntry     `json:"recent"`
	// NoLog: filters are on but the site has no access log of its own, so
	// there is no block log.
	NoLog bool `json:"noLog,omitempty"`
}

func wafReportScript(slug string) string {
	return fmt.Sprintf(`C=%[1]s; [ -f "$C" ] || C="$C.disabled"
[ -f "$C" ] || { echo "__FAILED__ site not found"; exit 1; }
grep -q '^[[:space:]]*access_log[[:space:]]' "$C" || echo nolog
L=%[2]s; [ -f "$L" ] && tail -n %[3]d "$L" | sed 's/^/w /'
E=$(grep -m 1 -o 'error_log[[:space:]]\+[^ ;]*' "$C" | awk '{print $2}')
[ -n "$E" ] && [ -f "$E" ] && grep -a 'limiting requests' "$E" | grep -a 'zone "%[4]s"' | tail -n %[3]d | sed 's/^/c /'
true`, siteFile(slug), wafLogFile(slug), reportLines, ccZoneName(slug))
}

// combined: ip - user [time] "request" status bytes "referer" "agent"
var combinedLine = regexp.MustCompile(`^(\S+) \S+ \S+ \[([^\]]+)\] "([^"]*)" (\d{3}) \S+ "(?:[^"\\]|\\.)*" "((?:[^"\\]|\\.)*)"`)

// 2026/12/04 10:00:00 [warn] 1#1: *2 limiting requests, dry run, excess: 1.5 by zone "z", client: 1.2.3.4, server: x, request: "GET / HTTP/1.1"
var limitLine = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}) .*limiting requests(, dry run)?.*client: ([^,]+),.*?request: "([^"]*)"`)

func parseWafReport(output string, settings Settings, now time.Time) WafReport {
	report := WafReport{Rules: nonNil(settings.Waf), Mode: settings.WafMode, CC: settings.CC, ByRule: map[string]int{}, ByDay: []WafCount{}, TopIPs: []WafCount{}, TopPath: []WafCount{}, Recent: []WafEntry{}}
	if report.Mode == "" {
		report.Mode = "block"
	}
	ips, paths, days := map[string]int{}, map[string]int{}, map[string]int{}
	var entries []struct {
		at    time.Time
		entry WafEntry
	}
	add := func(at time.Time, entry WafEntry) {
		report.Total++
		if entry.Blocked {
			report.Blocked++
		}
		report.ByRule[entry.Rule]++
		ips[entry.IP]++
		path, _, _ := strings.Cut(entry.Path, "?")
		paths[path]++
		if !at.IsZero() {
			days[at.Format("2006-01-02")]++
		}
		entries = append(entries, struct {
			at    time.Time
			entry WafEntry
		}{at, entry})
	}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		switch {
		case line == "nolog":
			report.NoLog = len(settings.Waf) > 0
		case strings.HasPrefix(line, "w "):
			match := combinedLine.FindStringSubmatch(line[2:])
			if match == nil {
				continue
			}
			at, _ := time.Parse("02/Jan/2006:15:04:05 -0700", match[2])
			method, target := splitRequest(match[3])
			status, _ := strconv.Atoi(match[4])
			add(at, WafEntry{Time: formatTime(at, match[2]), IP: match[1], Rule: classifyRequest(method, target, match[5]), Method: method, Path: cut(target, 300), Status: status, Blocked: status == 403 || status == 405})
		case strings.HasPrefix(line, "c "):
			match := limitLine.FindStringSubmatch(line[2:])
			if match == nil {
				continue
			}
			at, _ := time.ParseInLocation("2006/01/02 15:04:05", match[1], now.Location())
			method, target := splitRequest(match[4])
			status := 429
			if match[2] != "" {
				status = 0
			}
			add(at, WafEntry{Time: formatTime(at, match[1]), IP: strings.TrimSpace(match[3]), Rule: "cc", Method: method, Path: cut(target, 300), Status: status, Blocked: match[2] == ""})
		}
	}
	report.TopIPs = ranking(ips, 10)
	report.TopPath = ranking(paths, 10)
	for day := 6; day >= 0; day-- {
		key := now.AddDate(0, 0, -day).Format("2006-01-02")
		report.ByDay = append(report.ByDay, WafCount{Key: key, Count: days[key]})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].at.After(entries[j].at) })
	for i := 0; i < len(entries) && i < 50; i++ {
		report.Recent = append(report.Recent, entries[i].entry)
	}
	return report
}

func splitRequest(request string) (string, string) {
	fields := strings.Fields(request)
	switch len(fields) {
	case 0:
		return "", ""
	case 1:
		return "", fields[0]
	}
	return fields[0], fields[1]
}

func formatTime(at time.Time, raw string) string {
	if at.IsZero() {
		return raw
	}
	return at.UTC().Format(time.RFC3339)
}

func cut(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.ToValidUTF8(value[:limit], "")
}

func ranking(counts map[string]int, limit int) []WafCount {
	out := make([]WafCount, 0, len(counts))
	for key, count := range counts {
		out = append(out, WafCount{Key: key, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// SiteWafReport reads the site's block log and rate limit rejections.
func (s *Service) SiteWafReport(ctx context.Context, hostID, domain string) (WafReport, error) {
	if err := s.ready(); err != nil {
		return WafReport{}, err
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return WafReport{}, err
	}
	settings, err := s.SiteSettings(ctx, hostID, domain)
	if err != nil {
		return WafReport{}, err
	}
	output, err := s.run(ctx, hostID, wafReportScript(slugOf(domain)), 60*time.Second)
	if err != nil {
		return WafReport{}, err
	}
	return parseWafReport(output, settings, time.Now()), nil
}
