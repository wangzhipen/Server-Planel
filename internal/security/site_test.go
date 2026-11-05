package security

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTamperInputsAreValidated(t *testing.T) {
	regex, err := excludeRegex([]string{"uploads", "*.log", "wp-content/cache"})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(regex, "\n")
	matches := func(path string) bool {
		for _, line := range lines {
			if regexp.MustCompile(line).MatchString(path) {
				return true
			}
		}
		return false
	}
	for path, want := range map[string]bool{"uploads/a.jpg": true, "wp-content/uploads/x.png": true, "logs/app.log": true, "index.php": false, "uploads.php": false, "wp-content/cache/page.html": true, "wp-content/themes/a.css": false} {
		if matches(path) != want {
			t.Fatalf("%s: got %v want %v (regex %q)", path, !want, want, regex)
		}
	}
	for _, bad := range []string{"../etc", "a;b", "$(x)", "a b"} {
		if _, err := excludeRegex([]string{bad}); err == nil {
			t.Fatalf("exclude %q accepted", bad)
		}
	}
	for root, ok := range map[string]bool{"/var/www/site": true, "/home/u/www/site": true, "/opt/app/public": true, "/www/wwwroot/a.com": true,
		"/": false, "/var": false, "/var/www": false, "/etc/nginx": false, "/usr/share/nginx/html": false, "/var/lib/server-panel/x": false, "/var/www/../etc": false, "relative": false, "/var/www/a;b": false} {
		if err := validTamperRoot(root); (err == nil) != ok {
			t.Fatalf("%s: err=%v", root, err)
		}
	}
	sh, err := exec.LookPath("sh")
	if err == nil {
		command := exec.Command(sh, "-n")
		command.Stdin = strings.NewReader(tamperHelper)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("tamper.sh: %v %s", err, output)
		}
	}
}

func TestPollTamperRecordsEventsAndAdvancesOffset(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	log := "1791974000\tshop-example-com\tM\tindex.php\trestored\n1791974001\tshop-example-com\tA\tx.php\tquarantined\n1791974002\tshop-example-com\taccepted\t/var/www/shop\tbaseline\n"
	var seenOffsets []string
	service.Runner = func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		if strings.Contains(script, "sha256sum") {
			return fwHelperSumOf(tamperHelper) + "\n", 0, nil
		}
		body := payloadNoT(script)
		if index := strings.Index(body, " events "); index >= 0 {
			offset := strings.TrimSpace(body[index+8:])
			seenOffsets = append(seenOffsets, offset)
			if offset == "0" {
				return "SIZE\t" + itoa(len(log)) + "\n" + prefixLines(log, "E\t"), 0, nil
			}
			return "SIZE\t" + itoa(len(log)) + "\n", 0, nil
		}
		return "", 1, nil
	}
	if err := service.Store.SaveTamperSite(ctx, TamperSite{HostID: "h1", Slug: "shop-example-com", Domain: "shop.example.com", Root: "/var/www/shop", Mode: "restore", Status: "active", UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := service.PollTamper(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	events, _ := service.Store.OpenEvents(ctx)
	if len(events) != 1 || events[0].Rule != "web.tamper" || events[0].Count != 2 || !strings.Contains(events[0].Detail, "index.php被修改（已自动还原）") || !strings.Contains(events[0].Title, "已自动还原") {
		t.Fatalf("events=%+v", events)
	}
	if err := service.PollTamper(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	if len(seenOffsets) != 2 || seenOffsets[1] != itoa(len(log)) {
		t.Fatalf("offsets=%v", seenOffsets)
	}
}

func TestSpeedTestFromPanelAndAdvice(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Keep the timing assertion above the Windows loopback clock resolution.
		time.Sleep(5 * time.Millisecond)
		if strings.HasSuffix(r.URL.Path, ".css") {
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(strings.Repeat("body{color:red}", 200)))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Server", "nginx/1.20.1")
		_, _ = w.Write([]byte(`<html><link href="/app.css" rel="stylesheet">` + strings.Repeat("<p>hello</p>", 300) + `</html>`))
	}))
	defer server.Close()
	service, _ := newTestService(t)
	report, err := service.SpeedTest(context.Background(), server.URL+"/", "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	panel := report.Probes[0]
	if panel.Error != "" || len(panel.Runs) != 3 || panel.Median.Status != 200 || panel.Median.TTFB <= 0 || panel.Median.Bytes < 3000 {
		t.Fatalf("panel=%+v", panel)
	}
	if report.Static == nil || !strings.HasSuffix(report.StaticURL, "/app.css") {
		t.Fatalf("static=%v", report.StaticURL)
	}
	keys := map[string]string{}
	for _, advice := range report.Advice {
		keys[advice.Key] = advice.Optimize
	}
	for key, option := range map[string]string{"gzip": "gzip", "static_cache": "static_cache", "headers": "headers", "server_tokens": "server_tokens"} {
		if keys[key] != option {
			t.Fatalf("advice %s missing: %+v", key, report.Advice)
		}
	}
	if _, err := service.SpeedTest(context.Background(), "ftp://x", "", nil, ""); err == nil {
		t.Fatal("non-http url accepted")
	}
	if _, err := service.SpeedTest(context.Background(), "http://a.example/'$(x)", "", nil, ""); err == nil {
		t.Fatal("unsafe url accepted")
	}
}

func TestHostSpeedParsingAndOptimizeScript(t *testing.T) {
	runs := parseHostSpeed("__RUN__ 200 0.004 0.010 0.055 0.120 0.130 5120 2 203.0.113.5\n__RUN__ 000 0 0 0 0 20.0 0 0 \n__ERR__ curl exit 28\n")
	if len(runs) != 3 || runs[0].Status != 200 || runs[0].TTFB != 120 || runs[0].TLS != 45 || runs[0].Protocol != "HTTP/2" || runs[1].Error == "" || runs[2].Error == "" {
		t.Fatalf("runs=%+v", runs)
	}
	if median := medianRun(runs); median.Status != 200 {
		t.Fatalf("median=%+v", median)
	}
	// curl 7.29 (CentOS 7) has no %{http_version}: the IP moves left.
	old := parseHostSpeed("__RUN__ 200 0.000 0.000 0.000 0.001 0.001 612 127.0.0.1\n__H__ HTTP/1.1 200 OK\n__H__ Server: nginx/1.20.1\n__H__ Content-Type: text/html\n__H__ X-Other: x\n")
	if len(old) != 1 || old[0].Protocol != "" || old[0].RemoteIP != "127.0.0.1" {
		t.Fatalf("old curl=%+v", old)
	}
	headers := parseHostHeaders("__H__ HTTP/1.1 200 OK\n__H__ Server: nginx/1.20.1\n__H__ Content-Type: text/html\n__H__ X-Other: x\n")
	if headers["server"] != "nginx/1.20.1" || headers["content-type"] != "text/html" || len(headers) != 2 {
		t.Fatalf("headers=%v", headers)
	}
	_, local := speedAdvice(SpeedReport{URL: "http://intranet.local/", Probes: []SpeedProbe{{Probe: "panel", Error: "dial tcp: i/o timeout"}, {Probe: "h1", Name: "web01（本机）", Median: SpeedRun{Status: 200, TTFB: 2, Bytes: 4096}, Headers: map[string]string{"content-type": "text/html", "server": "nginx/1.20.1"}}}})
	keys := map[string]bool{}
	for _, item := range local {
		keys[item.Key] = true
	}
	if !keys["unreachable"] || !keys["source"] || !keys["gzip"] || !keys["server_tokens"] || !keys["headers"] {
		t.Fatalf("local advice=%+v", local)
	}
	script, err := optimizeScript("shop-example-com", []string{"gzip", "headers", "server_tokens", "static_cache"}, false)
	if err != nil || !strings.Contains(script, "nginx -t") || !strings.Contains(script, "restore") {
		t.Fatalf("script err=%v", err)
	}
	if _, err := optimizeScript("shop-example-com", []string{"static_cache"}, true); err == nil {
		t.Fatal("static caching on a proxied site must be refused")
	}
	if _, err := optimizeScript("shop-example-com", []string{"rm -rf"}, false); err == nil {
		t.Fatal("unknown option accepted")
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		remove, _ := optimizeRemoveScript("shop-example-com")
		for name, body := range map[string]string{"optimize": script, "remove": remove, "speed": hostSpeedScript(mustURL("https://shop.example.com/"), "203.0.113.5")} {
			command := exec.Command(sh, "-n")
			command.Stdin = strings.NewReader(body)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", name, err, output)
			}
		}
	}
}

func fwHelperSumOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func itoa(n int) string { return strconv.Itoa(n) }

func prefixLines(text, prefix string) string {
	out := ""
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		out += prefix + line + "\n"
	}
	return out
}

func mustURL(raw string) *url.URL {
	parsed, _ := url.Parse(raw)
	return parsed
}
