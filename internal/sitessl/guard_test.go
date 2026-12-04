package sitessl

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWafRulesKeepTheirOrder(t *testing.T) {
	rules, err := normalizeWaf([]string{"methods", "sqli", "sqli", ""})
	if err != nil || strings.Join(rules, ",") != "sqli,methods" {
		t.Fatalf("rules %v, %v", rules, err)
	}
	if _, err := normalizeWaf([]string{"everything"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown rule: %v", err)
	}
	text := renderWafFile("example-com", rules, "", nil)
	if !strings.HasPrefix(text, settingsMark+`["sqli","methods"]`) || !strings.Contains(text, "return 403") || !strings.Contains(text, "return 405") {
		t.Fatalf("waf file:\n%s", text)
	}
	if renderWafFile("example-com", nil, "", nil) != "" {
		t.Fatal("no rules must remove the file")
	}
	if parsed := parseSettings("file waf " + strings.SplitN(text, "\n", 2)[0]); strings.Join(parsed.Waf, ",") != "sqli,methods" {
		t.Fatalf("parsed %v", parsed.Waf)
	}
}

func TestUpstreamInput(t *testing.T) {
	value, err := normalizeUpstream(&Upstream{Method: "least_conn", Servers: []UpstreamServer{{Address: "http://10.0.0.2:8080/", Weight: 3}, {Address: "10.0.0.2:8080"}, {Address: "app.internal:9000", Backup: true}}})
	if err != nil || len(value.Servers) != 2 || value.Servers[0].Address != "10.0.0.2:8080" || value.Servers[0].Weight != 3 || !value.Servers[1].Backup {
		t.Fatalf("value %+v, %v", value, err)
	}
	for _, bad := range []*Upstream{
		{Method: "random", Servers: []UpstreamServer{{Address: "10.0.0.1:80"}}},
		{Servers: []UpstreamServer{{Address: "10.0.0.1"}}},
		{Servers: []UpstreamServer{{Address: "10.0.0.1:99999"}}},
		{Servers: []UpstreamServer{{Address: "bad host:80"}}},
		{Servers: []UpstreamServer{{Address: "10.0.0.1:80", Backup: true}}},
		{Method: "ip_hash", Servers: []UpstreamServer{{Address: "10.0.0.1:80"}, {Address: "10.0.0.2:80", Backup: true}}},
	} {
		if _, err := normalizeUpstream(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted %+v: %v", bad, err)
		}
	}
	if value, err := normalizeUpstream(&Upstream{}); value != nil || err != nil {
		t.Fatalf("empty = %+v, %v", value, err)
	}
}

// The rewrite runs for real on a copy of a site file: on, changed, and off.
func TestUpstreamRewritesTheSiteFile(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	if _, err := exec.LookPath("sed"); err != nil {
		t.Skip("no sed")
	}
	dir := t.TempDir()
	site := filepath.Join(dir, "site.conf")
	original := "server {\n    listen 80;\n    server_name example.com;\n    location / { proxy_pass http://127.0.0.1:3000; proxy_set_header Host $host; }\n}\n"
	if err := os.WriteFile(site, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(value *Upstream) string {
		t.Helper()
		script := "set -e\nC=" + shellQuote(filepath.ToSlash(site)) + "; T=" + shellQuote(filepath.ToSlash(dir)) + "; D=$T\nrestore() { :; }\n" + upstreamScript("example-com", value)
		file := filepath.Join(dir, "run.sh")
		_ = os.WriteFile(file, []byte(script), 0o600)
		if out, err := exec.Command(shell, file).CombinedOutput(); err != nil {
			t.Fatalf("script: %v %s", err, out)
		}
		data, _ := os.ReadFile(site)
		return string(data)
	}
	on, _ := normalizeUpstream(&Upstream{Method: "least_conn", Servers: []UpstreamServer{{Address: "10.0.0.2:3000", Weight: 2}, {Address: "10.0.0.3:3000"}}})
	text := run(on)
	if !strings.Contains(text, "upstream sp_up_example_com {\n    least_conn;\n    server 10.0.0.2:3000 weight=2 max_fails=3 fail_timeout=30s;") ||
		!strings.Contains(text, "proxy_pass http://sp_up_example_com;") || strings.Count(text, upstreamBegin) != 1 {
		t.Fatalf("balanced:\n%s", text)
	}
	parsed := parseSettings(strings.Split(text, "\n")[1])
	if parsed.Upstream == nil || parsed.Upstream.Original != "http://127.0.0.1:3000" || len(parsed.Upstream.Servers) != 2 {
		t.Fatalf("parsed %+v", parsed.Upstream)
	}
	// Saving again replaces the block and keeps the original backend.
	again, _ := normalizeUpstream(&Upstream{Servers: []UpstreamServer{{Address: "10.0.0.4:3000"}}})
	text = run(again)
	if strings.Count(text, upstreamBegin) != 1 || strings.Contains(text, "10.0.0.2") || !strings.Contains(text, `"original":"http://127.0.0.1:3000"`) {
		t.Fatalf("replaced:\n%s", text)
	}
	if text = run(nil); text != original {
		t.Fatalf("switched off:\n%s", text)
	}
}
