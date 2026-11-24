package probe

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	store, err := NewStore(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return NewService(store)
}

func TestSpecValidation(t *testing.T) {
	for _, bad := range []Spec{
		{Kind: "http", Target: "ftp://x.example"},
		{Kind: "http", Target: "http://user:pw@x.example/"},
		{Kind: "http", Target: "http://x.example/'$(id)"},
		{Kind: "http", Target: "http://x.example/", Method: "TRACE"},
		{Kind: "http", Target: "http://x.example/", ExpectStatus: "ok"},
		{Kind: "tcp", Target: "x.example"},
		{Kind: "ping", Target: "x.example; reboot"},
		{Kind: "dns", Target: "1.2.3.4"},
		{Kind: "dns", Target: "x.example", RecordType: "ANY"},
		{Kind: "dns", Target: "x.example", DNSServer: "dns.example"},
		{Kind: "whois", Target: "x.example"},
	} {
		if _, err := bad.Normalize(); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	spec, err := Spec{Kind: "http", Target: "shop.example.com/health"}.Normalize()
	if err != nil || spec.Target != "http://shop.example.com/health" || spec.Method != "GET" || spec.ExpectStatus != "2xx,3xx" || spec.Timeout != 10 {
		t.Fatalf("spec=%+v err=%v", spec, err)
	}
	if spec, err := (Spec{Kind: "tcp", Target: "db.example.com:3306"}).Normalize(); err != nil || spec.Target != "db.example.com" || spec.Port != 3306 {
		t.Fatalf("tcp=%+v err=%v", spec, err)
	}
	if spec, err := (Spec{Kind: "ssl", Target: "https://shop.example.com/"}).Normalize(); err != nil || spec.Target != "shop.example.com" || spec.Port != 443 {
		t.Fatalf("ssl=%+v err=%v", spec, err)
	}
	if _, err := (Check{Spec: Spec{Kind: "trace", Target: "x.example"}}).normalize(); err == nil {
		t.Fatal("scheduled trace accepted")
	}
	check, err := Check{Spec: Spec{Kind: "ping", Target: "x.example"}, Nodes: []string{"h1", "h1", "panel"}, Interval: 10}.normalize()
	if err != nil || len(check.Nodes) != 2 || check.Interval != 60 || check.Rules.FailCount != 2 || check.Rules.Quorum != "majority" {
		t.Fatalf("check=%+v err=%v", check, err)
	}
}

func TestPanelNodeRefusesMetadataAndPrivateUnlessAllowed(t *testing.T) {
	ctx := context.Background()
	if err := checkAddress(ctx, "169.254.169.254", true); !errors.Is(err, ErrBlocked) {
		t.Fatalf("metadata: %v", err)
	}
	if err := checkAddress(ctx, "10.0.0.5", false); !errors.Is(err, ErrBlocked) {
		t.Fatalf("private: %v", err)
	}
	if err := checkAddress(ctx, "127.0.0.1", true); err != nil {
		t.Fatalf("allowed loopback: %v", err)
	}
	if err := checkAddress(ctx, "203.0.113.10", false); err != nil {
		t.Fatalf("public: %v", err)
	}
}

func TestPanelProbesAgainstRealServers(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("<html>welcome to the shop</html>"))
	}))
	defer server.Close()
	run := func(spec Spec) Result {
		spec.AllowPrivate = true
		spec, err := spec.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		return service.runPanel(ctx, spec)
	}
	// httptest listens on 127.0.0.1, which validHost accepts as an IP.
	if result := run(Spec{Kind: "http", Target: server.URL + "/", Keyword: "shop"}); !result.OK || result.Code != 200 || result.Detail["ttfbMs"] == nil {
		t.Fatalf("http ok: %+v", result)
	}
	if result := run(Spec{Kind: "http", Target: server.URL + "/", Keyword: "checkout"}); result.OK || !strings.Contains(result.Error, "关键字") {
		t.Fatalf("keyword: %+v", result)
	}
	if result := run(Spec{Kind: "http", Target: server.URL + "/missing"}); result.OK || result.Code != 404 {
		t.Fatalf("404: %+v", result)
	}
	if result := run(Spec{Kind: "http", Target: server.URL + "/missing", ExpectStatus: "404"}); !result.OK {
		t.Fatalf("expected 404: %+v", result)
	}
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	portNumber, _ := strconv.Atoi(port)
	if result := run(Spec{Kind: "tcp", Target: host, Port: portNumber}); !result.OK {
		t.Fatalf("tcp: %+v", result)
	}
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if result := run(Spec{Kind: "tcp", Target: "127.0.0.1", Port: closed}); result.OK || !strings.Contains(result.Error, "拒绝") {
		t.Fatalf("closed port: %+v", result)
	}
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer secure.Close()
	_, securePort, _ := net.SplitHostPort(strings.TrimPrefix(secure.URL, "https://"))
	securePortNumber, _ := strconv.Atoi(securePort)
	result := run(Spec{Kind: "ssl", Target: "127.0.0.1", Port: securePortNumber})
	if result.OK || result.CertDays == nil || result.Detail["issuer"] == nil {
		t.Fatalf("self-signed certificate must be reported: %+v", result)
	}
	if result := (&Service{}).runPanel(ctx, Spec{Kind: "http", Target: server.URL + "/", Method: "GET", ExpectStatus: "2xx", Timeout: 5}); result.OK || !strings.Contains(result.Error, "private") {
		t.Fatalf("loopback without allowPrivate: %+v", result)
	}
}

func TestHostOutputParsing(t *testing.T) {
	parse := func(spec Spec, output string) Result {
		spec, err := spec.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		var result Result
		parseHost(spec, output, &result)
		return result
	}
	if r := parse(Spec{Kind: "http", Target: "https://shop.example.com/", Keyword: "shop"}, "__HTTP__ 200 0.004 0.010 0.055 0.120 0.130 5120 0 203.0.113.5\n__KW__ 1\n"); !r.OK || r.Latency != 130 || r.Detail["tlsMs"] != 45.0 {
		t.Fatalf("http: %+v", r)
	}
	if r := parse(Spec{Kind: "http", Target: "https://shop.example.com/"}, "__HTTP__ 000 0 0 0 0 10.001 0 0 \n__ERR__ curl: (28) Operation timed out\n"); r.OK || !strings.Contains(r.Error, "timed out") {
		t.Fatalf("http timeout: %+v", r)
	}
	if r := parse(Spec{Kind: "ping", Target: "x.example", Count: 4}, "__PING__\n--- x.example ping statistics ---\n4 packets transmitted, 3 received, 25% packet loss, time 3004ms\nrtt min/avg/max/mdev = 10.1/12.5/15.0/1.2 ms\n"); !r.OK || r.Latency != 12.5 || r.Detail["lossPercent"] != 25 {
		t.Fatalf("ping: %+v", r)
	}
	if r := parse(Spec{Kind: "ping", Target: "x.example", Count: 4}, "__PING__\n4 packets transmitted, 0 received, 100% packet loss\n"); r.OK || !strings.Contains(r.Error, "丢包") {
		t.Fatalf("ping loss: %+v", r)
	}
	if r := parse(Spec{Kind: "tcp", Target: "x.example", Port: 22}, "__TCP__ 0 1520\n"); !r.OK || r.Latency != 1.52 {
		t.Fatalf("tcp: %+v", r)
	}
	if r := parse(Spec{Kind: "tcp", Target: "x.example", Port: 22}, "__TCP__ 124 5000000\n"); r.OK || r.Error != "连接超时" {
		t.Fatalf("tcp timeout: %+v", r)
	}
	if r := parse(Spec{Kind: "dns", Target: "shop.example.com", Expect: []string{"203.0.113.5"}}, "__DNS__ 3200 dig 0\n__ANS__ cdn.example.net.\n__ANS__ 203.0.113.5\n"); !r.OK || r.Latency != 3.2 || len(r.Detail["answers"].([]string)) != 1 {
		t.Fatalf("dns: %+v", r)
	}
	if r := parse(Spec{Kind: "dns", Target: "shop.example.com", Expect: []string{"203.0.113.5"}}, "__DNS__ 3200 dig 0\n__ANS__ 198.51.100.9\n"); r.OK || !strings.Contains(r.Error, "预期") {
		t.Fatalf("dns hijack: %+v", r)
	}
	future := time.Now().Add(40*24*time.Hour).UTC().Format("Jan _2 15:04:05 2006") + " GMT"
	if r := parse(Spec{Kind: "ssl", Target: "shop.example.com"}, "__SSL__ 80000\n__X__ subject=CN = shop.example.com\n__X__ issuer=C = US, O = Let's Encrypt, CN = R3\n__X__ notAfter="+future+"\n__V__ Verify return code: 0 (ok)\n"); !r.OK || *r.CertDays < 38 || r.Detail["issuer"] != "R3" {
		t.Fatalf("ssl: %+v", r)
	}
	if r := parse(Spec{Kind: "ssl", Target: "shop.example.com"}, "__SSL__ 80000\n__X__ notAfter="+future+"\n__V__ Verify return code: 18 (self signed certificate)\n"); r.OK || !strings.Contains(r.Error, "self signed") {
		t.Fatalf("ssl self-signed: %+v", r)
	}
	if r := parse(Spec{Kind: "trace", Target: "x.example"}, " 1?: [LOCALHOST]     pmtu 1500\n 1:  10.0.0.1      0.512ms\n 1:  10.0.0.1      0.401ms\n 2:  no reply\n 3:  203.0.113.5   12.880ms reached\n"); !r.OK || len(r.Detail["hops"].([]Hop)) != 3 {
		t.Fatalf("trace: %+v", r.Detail)
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		for _, spec := range []Spec{{Kind: "http", Target: "https://x.example/", Keyword: "it's"}, {Kind: "http", Target: "https://x.example/", Method: "HEAD"}, {Kind: "ping", Target: "x.example"}, {Kind: "tcp", Target: "x.example", Port: 22}, {Kind: "dns", Target: "x.example"}, {Kind: "dns", Target: "x.example", RecordType: "MX", DNSServer: "8.8.8.8"}, {Kind: "ssl", Target: "x.example"}, {Kind: "trace", Target: "x.example"}} {
			spec, _ = spec.Normalize()
			command := exec.Command(sh, "-n")
			command.Stdin = strings.NewReader(hostScript(spec))
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("%s script: %v %s", spec.Kind, err, output)
			}
		}
	}
}

func TestScheduledCheckStateMachine(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	service.Hosts = func(context.Context) []Node {
		return []Node{{ID: "h1", Name: "web01", Kind: "host", Online: true}, {ID: "h2", Name: "web02", Kind: "host", Online: true}, {ID: "h3", Name: "hk", Kind: "host", Online: true}}
	}
	answers := map[string]string{}
	service.Runner = func(_ context.Context, hostID, _ string, _ time.Duration) (string, int, error) {
		return answers[hostID], 0, nil
	}
	alerts := []string{}
	service.Notify = func(alert Alert) int { alerts = append(alerts, alert.Level+":"+alert.Title); return 1 }
	ok := "__TCP__ 0 20000\n"
	slow := "__TCP__ 0 900000\n"
	refused := "__TCP__ 1 3000\n"
	set := func(a, b, c string) { answers["h1"], answers["h2"], answers["h3"] = a, b, c }
	check, err := service.Save(ctx, Check{Name: "MySQL", Spec: Spec{Kind: "tcp", Target: "db.example.com", Port: 3306}, Nodes: []string{"h1", "h2", "h3"}, Enabled: true, Rules: Rules{LatencyMs: 500}})
	if err != nil {
		t.Fatal(err)
	}
	step := func(a, b, c string) Check {
		set(a, b, c)
		now = now.Add(time.Minute)
		updated, err := service.RunNow(ctx, check.ID)
		if err != nil {
			t.Fatal(err)
		}
		return updated
	}
	if c := step(ok, ok, ok); c.State != "up" || c.FailRuns != 0 {
		t.Fatalf("up: %+v", c)
	}
	// One node failing out of three is not a failed run under majority.
	if c := step(refused, ok, ok); c.State != "up" || c.FailRuns != 0 || !strings.Contains(c.LastSummary, "web01") {
		t.Fatalf("minority: %+v", c)
	}
	if c := step(refused, refused, ok); c.State != "up" || c.FailRuns != 1 {
		t.Fatalf("first failed run: %+v", c)
	}
	if c := step(refused, refused, refused); c.State != "down" || len(alerts) != 1 || !strings.HasPrefix(alerts[0], "critical:") {
		t.Fatalf("down: %+v alerts=%v", c, alerts)
	}
	if c := step(refused, refused, refused); c.State != "down" || len(alerts) != 1 {
		t.Fatalf("stays down without repeating the alert: %+v %v", c, alerts)
	}
	if c := step(ok, ok, ok); c.State != "up" || len(alerts) != 2 || !strings.HasPrefix(alerts[1], "info:拨测恢复") {
		t.Fatalf("recovered: %+v %v", c, alerts)
	}
	step(slow, slow, slow)
	if c := step(slow, slow, slow); c.State != "slow" || len(alerts) != 3 || !strings.Contains(alerts[2], "响应变慢") {
		t.Fatalf("slow: %+v %v", c, alerts)
	}
	if c := step(ok, ok, ok); c.State != "up" || len(alerts) != 4 {
		t.Fatalf("slow recovered: %+v %v", c, alerts)
	}
	incidents, _ := service.Store.Incidents(ctx, check.ID, 10)
	if len(incidents) != 2 || incidents[0].ResolvedAt == nil || incidents[1].ResolvedAt == nil {
		t.Fatalf("incidents=%+v", incidents)
	}
	// 9 runs, 3 failed runs.
	views, _ := service.List(ctx)
	if len(views) != 1 || int(views[0].Availability24h) != 66 || len(views[0].Recent) != 9 {
		t.Fatalf("view=%+v", views)
	}
	detail, err := service.Detail(ctx, check.ID, "24h")
	if err != nil || len(detail.Latest) != 3 || len(detail.Results) != 36 || len(detail.Incidents) != 2 {
		t.Fatalf("detail latest=%d results=%d incidents=%d err=%v", len(detail.Latest), len(detail.Results), len(detail.Incidents), err)
	}
	if hourly, _ := service.Detail(ctx, check.ID, "7d"); len(hourly.Hourly) != 4 {
		t.Fatalf("hourly=%+v", hourly.Hourly)
	}
	// Muted checks still record incidents but send nothing.
	muted := now.Add(time.Hour)
	check, _ = service.Store.Check(ctx, check.ID)
	check.MutedUntil = &muted
	_ = service.Store.SaveCheck(ctx, check)
	step(refused, refused, refused)
	if c := step(refused, refused, refused); c.State != "down" || len(alerts) != 4 {
		t.Fatalf("muted: %+v %v", c, alerts)
	}
	if err := service.Delete(ctx, check.ID); err != nil {
		t.Fatal(err)
	}
	if views, _ := service.List(ctx); len(views) != 0 {
		t.Fatal("not deleted")
	}
}

func TestCertificateExpiryAlert(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	service.Hosts = func(context.Context) []Node { return []Node{{ID: "h1", Name: "web01", Kind: "host"}} }
	expiry := time.Now().Add(10*24*time.Hour).UTC().Format("Jan _2 15:04:05 2006") + " GMT"
	service.Runner = func(context.Context, string, string, time.Duration) (string, int, error) {
		return "__SSL__ 50000\n__X__ notAfter=" + expiry + "\n__V__ Verify return code: 0 (ok)\n", 0, nil
	}
	alerts := []string{}
	service.Notify = func(alert Alert) int { alerts = append(alerts, alert.Title); return 1 }
	check, err := service.Save(ctx, Check{Spec: Spec{Kind: "ssl", Target: "shop.example.com"}, Nodes: []string{"h1"}, Enabled: true, Rules: Rules{CertDays: 30}})
	if err != nil {
		t.Fatal(err)
	}
	updated, _ := service.RunNow(ctx, check.ID)
	if updated.CertNotice == "" || len(alerts) != 1 || !strings.Contains(alerts[0], "证书即将到期") {
		t.Fatalf("cert: %+v %v", updated, alerts)
	}
	service.RunNow(ctx, check.ID)
	if len(alerts) != 1 {
		t.Fatalf("repeated: %v", alerts)
	}
}
