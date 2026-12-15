package probe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestTracerouteAndICMPParsing(t *testing.T) {
	hops := parseTraceroute("traceroute to x (203.0.113.5), 30 hops max\n 1  10.0.0.1  0.512 ms  0.401 ms  0.600 ms\n 2  * * *\n 3  198.51.100.1  9.1 ms 198.51.100.2  9.5 ms *\n 4  203.0.113.5  12.880 ms  12.1 ms  12.5 ms\n")
	if len(hops) != 4 || hops[0].Received != 3 || hops[0].Loss != 0 || hops[0].MinMs != 0.401 {
		t.Fatalf("hops=%+v", hops)
	}
	if hops[1].Address != "*" || hops[1].Loss != 100 || hops[2].Address != "198.51.100.1" || hops[2].Received != 2 || hops[2].Loss != 34 {
		t.Fatalf("lossy hops=%+v %+v", hops[1], hops[2])
	}
	// An ICMP error quotes the original IPv4 header and the echo's first 8 bytes.
	quoted := make([]byte, 28)
	quoted[0] = 0x45
	quoted[20] = 8
	quoted[24], quoted[25] = 0x12, 0x34
	quoted[26], quoted[27] = 0x00, 0x31
	if seq, ok := innerEcho(quoted, 0x1234); !ok || seq == 0 || seq != 0x31 {
		t.Fatalf("seq=%d ok=%v", seq, ok)
	}
	if _, ok := innerEcho(quoted, 0x9999); ok {
		t.Fatal("matched another process's echo")
	}
}

func TestHostNativeAndSkippedOutput(t *testing.T) {
	spec, _ := Spec{Kind: "dns", Target: "shop.example.com", RecordType: "MX"}.Normalize()
	script := hostScript(spec)
	encoded := script[strings.Index(script, "probe-run '")+len("probe-run '"):]
	encoded = encoded[:strings.Index(encoded, "'")]
	data, _ := base64.StdEncoding.DecodeString(encoded)
	var decoded Spec
	if json.Unmarshal(data, &decoded) != nil || decoded.RecordType != "MX" || decoded.Target != "shop.example.com" {
		t.Fatalf("native spec=%s", data)
	}
	native, _ := json.Marshal(Result{OK: true, Latency: 3.5, Detail: map[string]any{"answers": []string{"10 mx.example.com"}}})
	result := Result{Node: "h1", NodeName: "web01"}
	parseHost(spec, "__AGENTJSON__ "+string(native)+"\n", &result)
	if !result.OK || result.Node != "h1" || result.NodeName != "web01" || result.Latency != 3.5 {
		t.Fatalf("native=%+v", result)
	}
	result = Result{}
	parseHost(spec, "__SKIP__ 该主机没有 dig\n", &result)
	if result.OK || !result.Skipped || !strings.Contains(result.Error, "dig") {
		t.Fatalf("skip=%+v", result)
	}
	for _, kind := range []string{"pollution", "ping", "trace"} {
		spec, _ := Spec{Kind: kind, Target: "x.example"}.Normalize()
		if !strings.Contains(hostScript(spec), AgentBinary+"\n") {
			t.Fatalf("%s script does not try the Agent", kind)
		}
	}
}

func TestPublicNodeResults(t *testing.T) {
	probe := gpProbe{Country: "CN", City: "Shanghai", Network: "China Unicom Shanghai network"}
	raw := func(value string) gpResult { return gpResult{Probe: probe, Result: json.RawMessage(value)} }
	ping, _ := Spec{Kind: "ping", Target: "x.example"}.Normalize()
	if r := publicResult(ping, raw(`{"status":"finished","resolvedAddress":"203.0.113.5","stats":{"min":10,"avg":12,"max":15,"total":4,"rcv":4,"loss":0}}`)); !r.OK || r.Latency != 12 || r.NodeName != "上海 · 联通" {
		t.Fatalf("ping=%+v", r)
	}
	tcp, _ := Spec{Kind: "tcp", Target: "x.example", Port: 443}.Normalize()
	if r := publicResult(tcp, raw(`{"status":"finished","stats":{"total":3,"rcv":0}}`)); r.OK || !strings.Contains(r.Error, "无法连接") {
		t.Fatalf("tcp=%+v", r)
	}
	web, _ := Spec{Kind: "http", Target: "https://x.example/", Keyword: "shop"}.Normalize()
	expires := time.Now().Add(50 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if r := publicResult(web, raw(`{"status":"finished","statusCode":200,"rawBody":"<html>shop</html>","timings":{"total":120,"dns":5,"tcp":20,"tls":30,"firstByte":90},"tls":{"authorized":true,"expiresAt":"`+expires+`","subject":{"CN":"x.example"},"issuer":{"CN":"R3"}}}`)); !r.OK || r.Code != 200 || r.CertDays == nil || *r.CertDays < 48 {
		t.Fatalf("http=%+v", r)
	}
	ssl, _ := Spec{Kind: "ssl", Target: "x.example"}.Normalize()
	if r := publicResult(ssl, raw(`{"status":"finished","tls":{"authorized":false,"error":"CERT_HAS_EXPIRED","expiresAt":"2020-01-01T00:00:00Z"}}`)); r.OK || !strings.Contains(r.Error, "过期") {
		t.Fatalf("ssl=%+v", r)
	}
	dns, _ := Spec{Kind: "dns", Target: "x.example", Expect: []string{"203.0.113.5"}}.Normalize()
	if r := publicResult(dns, raw(`{"status":"finished","statusCodeName":"NOERROR","answers":[{"type":"CNAME","value":"cdn.example."},{"type":"A","value":"203.0.113.5"}],"timings":{"total":30}}`)); !r.OK || r.Latency != 30 {
		t.Fatalf("dns=%+v", r)
	}
	trace, _ := Spec{Kind: "trace", Target: "x.example"}.Normalize()
	r := publicResult(trace, raw(`{"status":"finished","resolvedAddress":"203.0.113.5","hops":[{"resolvedAddress":"10.0.0.1","asn":[],"stats":{"min":1,"avg":1.5,"max":2,"total":3,"rcv":3,"loss":0}},{"resolvedAddress":"203.0.113.5","asn":[64500],"stats":{"min":9,"avg":10,"max":11,"total":3,"rcv":2,"loss":33.3}}]}`))
	if hops := hopsOf(r.Detail); !r.OK || len(hops) != 2 || hops[1].Network != "AS64500" || hops[1].Loss != 33 || r.Detail["reached"] != true {
		t.Fatalf("trace=%+v", r)
	}
	if r := publicResult(ping, raw(`{"status":"offline"}`)); r.OK || !r.Skipped {
		t.Fatalf("offline=%+v", r)
	}
	if _, _, _, err := measurementFor(Spec{Kind: "http", Target: "https://x.example/", Method: "POST"}); err == nil {
		t.Fatal("POST accepted for public nodes")
	}
	if kind, target, options, _ := measurementFor(web); kind != "http" || target != "x.example" || options["protocol"] != "HTTPS" {
		t.Fatalf("http measurement %s %s %+v", kind, target, options)
	}
	group := Node{ID: "public:cn", Name: "公共节点 · 中国大陆"}
	folded := aggregatePublic(group, []Result{{OK: true, Latency: 10}, {OK: true, Latency: 30}, {Error: "超时"}, {Skipped: true, Error: "offline"}})
	if !folded.OK || folded.Latency != 30 || len(folded.Detail["probes"].([]map[string]any)) != 4 {
		t.Fatalf("folded=%+v", folded)
	}
	if folded := aggregatePublic(group, []Result{{OK: true}, {Error: "a"}, {Error: "b"}}); folded.OK || !strings.Contains(folded.Error, "2/3") {
		t.Fatalf("folded failure=%+v", folded)
	}
}

func TestGlobalpingMeasureAndQuota(t *testing.T) {
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/measurements":
			if r.Header.Get("Authorization") != "Bearer secret-token" {
				w.Header().Set("X-RateLimit-Reset", "600")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["type"] != "ping" || len(body["locations"].([]any)) != 1 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"m1","probesCount":1}`))
		case r.URL.Path == "/v1/measurements/m1":
			polls++
			if polls < 2 {
				_, _ = w.Write([]byte(`{"status":"in-progress","results":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"finished","results":[{"probe":{"country":"JP","city":"Tokyo","network":"Oracle"},"result":{"status":"finished","stats":{"min":40,"avg":45,"max":50,"total":4,"rcv":4}}}]}`))
		case r.URL.Path == "/v1/limits":
			_, _ = w.Write([]byte(`{"rateLimit":{"measurements":{"create":{"type":"ip","limit":250,"remaining":200,"reset":1200}}}}`))
		}
	}))
	defer server.Close()
	token := "secret-token"
	client := &Globalping{BaseURL: server.URL, Token: func() string { return token }}
	group, _ := publicGroupByID("public:cn")
	items, err := client.Measure(context.Background(), "ping", "x.example", group, map[string]any{"packets": 4})
	if err != nil || len(items) != 1 || items[0].Probe.City != "Tokyo" {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	token = ""
	if _, err := client.Measure(context.Background(), "ping", "x.example", group, nil); !errors.Is(err, errQuota) || !strings.Contains(err.Error(), "10 分钟") {
		t.Fatalf("quota err=%v", err)
	}
	if quota, err := client.Quota(context.Background()); err != nil || quota["remaining"] != 200 {
		t.Fatalf("quota=%v err=%v", quota, err)
	}
	// Through the service: public groups appear only when enabled.
	service := newTestService(t)
	service.Public = client
	token = "secret-token"
	if nodes := service.Nodes(context.Background()); len(nodes) != 1 {
		t.Fatalf("public nodes while disabled: %+v", nodes)
	}
	on := true
	if _, err := service.SaveSettings(context.Background(), &on, nil); err != nil {
		t.Fatal(err)
	}
	polls = 0
	results, summary, err := service.Test(context.Background(), Spec{Kind: "ping", Target: "x.example"}, []string{"public:cn"})
	if err != nil || len(results) != 1 || !results[0].OK || summary.OK != 1 || results[0].NodeName != "日本 东京 · Oracle" {
		t.Fatalf("results=%+v summary=%+v err=%v", results, summary, err)
	}
}

func TestSettingsSealTheToken(t *testing.T) {
	service := newTestService(t)
	service.Seal = func(value string) (string, error) { return "sealed:" + value, nil }
	service.Open = func(value string) (string, error) { return strings.TrimPrefix(value, "sealed:"), nil }
	token := "abc123"
	settings, err := service.SaveSettings(context.Background(), nil, &token)
	if err != nil || !settings.TokenConfigured {
		t.Fatalf("settings=%+v err=%v", settings, err)
	}
	if stored, _ := service.Store.Setting(context.Background(), settingToken); stored != "sealed:abc123" {
		t.Fatalf("stored %q", stored)
	}
	service.token = nil
	if service.publicToken() != "abc123" {
		t.Fatal("token not opened")
	}
	bad := "has space"
	if _, err := service.SaveSettings(context.Background(), nil, &bad); err == nil {
		t.Fatal("bad token accepted")
	}
	empty := ""
	if settings, _ := service.SaveSettings(context.Background(), nil, &empty); settings.TokenConfigured {
		t.Fatal("token not cleared")
	}
}

func TestScheduleErrorsAvailabilityAndDeliveries(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	service.Hosts = func(context.Context) []Node { return []Node{{ID: "h1", Name: "web01", Kind: "host"}} }
	offline := true
	answer := "__TCP__ 0 20000\n"
	service.Runner = func(context.Context, string, string, time.Duration) (string, int, error) {
		if offline {
			return "", 0, errors.New("agent offline")
		}
		return answer, 0, nil
	}
	var mu sync.Mutex
	sent := []Alert{}
	service.Notify = func(alert Alert) int {
		mu.Lock()
		sent = append(sent, alert)
		mu.Unlock()
		alert.Done("c1", "钉钉", nil)
		alert.Done("c2", "邮件", errors.New("smtp refused"))
		return 2
	}
	check, err := service.Save(ctx, Check{Name: "DB", Spec: Spec{Kind: "tcp", Target: "db.example.com", Port: 3306}, Nodes: []string{"h1"}, Enabled: true, Rules: Rules{Notify: []string{"down", "recover", "schedule", "availability"}, Channels: []string{"c1", "c2"}, Availability: 90}})
	if err != nil {
		t.Fatal(err)
	}
	run := func() Check {
		now = now.Add(time.Minute)
		updated, err := service.RunNow(ctx, check.ID)
		if err != nil {
			t.Fatal(err)
		}
		return updated
	}
	// The host is offline: nobody can probe, the state stays unknown and no
	// run counts against availability.
	run()
	if c := run(); c.State != "unknown" || c.SkipRuns != 2 || len(sent) != 1 || !strings.Contains(sent[0].Title, "调度异常") || sent[0].Channels[1] != "c2" {
		t.Fatalf("skipped: %+v sent=%+v", c, sent)
	}
	if availability, _, _ := service.Store.Availability(ctx, check.ID, now.Add(-time.Hour)); availability != -1 {
		t.Fatalf("skipped runs counted: %v", availability)
	}
	if views, _ := service.List(ctx); views[0].Recent[0] != -2 {
		t.Fatalf("recent=%v", views[0].Recent)
	}
	offline = false
	if c := run(); c.State != "up" || c.SkipRuns != 0 || len(sent) != 2 {
		t.Fatalf("back: %+v sent=%d", c, len(sent))
	}
	// Failures: down, and once there are enough runs the availability rule.
	answer = "__TCP__ 1 3000\n"
	for index := 0; index < 4; index++ {
		run()
	}
	titles := []string{}
	for _, alert := range sent {
		titles = append(titles, alert.Title)
	}
	joined := strings.Join(titles, "|")
	if !strings.Contains(joined, "无法访问") || !strings.Contains(joined, "可用率下降") {
		t.Fatalf("alerts=%v", titles)
	}
	alerts, _ := service.Alerts(ctx, check.ID, 10)
	if len(alerts) != len(sent) || alerts[0].Status != "partial" || len(alerts[0].Deliveries) != 2 || alerts[0].Deliveries[1].Error == "" {
		t.Fatalf("records=%+v", alerts)
	}
	// Types that are off are neither sent nor recorded.
	check, _ = service.Store.Check(ctx, check.ID)
	check.Rules.Notify = []string{"down"}
	_ = service.Store.SaveCheck(ctx, check)
	answer = "__TCP__ 0 20000\n"
	before := len(sent)
	run()
	if len(sent) != before {
		t.Fatalf("recover sent although off: %d -> %d", before, len(sent))
	}
	if _, err := (Check{Spec: Spec{Kind: "tcp", Target: "x.example", Port: 1}, Rules: Rules{Notify: []string{"nope"}}}).normalize(); err == nil {
		t.Fatal("unknown alert type accepted")
	}
	if c, _ := (Check{Spec: Spec{Kind: "tcp", Target: "x.example", Port: 1}, Nodes: []string{"public:cn"}, Interval: 60}).normalize(); c.Interval != 600 {
		t.Fatalf("public interval=%d", c.Interval)
	}
	if _, err := (Check{Spec: Spec{Kind: "icp", Target: "x.example"}}).normalize(); err == nil {
		t.Fatal("scheduled ICP lookup accepted")
	}
}

// fakeDNS answers A queries on a loopback address the way a resolver or a
// forging middlebox would.
func fakeDNS(t *testing.T, address string, answers ...string) {
	t.Helper()
	conn, err := net.ListenPacket("udp", net.JoinHostPort(address, dnsPort))
	if err != nil {
		t.Skipf("cannot listen on %s: %v", address, err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buffer := make([]byte, 1500)
		for {
			n, peer, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}
			var query dnsmessage.Message
			if query.Unpack(buffer[:n]) != nil {
				continue
			}
			for _, answer := range answers {
				reply := dnsmessage.Message{Header: dnsmessage.Header{ID: query.Header.ID, Response: true}, Questions: query.Questions}
				ip := net.ParseIP(answer).To4()
				reply.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: query.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.AResource{A: [4]byte{ip[0], ip[1], ip[2], ip[3]}}}}
				packet, _ := reply.Pack()
				_, _ = conn.WriteTo(packet, peer)
				time.Sleep(20 * time.Millisecond)
			}
		}
	}()
}

func TestPollutionDetection(t *testing.T) {
	savedSilent, savedForeign, savedDomestic, savedPort := silentAddresses, foreignDNS, domesticDNS, dnsPort
	defer func() {
		silentAddresses, foreignDNS, domesticDNS, dnsPort = savedSilent, savedForeign, savedDomestic, savedPort
	}()
	probeConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	_, dnsPort, _ = net.SplitHostPort(probeConn.LocalAddr().String())
	probeConn.Close()
	silentAddresses = []string{"127.0.0.2"}
	foreignDNS = []struct{ Address, Name string }{{"127.0.0.3", "Foreign"}}
	domesticDNS = []struct{ Address, Name string }{{"127.0.0.4", "Domestic"}}
	// Forged: the silent address answers, the foreign resolver answers twice
	// (forged first) and the domestic resolver hands out the forged address.
	fakeDNS(t, "127.0.0.2", "198.51.100.66")
	fakeDNS(t, "127.0.0.3", "198.51.100.66", "203.0.113.10")
	fakeDNS(t, "127.0.0.4", "198.51.100.66")
	spec, _ := Spec{Kind: "pollution", Target: "blocked.example.com"}.Normalize()
	result := RunLocal(context.Background(), spec)
	real, _ := result.Detail["real"].([]string)
	if result.OK || !strings.Contains(result.Error, "DNS 污染") || !strings.Contains(result.Error, "Domestic") || len(real) != 1 || real[0] != "203.0.113.10" {
		t.Fatalf("polluted=%+v", result)
	}
}

func TestCleanDomainIsNotPolluted(t *testing.T) {
	savedSilent, savedForeign, savedDomestic, savedPort := silentAddresses, foreignDNS, domesticDNS, dnsPort
	defer func() {
		silentAddresses, foreignDNS, domesticDNS, dnsPort = savedSilent, savedForeign, savedDomestic, savedPort
	}()
	probeConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	_, dnsPort, _ = net.SplitHostPort(probeConn.LocalAddr().String())
	probeConn.Close()
	silentAddresses = []string{"127.0.0.5"} // nothing listens: silence
	foreignDNS = []struct{ Address, Name string }{{"127.0.0.6", "Foreign"}}
	domesticDNS = []struct{ Address, Name string }{{"127.0.0.7", "Domestic"}}
	fakeDNS(t, "127.0.0.6", "203.0.113.10")
	fakeDNS(t, "127.0.0.7", "203.0.113.20") // a CDN may answer differently at home
	spec, _ := Spec{Kind: "pollution", Target: "shop.example.com"}.Normalize()
	if result := RunLocal(context.Background(), spec); !result.OK {
		t.Fatalf("clean=%+v", result)
	}
}

func TestICPFromGBKPageAndIPLookup(t *testing.T) {
	page, _ := simplifiedchinese.GBK.NewEncoder().String(`<html><head><meta charset="gbk"></head><body>版权所有 <a href="https://beian.miit.gov.cn/">粤ICP备12345678号-2</a> 粤公网安备 44030502000001号</body></html>`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(page))
	}))
	defer server.Close()
	var result Result
	body, _, err := fetchPage(context.Background(), Spec{Target: server.URL + "/", Timeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	match := icpPattern.FindStringSubmatch(body)
	if match == nil || match[1] != "粤" || match[3] != "12345678" || match[4] != "2" || policePattern.FindStringSubmatch(body) == nil {
		t.Fatalf("body=%q", body)
	}
	_ = result
	// IP lookups: reserved ranges never leave the panel; others are batched
	// and cached.
	calls := 0
	geoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var ips []string
		_ = json.NewDecoder(r.Body).Decode(&ips)
		rows := []map[string]string{}
		for _, ip := range ips {
			rows = append(rows, map[string]string{"status": "success", "country": "中国", "regionName": "上海", "city": "上海", "isp": "China Unicom", "query": ip})
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	defer geoServer.Close()
	geo.Lock()
	savedURL := geo.URL
	geo.URL = geoServer.URL
	geo.cache = map[string]geoEntry{}
	geo.Unlock()
	defer func() { geo.Lock(); geo.URL = savedURL; geo.Unlock() }()
	infos := LookupIPs(context.Background(), []string{"10.1.2.3", "203.0.113.9"})
	if !infos["10.1.2.3"].Reserved || infos["203.0.113.9"].Location() != "中国 上海" || calls != 1 {
		t.Fatalf("infos=%+v calls=%d", infos, calls)
	}
	LookupIPs(context.Background(), []string{"203.0.113.9"})
	if calls != 1 {
		t.Fatal("not cached")
	}
	results := []Result{{Detail: map[string]any{"hops": []Hop{{Hop: 1, Address: "10.0.0.1"}, {Hop: 2, Address: "203.0.113.9"}, {Hop: 3, Address: "*"}}}}}
	enrichHops(context.Background(), results)
	hops := hopsOf(results[0].Detail)
	if hops[0].Location != "内网 / 保留地址" || hops[1].Network != "China Unicom" || hops[2].Location != "" {
		t.Fatalf("hops=%+v", hops)
	}
}

func TestHTTPHeadersBodyAndRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
			return
		}
		if r.Method == http.MethodPost {
			buffer := make([]byte, 64)
			n, _ := r.Body.Read(buffer)
			_, _ = w.Write([]byte("got " + string(buffer[:n]) + " " + r.Header.Get("X-Token") + " " + r.Host))
			return
		}
		_, _ = w.Write([]byte("new page"))
	}))
	defer server.Close()
	service := newTestService(t)
	run := func(spec Spec) Result {
		spec.AllowPrivate = true
		spec, err := spec.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		return service.runPanel(context.Background(), spec)
	}
	if r := run(Spec{Kind: "http", Target: server.URL + "/api", Method: "POST", Body: `{"ping":1}`, Headers: []string{"X-Token: abc", "Host: shop.example.com"}, Keyword: `got {"ping":1} abc shop.example.com`}); !r.OK {
		t.Fatalf("post=%+v", r)
	}
	if r := run(Spec{Kind: "http", Target: server.URL + "/old", NoRedirect: true, ExpectStatus: "301"}); !r.OK || r.Code != 301 {
		t.Fatalf("no redirect=%+v", r)
	}
	if r := run(Spec{Kind: "http", Target: server.URL + "/old", Keyword: "new page"}); !r.OK || r.Code != 200 {
		t.Fatalf("redirect=%+v", r)
	}
	if _, err := (Spec{Kind: "http", Target: "http://x.example/", Headers: []string{"Bad Header: x"}}).Normalize(); err == nil {
		t.Fatal("bad header accepted")
	}
}
