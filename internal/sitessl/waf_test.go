package sitessl

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWafObserveModeAndRateLimit(t *testing.T) {
	cc, err := normalizeCC(&CCLimit{Rate: 20, Burst: 40})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []*CCLimit{{Rate: -1}, {Rate: maxCCRate + 1}, {Rate: 5, Burst: -1}, {Rate: 5, Burst: maxCCBurst + 1}} {
		if _, err := normalizeCC(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if value, err := normalizeCC(&CCLimit{}); value != nil || err != nil {
		t.Fatalf("rate 0 means off: %+v %v", value, err)
	}
	if _, err := normalizeWafMode("panic"); !errors.Is(err, ErrInvalid) {
		t.Fatal("unknown mode accepted")
	}

	observe := renderWafFile("example-com", []string{"sqli", "traversal"}, WafObserve, cc)
	for _, want := range []string{`set $sp_waf "";`, "set $sp_waf sqli;", "set $sp_waf traversal;", "access_log " + wafLogRoot + "/example-com.log combined if=$sp_waf;", "limit_req zone=sp_cc_example-com burst=40 nodelay;", "limit_req_status 429;", "limit_req_dry_run on;"} {
		if !strings.Contains(observe, want) {
			t.Fatalf("observe file lacks %q:\n%s", want, observe)
		}
	}
	if strings.Contains(observe, "return 40") {
		t.Fatalf("observe mode blocks:\n%s", observe)
	}
	block := renderWafFile("example-com", []string{"sqli"}, "", cc)
	if !strings.Contains(block, "if ($sp_waf) { return 403; }") || strings.Contains(block, "dry_run") {
		t.Fatalf("block file:\n%s", block)
	}
	// Plain rules keep the list older panels read back.
	if plain := renderWafFile("example-com", []string{"sqli"}, "", nil); !strings.HasPrefix(plain, settingsMark+`["sqli"]`) {
		t.Fatalf("plain mark: %s", plain)
	}
	if only := renderWafFile("example-com", nil, "", cc); strings.Contains(only, "sp_waf") || !strings.Contains(only, "limit_req zone=") {
		t.Fatalf("rate limit alone:\n%s", only)
	}

	parsed := parseSettings("file waf " + strings.SplitN(observe, "\n", 2)[0])
	if strings.Join(parsed.Waf, ",") != "sqli,traversal" || parsed.WafMode != WafObserve || parsed.CC == nil || parsed.CC.Rate != 20 || parsed.CC.Burst != 40 {
		t.Fatalf("parsed %+v", parsed)
	}

	settings := Settings{Waf: []string{"sqli", "xss", "traversal", "scanners", "methods"}, WafMode: WafObserve, CC: cc}
	script := settingsWriteScript("example-com", renderSettings("example-com", settings), nil, nil, nil, "", cc)
	if !strings.Contains(script, "limit_req_zone $binary_remote_addr zone=sp_cc_example-com:10m rate=20r/s;") || !strings.Contains(script, `Z=`+ccZoneFile("example-com")) || !strings.Contains(script, `"$T/zone.bak" "$Z"`) {
		t.Fatalf("write script misses the zone:\n%s", script)
	}
	if len(asRoot(script)) > maxSettingsScript {
		t.Fatalf("every filter and the rate limit make a %d byte script, over %d", len(asRoot(script)), maxSettingsScript)
	}
}

// The script's own part runs for real: the block log line stays only for a
// site with its own access log, and the zone file follows the rate limit.
func TestWafScriptKeepsSitesWithoutTheirOwnLog(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	run := func(site string, cc *CCLimit) (string, bool) {
		t.Helper()
		siteFile, zone := filepath.Join(dir, "site.conf"), filepath.Join(dir, "zone.conf")
		_ = os.WriteFile(siteFile, []byte(site), 0o600)
		logs := filepath.ToSlash(filepath.Join(dir, "logs"))
		_ = os.WriteFile(filepath.Join(dir, "waf.conf"), []byte(strings.ReplaceAll(renderWafFile("example-com", []string{"sqli"}, "", cc), wafLogRoot, logs)), 0o600)
		script := strings.ReplaceAll(wafScript("example-com", cc), wafLogRoot, logs)
		full := "set -e\nC=" + shellQuote(siteFile) + "; D=" + shellQuote(dir) + "; Z=" + shellQuote(zone) + "\n" + script
		file := filepath.Join(dir, "run.sh")
		_ = os.WriteFile(file, []byte(full), 0o600)
		if out, err := exec.Command(shell, file).CombinedOutput(); err != nil {
			t.Fatalf("script: %v %s", err, out)
		}
		data, _ := os.ReadFile(filepath.Join(dir, "waf.conf"))
		_, zoneErr := os.Stat(zone)
		return string(data), zoneErr == nil
	}
	own, zone := run("server {\n    server_name example.com;\n    access_log /var/log/nginx/example-com.access.log;\n}\n", &CCLimit{Rate: 5})
	if !strings.Contains(own, "access_log ") || !zone {
		t.Fatalf("site with its own log: zone %v\n%s", zone, own)
	}
	inherited, zone := run("server {\n    server_name example.com;\n}\n", nil)
	if strings.Contains(inherited, "access_log ") || zone {
		t.Fatalf("site logging through nginx's own log: zone %v\n%s", zone, inherited)
	}
	if !strings.Contains(inherited, "return 403") {
		t.Fatalf("the filters went with the log line:\n%s", inherited)
	}
}

func TestWafReportNamesTheRules(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	output := strings.Join([]string{
		`w 1.2.3.4 - - [04/Dec/2026:10:00:00 +0000] "GET /search?q=1%20union%20select%20password HTTP/1.1" 403 153 "-" "curl/8.0"`,
		`w 1.2.3.4 - - [04/Dec/2026:10:01:00 +0000] "GET /.env HTTP/1.1" 403 153 "-" "Mozilla/5.0"`,
		`w 5.6.7.8 - - [03/Dec/2026:09:00:00 +0000] "GET / HTTP/1.1" 403 153 "-" "sqlmap/1.7"`,
		`w 5.6.7.8 - - [03/Dec/2026:09:00:01 +0000] "TRACE / HTTP/1.1" 405 0 "-" "Mozilla/5.0"`,
		`w 9.9.9.9 - - [04/Dec/2026:11:00:00 +0000] "GET /?x=%3Cscript%3E HTTP/1.1" 200 512 "-" "Mozilla/5.0"`,
		`c 2026/12/04 11:30:00 [warn] 12#12: *88 limiting requests, excess: 40.120 by zone "sp_cc_example-com", client: 7.7.7.7, server: example.com, request: "GET /login HTTP/1.1", host: "example.com"`,
		`c 2026/12/04 11:31:00 [warn] 12#12: *89 limiting requests, dry run, excess: 41.000 by zone "sp_cc_example-com", client: 7.7.7.7, server: example.com, request: "GET /login HTTP/1.1", host: "example.com"`,
		`w garbage`,
	}, "\n")
	report := parseWafReport(output, Settings{Waf: []string{"sqli", "xss", "traversal", "scanners", "methods"}}, now)
	if report.Total != 7 || report.Blocked != 5 {
		t.Fatalf("total %d blocked %d", report.Total, report.Blocked)
	}
	want := map[string]int{"sqli": 1, "traversal": 1, "scanners": 1, "methods": 1, "xss": 1, "cc": 2}
	for rule, count := range want {
		if report.ByRule[rule] != count {
			t.Fatalf("by rule %v", report.ByRule)
		}
	}
	if report.TopIPs[0].Key != "1.2.3.4" && report.TopIPs[0].Key != "5.6.7.8" && report.TopIPs[0].Key != "7.7.7.7" {
		t.Fatalf("top IPs %v", report.TopIPs)
	}
	if len(report.ByDay) != 7 || report.ByDay[6].Key != "2026-12-04" || report.ByDay[6].Count != 5 || report.ByDay[5].Count != 2 {
		t.Fatalf("by day %v", report.ByDay)
	}
	if report.Recent[0].Rule != "cc" || report.Recent[0].Blocked || report.Recent[len(report.Recent)-1].Rule != "scanners" {
		t.Fatalf("recent %+v", report.Recent)
	}
	if report.Mode != "block" || report.NoLog {
		t.Fatalf("mode %q nolog %v", report.Mode, report.NoLog)
	}
	if parseWafReport("nolog", Settings{Waf: []string{"sqli"}}, now).NoLog != true {
		t.Fatal("a site without its own log must say so")
	}
}
