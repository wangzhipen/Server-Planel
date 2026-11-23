package security

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// Website speed test from several probes (the panel server and chosen
// hosts), three runs each, medians reported, plus checks of what the
// response says about compression, caching, HTTP version, security headers
// and the certificate.

type SpeedRun struct {
	Status   int     `json:"status"`
	DNS      float64 `json:"dnsMs"`
	Connect  float64 `json:"connectMs"`
	TLS      float64 `json:"tlsMs"`
	TTFB     float64 `json:"ttfbMs"`
	Total    float64 `json:"totalMs"`
	Bytes    int64   `json:"bytes"`
	Protocol string  `json:"protocol"`
	RemoteIP string  `json:"remoteIp,omitempty"`
	Error    string  `json:"error,omitempty"`
}

type SpeedProbe struct {
	Probe    string            `json:"probe"` // "panel" or a host ID
	Name     string            `json:"name"`
	Runs     []SpeedRun        `json:"runs"`
	Median   SpeedRun          `json:"median"`
	Headers  map[string]string `json:"headers,omitempty"`
	CertDays *int              `json:"certDays,omitempty"`
	Error    string            `json:"error,omitempty"`
}

type SpeedAdvice struct {
	Key      string `json:"key"`
	Level    string `json:"level"` // good | warn | bad | info
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Optimize string `json:"optimize,omitempty"` // optimisation option that fixes it
}

type SpeedReport struct {
	URL       string        `json:"url"`
	Resolve   string        `json:"resolve,omitempty"`
	TestedAt  string        `json:"testedAt"`
	Probes    []SpeedProbe  `json:"probes"`
	Grade     string        `json:"grade"`
	Advice    []SpeedAdvice `json:"advice"`
	StaticURL string        `json:"staticUrl,omitempty"`
	Static    *SpeedProbe   `json:"static,omitempty"`
}

var speedHeaders = []string{"content-type", "content-encoding", "cache-control", "expires", "server", "strict-transport-security", "x-frame-options", "x-content-type-options", "referrer-policy", "content-security-policy", "location"}

func validSpeedURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return nil, fmt.Errorf("%w: url must be http(s)://host[:port]/path", ErrInvalid)
	}
	if strings.ContainsAny(parsed.String(), "'\"`$\\ ") {
		return nil, fmt.Errorf("%w: url contains unsupported characters", ErrInvalid)
	}
	return parsed, nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// panelRun measures one request from the panel server.
func panelRun(ctx context.Context, target *url.URL, resolve string) (SpeedRun, http.Header, *tls.ConnectionState) {
	var run SpeedRun
	var dnsStart, connectStart, tlsStart, start time.Time
	trace := &httptrace.ClientTrace{
		DNSStart:     func(httptrace.DNSStartInfo) { dnsStart = time.Now() },
		DNSDone:      func(httptrace.DNSDoneInfo) { run.DNS = ms(time.Since(dnsStart)) },
		ConnectStart: func(_, _ string) { connectStart = time.Now() },
		ConnectDone: func(_, addr string, _ error) {
			run.Connect = ms(time.Since(connectStart))
			run.RemoteIP, _, _ = net.SplitHostPort(addr)
		},
		TLSHandshakeStart:    func() { tlsStart = time.Now() },
		TLSHandshakeDone:     func(tls.ConnectionState, error) { run.TLS = ms(time.Since(tlsStart)) },
		GotFirstResponseByte: func() { run.TTFB = ms(time.Since(start)) },
	}
	dialer := netguard.Dialer(10*time.Second, true)
	transport := &http.Transport{
		DisableKeepAlives: true, DisableCompression: true, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // measuring, not trusting; validity is reported separately
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if resolve != "" {
				if ip := net.ParseIP(resolve); ip == nil || !netguard.Allowed(ip, true) {
					return nil, netguard.ErrBlocked
				}
				_, port, _ := net.SplitHostPort(address)
				address = net.JoinHostPort(resolve, port)
			}
			return dialer.DialContext(ctx, network, address)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, _ := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, target.String(), nil)
	request.Header.Set("Accept-Encoding", "gzip, deflate, br")
	request.Header.Set("User-Agent", "ServerPanel-SpeedTest/1.0")
	start = time.Now()
	response, err := client.Do(request)
	if err != nil {
		run.Error = clip(err.Error(), 200)
		return run, nil, nil
	}
	defer response.Body.Close()
	run.Bytes, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 20<<20))
	run.Total = ms(time.Since(start))
	run.Status, run.Protocol = response.StatusCode, response.Proto
	return run, response.Header, response.TLS
}

func medianRun(runs []SpeedRun) SpeedRun {
	ok := []SpeedRun{}
	for _, run := range runs {
		if run.Error == "" {
			ok = append(ok, run)
		}
	}
	if len(ok) == 0 {
		if len(runs) > 0 {
			return runs[len(runs)-1]
		}
		return SpeedRun{}
	}
	sort.Slice(ok, func(i, j int) bool { return ok[i].Total < ok[j].Total })
	return ok[len(ok)/2]
}

func (s *Service) panelProbe(ctx context.Context, target *url.URL, resolve string) SpeedProbe {
	probe := SpeedProbe{Probe: "panel", Name: "面板服务器", Headers: map[string]string{}}
	for range 3 {
		run, headers, state := panelRun(ctx, target, resolve)
		probe.Runs = append(probe.Runs, run)
		if headers != nil {
			for _, key := range speedHeaders {
				if value := headers.Get(key); value != "" {
					probe.Headers[key] = clip(value, 300)
				}
			}
		}
		if state != nil && len(state.PeerCertificates) > 0 {
			days := int(time.Until(state.PeerCertificates[0].NotAfter).Hours() / 24)
			probe.CertDays = &days
		}
	}
	probe.Median = medianRun(probe.Runs)
	if probe.Median.Error != "" {
		probe.Error = probe.Median.Error
	}
	return probe
}

const curlFormat = `__RUN__ %{http_code} %{time_namelookup} %{time_connect} %{time_appconnect} %{time_starttransfer} %{time_total} %{size_download} %{http_version} %{remote_ip}\n`

func hostSpeedScript(target *url.URL, resolve string) string {
	resolveArg := ""
	if resolve != "" {
		port := target.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[target.Scheme]
		}
		resolveArg = " --resolve " + shellQuote(target.Hostname()+":"+port+":"+resolve)
	}
	return `command -v curl >/dev/null 2>&1 || { echo __NOCURL__; exit 0; }
for i in 1 2 3; do curl -sk -o /dev/null -m 20 -H 'Accept-Encoding: gzip, deflate, br' -A 'ServerPanel-SpeedTest/1.0'` + resolveArg + ` -w ` + shellQuote(curlFormat) + ` ` + shellQuote(target.String()) + ` 2>&1 || echo "__ERR__ curl exit $?"; done
curl -sk -o /dev/null -D - -m 20 -H 'Accept-Encoding: gzip, deflate, br' -A 'ServerPanel-SpeedTest/1.0'` + resolveArg + ` ` + shellQuote(target.String()) + ` 2>/dev/null | head -n 60 | sed 's/^/__H__ /'`
}

// parseHostHeaders keeps the response headers the advice looks at (from the
// last response when curl followed nothing but printed several blocks).
func parseHostHeaders(output string) map[string]string {
	headers := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if !strings.HasPrefix(line, "__H__ ") {
			continue
		}
		name, value, ok := strings.Cut(strings.TrimPrefix(line, "__H__ "), ":")
		name = strings.ToLower(strings.TrimSpace(name))
		if !ok || !slices.Contains(speedHeaders, name) {
			continue
		}
		headers[name] = clip(strings.TrimSpace(value), 300)
	}
	return headers
}

// httpVersion accepts what curl prints for %{http_version}; old curl (7.29
// on CentOS 7) lacks the variable, which shifts the remote IP into its place.
func httpVersion(value string) bool {
	return slices.Contains([]string{"0.9", "1", "1.0", "1.1", "2", "2.0", "3"}, value)
}

func parseHostSpeed(output string) []SpeedRun {
	runs := []SpeedRun{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if strings.HasPrefix(line, "__ERR__") {
			runs = append(runs, SpeedRun{Error: strings.TrimSpace(strings.TrimPrefix(line, "__ERR__"))})
			continue
		}
		index := strings.Index(line, "__RUN__ ")
		if index < 0 {
			continue
		}
		fields := strings.Fields(line[index+8:])
		if len(fields) < 8 {
			continue
		}
		seconds := func(i int) float64 { value, _ := strconv.ParseFloat(fields[i], 64); return value * 1000 }
		status, _ := strconv.Atoi(fields[0])
		bytes, _ := strconv.ParseFloat(fields[6], 64)
		run := SpeedRun{Status: status, DNS: seconds(1), Connect: seconds(2), TLS: 0, TTFB: seconds(4), Total: seconds(5), Bytes: int64(bytes)}
		if appconnect := seconds(3); appconnect > 0 {
			run.TLS = appconnect - run.Connect
		}
		if httpVersion(fields[7]) {
			run.Protocol = "HTTP/" + strings.TrimSuffix(fields[7], ".0")
			if fields[7] == "1.0" {
				run.Protocol = "HTTP/1.0"
			}
			if len(fields) > 8 {
				run.RemoteIP = fields[8]
			}
		} else {
			run.RemoteIP = fields[7]
		}
		if status == 0 {
			run.Error = "无法连接或超时"
		}
		runs = append(runs, run)
	}
	return runs
}

func (s *Service) hostProbe(ctx context.Context, hostID string, target *url.URL, resolve string) SpeedProbe {
	probe := SpeedProbe{Probe: hostID, Name: hostID}
	for _, host := range s.hostsList(ctx) {
		if host.ID == hostID {
			probe.Name = firstNonEmpty(host.Name, hostID)
		}
	}
	output, _, err := s.run(ctx, hostID, hostSpeedScript(target, resolve), 90*time.Second)
	switch {
	case err != nil:
		probe.Error = clip(err.Error(), 200)
	case strings.Contains(output, "__NOCURL__"):
		probe.Error = "该主机没有安装 curl"
	default:
		probe.Runs = parseHostSpeed(output)
		probe.Median = medianRun(probe.Runs)
		if headers := parseHostHeaders(output); len(headers) > 0 {
			probe.Headers = headers
		}
		if len(probe.Runs) == 0 {
			probe.Error = clip(strings.TrimSpace(output), 200)
		} else if probe.Median.Error != "" {
			probe.Error = probe.Median.Error
		}
	}
	return probe
}

func (s *Service) hostsList(ctx context.Context) []HostRef {
	if s.Hosts == nil {
		return nil
	}
	return s.Hosts(ctx)
}

var staticAsset = regexp.MustCompile(`(?i)(?:href|src)=["']([^"']+\.(?:css|js)(?:\?[^"']*)?)["']`)

// SpeedTest measures a URL from the panel and the chosen hosts.
// The site's own host, when used as a probe, measures through 127.0.0.1.
func (s *Service) SpeedTest(ctx context.Context, rawURL, resolve string, hostIDs []string, siteHostID string) (SpeedReport, error) {
	target, err := validSpeedURL(rawURL)
	if err != nil {
		return SpeedReport{}, err
	}
	if resolve != "" && net.ParseIP(resolve) == nil {
		return SpeedReport{}, fmt.Errorf("%w: resolve must be an IP address", ErrInvalid)
	}
	if len(hostIDs) > 10 {
		return SpeedReport{}, fmt.Errorf("%w: at most 10 probe hosts", ErrInvalid)
	}
	known := map[string]bool{}
	for _, host := range s.hostsList(ctx) {
		known[host.ID] = host.Enabled
	}
	for _, id := range hostIDs {
		if !known[id] {
			return SpeedReport{}, fmt.Errorf("%w: unknown or disabled host %s", ErrInvalid, id)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	report := SpeedReport{URL: target.String(), Resolve: resolve, TestedAt: s.now().Format(time.RFC3339)}
	probes := make([]SpeedProbe, len(hostIDs)+1)
	var wait sync.WaitGroup
	wait.Add(1)
	go func() { defer wait.Done(); probes[0] = s.panelProbe(ctx, target, resolve) }()
	for index, id := range hostIDs {
		wait.Add(1)
		go func(index int, id string) {
			defer wait.Done()
			probeResolve := resolve
			if id == siteHostID {
				probeResolve = "127.0.0.1"
			}
			probes[index+1] = s.hostProbe(ctx, id, target, probeResolve)
			if id == siteHostID {
				probes[index+1].Name += "（本机）"
			}
		}(index, id)
	}
	wait.Wait()
	report.Probes = probes
	// One static asset tells whether static files are cached and compressed.
	if probes[0].Error == "" && strings.Contains(probes[0].Headers["content-type"], "html") {
		if asset := s.findStaticAsset(ctx, target, resolve); asset != nil {
			probe := s.panelProbe(ctx, asset, resolve)
			report.StaticURL, report.Static = asset.String(), &probe
		}
	}
	report.Grade, report.Advice = speedAdvice(report)
	return report, nil
}

func (s *Service) findStaticAsset(ctx context.Context, target *url.URL, resolve string) *url.URL {
	dialer := netguard.Dialer(10*time.Second, true)
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) { //nolint:gosec
		if resolve != "" {
			if ip := net.ParseIP(resolve); ip == nil || !netguard.Allowed(ip, true) {
				return nil, netguard.ErrBlocked
			}
			_, port, _ := net.SplitHostPort(address)
			address = net.JoinHostPort(resolve, port)
		}
		return dialer.DialContext(ctx, network, address)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	response, err := client.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 512<<10))
	match := staticAsset.FindSubmatch(body)
	if match == nil {
		return nil
	}
	asset, err := target.Parse(string(match[1]))
	if err != nil || asset.Host != target.Host {
		return nil // only the site's own assets
	}
	return asset
}

func compressible(contentType string) bool {
	for _, kind := range []string{"text/", "javascript", "json", "xml", "svg"} {
		if strings.Contains(contentType, kind) {
			return true
		}
	}
	return false
}

func speedAdvice(report SpeedReport) (string, []SpeedAdvice) {
	advice := []SpeedAdvice{}
	add := func(key, level, title, detail, optimize string) {
		advice = append(advice, SpeedAdvice{key, level, title, detail, optimize})
	}
	panel := report.Probes[0]
	if panel.Error != "" {
		add("unreachable", "bad", "面板服务器无法访问该网址", panel.Error+"。如果网站只在内网或域名未解析，可填写「解析到」地址，或只选主机作为测速节点。", "")
	}
	worst := 0.0
	for _, probe := range report.Probes {
		if probe.Error == "" {
			worst = max(worst, probe.Median.TTFB)
		}
	}
	grade := "A"
	switch {
	case worst == 0:
		grade = "-"
	case worst > 1500:
		grade = "D"
	case worst > 800:
		grade = "C"
	case worst > 300:
		grade = "B"
	}
	if worst > 800 {
		add("ttfb", "bad", fmt.Sprintf("首字节时间偏长（最慢节点 %.0f ms）", worst), "服务器生成页面耗时较长：反向代理的站点请检查后端应用与数据库（可配合资源监视器与数据库运维工具）；静态站点请检查磁盘与 CPU。", "")
	} else if worst > 0 {
		add("ttfb", "good", fmt.Sprintf("首字节时间 %.0f ms", worst), "", "")
	}
	if panel.Error != "" {
		// A site the panel cannot reach (intranet, unresolved domain) is still
		// judged from the response one of the host probes received.
		found := false
		for _, probe := range report.Probes[1:] {
			if probe.Error == "" && len(probe.Headers) > 0 {
				panel, found = probe, true
				add("source", "info", "以下检查基于「"+probe.Name+"」收到的响应", "", "")
				break
			}
		}
		if !found {
			return grade, advice
		}
	}
	headers := panel.Headers
	if strings.HasPrefix(fmt.Sprint(panel.Median.Status), "3") && headers["location"] != "" {
		add("redirect", "info", fmt.Sprintf("网址返回 %d 跳转", panel.Median.Status), "跳转到 "+headers["location"]+"，测速结果只包含跳转本身；可直接测试跳转后的地址。", "")
	}
	if compressible(headers["content-type"]) {
		if headers["content-encoding"] == "" && panel.Median.Bytes > 1024 {
			add("gzip", "warn", "页面未启用压缩", fmt.Sprintf("页面大小 %d 字节，未压缩传输。开启 gzip 通常可减少 60%%–80%% 的传输量。", panel.Median.Bytes), "gzip")
		} else if headers["content-encoding"] != "" {
			add("gzip", "good", "已启用压缩（"+headers["content-encoding"]+"）", "", "")
			if headers["content-encoding"] == "gzip" {
				add("brotli", "info", "可以改用 Brotli 压缩", "文本资源比 gzip 再小 15–25%，不支持的浏览器自动回落到 gzip（需要 nginx 装有 brotli 模块）。", "brotli")
			}
		}
	}
	if report.Static != nil && report.Static.Error == "" {
		cache := report.Static.Headers["cache-control"] + report.Static.Headers["expires"]
		if cache == "" || strings.Contains(cache, "no-cache") || strings.Contains(cache, "max-age=0") {
			add("static_cache", "warn", "静态资源没有设置浏览器缓存", "示例资源 "+report.StaticURL+" 没有缓存头，回访用户每次都要重新下载。", "static_cache")
		} else {
			add("static_cache", "good", "静态资源已设置缓存", cache, "")
		}
		if report.Static.Headers["content-encoding"] == "" && report.Static.Median.Bytes > 1024 && compressible(report.Static.Headers["content-type"]) {
			add("static_gzip", "warn", "静态资源未压缩", report.StaticURL, "gzip")
		}
	}
	if strings.HasPrefix(report.URL, "https://") {
		if !strings.HasPrefix(panel.Median.Protocol, "HTTP/2") {
			add("http2", "info", "未使用 HTTP/2", "HTTPS 站点开启 HTTP/2 可以复用连接、并行加载资源（一键修复需要 nginx 1.25.1 及以上）。", "http2")
		}
		if headers["strict-transport-security"] == "" {
			add("hsts", "info", "未设置 HSTS", "确认全站可用 HTTPS 后，建议设置 Strict-Transport-Security。", "")
		}
		if panel.CertDays != nil {
			switch {
			case *panel.CertDays < 0:
				add("cert", "bad", "证书已过期", "", "")
			case *panel.CertDays < 15:
				add("cert", "warn", fmt.Sprintf("证书将在 %d 天后过期", *panel.CertDays), "请及时续期。", "")
			default:
				add("cert", "good", fmt.Sprintf("证书剩余 %d 天", *panel.CertDays), "", "")
			}
		}
	}
	missing := []string{}
	for _, key := range []string{"x-content-type-options", "x-frame-options", "referrer-policy"} {
		if headers[key] == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		add("headers", "warn", "缺少安全响应头", strings.Join(missing, "、")+"。可防止 MIME 嗅探、点击劫持与来源信息泄露。", "headers")
	}
	if regexp.MustCompile(`\d+\.\d+`).MatchString(headers["server"]) {
		add("server_tokens", "warn", "响应头暴露了服务器版本", "Server: "+headers["server"]+"，攻击者可据此查找对应版本的漏洞。", "server_tokens")
	}
	if panel.Median.Bytes > 2<<20 {
		add("size", "info", fmt.Sprintf("页面较大（%.1f MB）", float64(panel.Median.Bytes)/(1<<20)), "建议压缩图片、按需加载。", "")
	}
	return grade, advice
}

// Site optimisation: server-level nginx directives in a per-site include
// directory, applied with nginx -t and restored when anything fails.

var OptimizeOptions = map[string]string{
	"gzip": `gzip on;
gzip_comp_level 5;
gzip_min_length 1024;
gzip_vary on;
gzip_proxied any;
gzip_types text/plain text/css text/xml application/json application/javascript application/xml application/rss+xml image/svg+xml;`,
	"headers": `add_header X-Content-Type-Options nosniff always;
add_header X-Frame-Options SAMEORIGIN always;
add_header Referrer-Policy strict-origin-when-cross-origin always;`,
	"server_tokens": `server_tokens off;`,
	// http2 needs nginx 1.25.1 or later; brotli needs the ngx_brotli module.
	// nginx -t rejects either where it is missing and the old file comes back.
	"http2": `http2 on;`,
	"brotli": `brotli on;
brotli_comp_level 5;
brotli_types text/plain text/css text/xml application/json application/javascript application/xml application/rss+xml image/svg+xml;`,
	"static_cache": `location ~* \.(css|js|mjs|png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf)$ {
    expires 7d;
    add_header Cache-Control "public";
    add_header X-Content-Type-Options nosniff always;
    add_header X-Frame-Options SAMEORIGIN always;
    access_log off;
    try_files $uri =404;
}`,
}

var siteSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,120}$`)

func siteSlug(domain string) (string, error) {
	slug := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(domain)), ".", "-")
	if !siteSlugPattern.MatchString(slug) {
		return "", fmt.Errorf("%w: domain", ErrInvalid)
	}
	return slug, nil
}

func optimizeScript(slug string, options []string, proxy bool) (string, error) {
	if !siteSlugPattern.MatchString(slug) {
		return "", ErrInvalid
	}
	var body strings.Builder
	body.WriteString("# Server Panel site optimisation (managed by Server Panel)\n")
	sort.Strings(options)
	for _, option := range options {
		block, ok := OptimizeOptions[option]
		if !ok {
			return "", fmt.Errorf("%w: option %s", ErrInvalid, option)
		}
		if option == "static_cache" && proxy {
			return "", fmt.Errorf("%w: static caching applies to static sites; a proxied application sets its own cache headers", ErrInvalid)
		}
		body.WriteString("# " + option + "\n" + block + "\n")
	}
	return fmt.Sprintf(`C=/etc/nginx/conf.d/server-panel-%[1]s.conf; D=/etc/nginx/server-panel.d/%[1]s; O=$D/optimize.conf; B=%[2]s/opt-%[1]s
[ -f "$C" ] || { echo "__FAILED__ this site is not managed by the panel"; exit 1; }
command -v nginx >/dev/null 2>&1 || { echo "__FAILED__ nginx not found"; exit 1; }
mkdir -p "$D" %[2]s && cp -p "$C" "$B.site" || { echo "__FAILED__ backup"; exit 1; }
if [ -f "$O" ]; then cp -p "$O" "$B.opt"; else rm -f "$B.opt"; fi
printf '%%s' %[3]s > "$O"
grep -q "include $D/\*.conf;" "$C" || sed -i "0,/server_name[^;]*;/s##&\n    include $D/*.conf;#" "$C"
restore() { cp -p "$B.site" "$C"; if [ -f "$B.opt" ]; then cp -p "$B.opt" "$O"; else rm -f "$O"; fi; }
if ! nginx -t >"$B.err" 2>&1; then restore; echo "__FAILED__ nginx -t: $(tail -n 3 "$B.err" | tr '\n' ' ')"; exit 1; fi
if ! { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then restore; nginx -s reload 2>/dev/null; echo "__FAILED__ reload"; exit 1; fi
grep -q "include $D/\*.conf;" "$C" || { restore; echo "__FAILED__ include missing"; exit 1; }
echo __APPLIED__`, slug, workDir, shellQuote(body.String())), nil
}

func optimizeRemoveScript(slug string) (string, error) {
	if !siteSlugPattern.MatchString(slug) {
		return "", ErrInvalid
	}
	return fmt.Sprintf(`O=/etc/nginx/server-panel.d/%[1]s/optimize.conf; B=%[2]s/opt-%[1]s
[ -f "$O" ] || { echo __REMOVED__; exit 0; }
mv "$O" "$B.removed"
if nginx -t >/dev/null 2>&1 && { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then echo __REMOVED__; else mv "$B.removed" "$O"; echo "__FAILED__ nginx rejected the change"; exit 1; fi`, slug, workDir), nil
}

// OptimizeSite applies the chosen options to a panel-managed nginx site.
func (s *Service) OptimizeSite(ctx context.Context, hostID, domain string, options []string, proxy bool) (string, error) {
	slug, err := siteSlug(domain)
	if err != nil {
		return "", err
	}
	var script string
	if len(options) == 0 {
		script, err = optimizeRemoveScript(slug)
	} else {
		script, err = optimizeScript(slug, options, proxy)
	}
	if err != nil {
		return "", err
	}
	output, err := s.runScript(ctx, hostID, "optimize", script, 60*time.Second)
	if err != nil {
		return "", err
	}
	if strings.Contains(output, "__APPLIED__") {
		_ = s.Store.SaveReport(ctx, hostID, "optimize:"+slug, map[string]any{"options": options, "domain": domain}, s.now())
		return fmt.Sprintf("已应用 %d 项优化，nginx 配置校验通过并已重载", len(options)), nil
	}
	if strings.Contains(output, "__REMOVED__") {
		_ = s.Store.SaveReport(ctx, hostID, "optimize:"+slug, map[string]any{"options": []string{}, "domain": domain}, s.now())
		return "已移除站点优化配置", nil
	}
	message := strings.TrimSpace(output)
	if index := strings.Index(message, "__FAILED__"); index >= 0 {
		message = strings.TrimSpace(message[index+len("__FAILED__"):])
	}
	switch {
	case strings.Contains(message, `unknown directive "http2"`):
		message = "这台主机的 nginx 低于 1.25.1，不支持 HTTP/2 开关；请先升级 nginx"
	case strings.Contains(message, `unknown directive "brotli`):
		message = "这台主机的 nginx 没有 brotli 模块；可在软件中心安装带 brotli 的 nginx，或继续使用 gzip"
	}
	return "", errors.New("未应用，原配置已恢复：" + clip(message, 300))
}

// SaveSiteReport keeps the latest site result (speed test) per host and site.
func (s *Service) SaveSiteReport(ctx context.Context, hostID, kind, domain string, report any) {
	if slug, err := siteSlug(domain); err == nil {
		_ = s.Store.SaveReport(ctx, hostID, kind+":"+slug, report, s.now())
	}
}
