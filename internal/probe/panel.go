package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Panel-node probes run in the panel process, without privileges, guarded
// against metadata and (unless allowed) private addresses.

func ms(d time.Duration) float64 { return math.Round(float64(d.Microseconds())/10) / 100 }

func (s *Service) runPanel(ctx context.Context, spec Spec) Result {
	result := Result{Node: PanelNode, NodeName: "面板服务器", At: s.now()}
	if err := checkAddress(ctx, spec.Host(), spec.AllowPrivate); err != nil {
		result.Error = err.Error()
		return result
	}
	local := panelRunLocal(withAddressGuard(ctx, spec.AllowPrivate), spec)
	if spec.Kind == KindPing && local.Skipped {
		// The panel runs unprivileged and may not send ICMP at all; the
		// panel server's own Agent can, so its ping stands for the panel's.
		if host, ok := s.panelHostNode(ctx); ok {
			via := s.runHost(ctx, host, spec)
			if via.Skipped {
				local.Error += "；改由 " + host.Name + " 的 Agent 执行也没有成功：" + via.Error
			} else {
				if via.Detail == nil {
					via.Detail = map[string]any{}
				}
				via.Detail["via"] = host.Name
				local = via
			}
		}
	}
	local.Node, local.NodeName, local.At = result.Node, result.NodeName, result.At
	return local
}

// panelRunLocal runs a probe in the panel process; tests replace it.
var panelRunLocal = RunLocal

// panelHostNode is the managed host that is the panel server itself: its
// Agent answers on the panel's own address. Other loopback addresses
// (127.0.0.2) stand for hosts behind a tunnel, not for the panel server.
func (s *Service) panelHostNode(ctx context.Context) (Node, bool) {
	if s.Hosts == nil || s.NodeAddress == nil || s.Runner == nil {
		return Node{}, false
	}
	for _, node := range s.Hosts(ctx) {
		address := strings.TrimSpace(s.NodeAddress(ctx, node.ID))
		if ip := net.ParseIP(address); (ip != nil && (ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))) || strings.EqualFold(address, "localhost") {
			return node, true
		}
	}
	return Node{}, false
}

// statusMatches reads "2xx,3xx" or "200,301".
func statusMatches(expect string, code int) bool {
	for _, item := range strings.Split(expect, ",") {
		if strings.HasSuffix(item, "xx") {
			if strconv.Itoa(code)[:1] == item[:1] {
				return true
			}
		} else if strconv.Itoa(code) == item {
			return true
		}
	}
	return false
}

// judgeHTTP applies status and keyword expectations.
func judgeHTTP(spec Spec, result *Result, got *answer) {
	body := got.body
	switch {
	case result.Code == 0:
	case !statusMatches(spec.ExpectStatus, result.Code):
		result.Error = fmt.Sprintf("状态码 %d 不符合预期（%s）", result.Code, spec.ExpectStatus)
	case spec.Keyword != "" && spec.Method != "HEAD":
		found := bytes.Contains(body, []byte(spec.Keyword))
		if found && spec.KeywordAbsent {
			result.Error = "页面出现了不应出现的关键字「" + spec.Keyword + "」"
		} else if !found && !spec.KeywordAbsent {
			result.Error = "页面没有找到关键字「" + spec.Keyword + "」"
		}
	}
	if result.Code != 0 && result.Error == "" && len(spec.Assertions) > 0 && spec.Method != "HEAD" {
		result.Error = got.check(spec.Assertions)
	}
	result.OK = result.Code != 0 && result.Error == ""
}

// panelHTTP runs the steps before the main request, if any, then the
// main request with the values they kept.
func panelHTTP(ctx context.Context, spec Spec, result *Result) {
	if len(spec.Steps) == 0 {
		panelRequest(ctx, spec, result)
		return
	}
	values, ok := runSteps(ctx, spec, result)
	if !ok {
		return
	}
	before, steps := result.Latency, result.Detail["steps"]
	panelRequest(ctx, withValues(spec, values), result)
	if result.Detail == nil {
		result.Detail = map[string]any{}
	}
	result.Detail["steps"] = steps
	result.Detail["stepsMs"] = before
	result.Latency += before
}

// panelRequest sends one request and judges it.
func panelRequest(ctx context.Context, spec Spec, result *Result) *answer {
	got := &answer{}
	var dnsStart, dnsDone, connStart, connDone, tlsStart, tlsDone, firstByte time.Time
	trace := &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { dnsStart = time.Now() },
		DNSDone:              func(httptrace.DNSDoneInfo) { dnsDone = time.Now() },
		ConnectStart:         func(string, string) { connStart = time.Now() },
		ConnectDone:          func(string, string, error) { connDone = time.Now() },
		TLSHandshakeStart:    func() { tlsStart = time.Now() },
		TLSHandshakeDone:     func(tls.ConnectionState, error) { tlsDone = time.Now() },
		GotFirstResponseByte: func() { firstByte = time.Now() },
	}
	var remote string
	dialer := newDialer(ctx, time.Duration(spec.Timeout)*time.Second)
	transport := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: spec.InsecureSkipVerify}, //nolint:gosec // explicit per-check option
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			dialAddr := address
			if spec.ResolveIP != "" {
				_, port, err := net.SplitHostPort(address)
				if err == nil && port != "" {
					dialAddr = net.JoinHostPort(spec.ResolveIP, port)
				}
			}
			conn, err := dialer.DialContext(ctx, network, dialAddr)
			if err == nil {
				remote = conn.RemoteAddr().String()
			}
			return conn, err
		},
		ResponseHeaderTimeout: time.Duration(spec.Timeout) * time.Second,
	}
	defer transport.CloseIdleConnections()
	redirects := 0
	client := &http.Client{Transport: transport, Timeout: time.Duration(spec.Timeout) * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		if spec.NoRedirect {
			return http.ErrUseLastResponse
		}
		redirects++
		if redirects > 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	var requestBody io.Reader
	if spec.Method == "POST" || spec.Method == "PUT" || spec.Method == "PATCH" || spec.Method == "DELETE" {
		if spec.Body != "" {
			requestBody = strings.NewReader(spec.Body)
		}
	}
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), spec.Method, spec.Target, requestBody)
	if err != nil {
		result.Error = err.Error()
		return got
	}
	request.Header.Set("User-Agent", "ServerPanel-Probe/1.0")
	for _, line := range spec.Headers {
		name, value, _ := strings.Cut(line, ":")
		if strings.EqualFold(strings.TrimSpace(name), "Host") {
			request.Host = strings.TrimSpace(value)
			continue
		}
		request.Header.Set(strings.TrimSpace(name), strings.TrimSpace(value))
	}
	if (spec.Method == "POST" || spec.Method == "PUT" || spec.Method == "PATCH") && spec.Body != "" && request.Header.Get("Content-Type") == "" {
		request.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	response, err := client.Do(request)
	if err != nil {
		result.Error = friendlyNetError(err)
		result.Latency = ms(time.Since(start))
		return got
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	total := time.Since(start)
	result.Code = response.StatusCode
	result.Latency = ms(total)
	detail := map[string]any{"totalMs": ms(total), "bytes": len(body), "protocol": response.Proto, "remote": remote, "redirects": redirects, "finalUrl": response.Request.URL.String()}
	if !dnsStart.IsZero() && !dnsDone.IsZero() {
		detail["dnsMs"] = ms(dnsDone.Sub(dnsStart))
	}
	if !connStart.IsZero() && !connDone.IsZero() {
		detail["connectMs"] = ms(connDone.Sub(connStart))
	}
	if !tlsStart.IsZero() && !tlsDone.IsZero() {
		detail["tlsMs"] = ms(tlsDone.Sub(tlsStart))
	}
	if !firstByte.IsZero() {
		detail["ttfbMs"] = ms(firstByte.Sub(start))
	}
	if total > 0 && len(body) > 0 {
		detail["speedKBs"] = math.Round(float64(len(body)) / 1024 / total.Seconds())
	}
	if server := response.Header.Get("Server"); server != "" {
		detail["server"] = server
	}
	if response.TLS != nil && len(response.TLS.PeerCertificates) > 0 {
		cert := response.TLS.PeerCertificates[0]
		days := int(time.Until(cert.NotAfter).Hours() / 24)
		result.CertDays = &days
		detail["certExpires"] = cert.NotAfter.Format(time.RFC3339)
		detail["chainLength"] = len(response.TLS.PeerCertificates)
		if len(response.TLS.PeerCertificates) == 1 && !cert.IsCA && cert.Issuer.String() != cert.Subject.String() {
			detail["chainWarning"] = "可能缺少中间证书链（仅返回 1 张终端证书）"
		}
	}
	result.Detail = detail
	got.body, got.header, got.totalMs = body, response.Header, ms(total)
	judgeHTTP(spec, result, got)
	if !result.OK && result.Code > 0 {
		detail["snippet"] = captureFailureSnippet(result.Code, response.Header, body)
	}
	return got
}

func friendlyNetError(err error) string {
	text := err.Error()
	switch {
	case strings.Contains(text, ErrBlocked.Error()):
		_, reason, _ := strings.Cut(text, ErrBlocked.Error()+": ")
		return "目标地址不允许从面板访问（跳转或解析到了内网 / 元数据地址）：" + clip(reason, 120)
	case strings.Contains(text, "no such host"):
		return "域名无法解析"
	case strings.Contains(text, "connection refused"), strings.Contains(text, "actively refused"):
		return "连接被拒绝（端口未监听或被防火墙拒绝）"
	case strings.Contains(text, "i/o timeout"), strings.Contains(text, "deadline exceeded"), strings.Contains(text, "Client.Timeout"):
		return "连接或响应超时"
	case strings.Contains(text, "network is unreachable"), strings.Contains(text, "no route to host"):
		return "网络不可达"
	case strings.Contains(text, "connection reset"):
		return "连接被重置"
	case text == "EOF", strings.HasSuffix(text, ": EOF"):
		return "连接被对方关闭（握手未完成，可能被中间设备拦截）"
	case strings.Contains(text, "certificate"), strings.Contains(text, "tls:"):
		return "TLS 握手失败：" + clip(text, 160)
	}
	return clip(text, 200)
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	// Cut on a character boundary: half a Chinese character is invalid
	// UTF-8, which PostgreSQL refuses to store.
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + "…"
}

func panelTCP(ctx context.Context, spec Spec, result *Result) {
	dialer := newDialer(ctx, time.Duration(spec.Timeout)*time.Second)
	start := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(spec.Target, strconv.Itoa(spec.Port)))
	result.Latency = ms(time.Since(start))
	if err != nil {
		result.Error = friendlyNetError(err)
		return
	}
	result.Detail = map[string]any{"remote": conn.RemoteAddr().String()}
	conn.Close()
	result.OK = true
}

func resolver(ctx context.Context, server string, timeout time.Duration) *net.Resolver {
	if server == "" {
		return net.DefaultResolver
	}
	return &net.Resolver{PreferGo: true, Dial: func(dialCtx context.Context, network, _ string) (net.Conn, error) {
		return newDialer(ctx, timeout).DialContext(dialCtx, network, net.JoinHostPort(server, "53"))
	}}
}

func panelDNS(ctx context.Context, spec Spec, result *Result) {
	r := resolver(ctx, spec.DNSServer, time.Duration(spec.Timeout)*time.Second)
	start := time.Now()
	var answers []string
	var err error
	switch spec.RecordType {
	case "A", "AAAA":
		var ips []net.IP
		network := map[string]string{"A": "ip4", "AAAA": "ip6"}[spec.RecordType]
		ips, err = r.LookupIP(ctx, network, spec.Target)
		for _, ip := range ips {
			answers = append(answers, ip.String())
		}
	case "CNAME":
		var name string
		name, err = r.LookupCNAME(ctx, spec.Target)
		if name != "" {
			answers = append(answers, strings.TrimSuffix(name, "."))
		}
	case "MX":
		var records []*net.MX
		records, err = r.LookupMX(ctx, spec.Target)
		for _, record := range records {
			answers = append(answers, fmt.Sprintf("%d %s", record.Pref, strings.TrimSuffix(record.Host, ".")))
		}
	case "TXT":
		answers, err = r.LookupTXT(ctx, spec.Target)
	case "NS":
		var records []*net.NS
		records, err = r.LookupNS(ctx, spec.Target)
		for _, record := range records {
			answers = append(answers, strings.TrimSuffix(record.Host, "."))
		}
	}
	result.Latency = ms(time.Since(start))
	if err != nil {
		if strings.Contains(err.Error(), "no such host") {
			result.Error = "没有 " + spec.RecordType + " 记录（NXDOMAIN 或无记录）"
		} else {
			result.Error = friendlyNetError(err)
		}
		return
	}
	judgeDNS(spec, result, answers)
}

func judgeDNS(spec Spec, result *Result, answers []string) {
	sort.Strings(answers)
	server := spec.DNSServer
	if server == "" {
		server = "系统默认"
	}
	result.Detail = map[string]any{"answers": answers, "server": server, "type": spec.RecordType}
	if len(answers) == 0 {
		result.Error = "没有 " + spec.RecordType + " 记录"
		return
	}
	if len(spec.Expect) > 0 {
		matched := false
		for _, answer := range answers {
			for _, expect := range spec.Expect {
				if strings.EqualFold(strings.TrimSuffix(answer, "."), strings.TrimSuffix(expect, ".")) {
					matched = true
				}
			}
		}
		if !matched {
			result.Error = "解析结果 " + strings.Join(answers, ", ") + " 不在预期值内（可能被劫持或解析未生效）"
			return
		}
	}
	result.OK = true
}

func panelSSL(ctx context.Context, spec Spec, result *Result) {
	dialer := newDialer(ctx, time.Duration(spec.Timeout)*time.Second)
	start := time.Now()
	conn, err := tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(spec.Target, strconv.Itoa(spec.Port)), &tls.Config{ServerName: spec.Target, InsecureSkipVerify: true}) //nolint:gosec // verified below so the reason can be shown
	result.Latency = ms(time.Since(start))
	if err != nil {
		result.Error = friendlyNetError(err)
		return
	}
	defer conn.Close()
	state := conn.ConnectionState()
	judgeCert(spec, result, state.PeerCertificates, tls.VersionName(state.Version))
}

func judgeCert(spec Spec, result *Result, chain []*x509.Certificate, version string) {
	if len(chain) == 0 {
		result.Error = "服务器没有返回证书"
		return
	}
	leaf := chain[0]
	days := int(time.Until(leaf.NotAfter).Hours() / 24)
	result.CertDays = &days
	detail := map[string]any{"subject": leaf.Subject.CommonName, "issuer": leaf.Issuer.CommonName, "notBefore": leaf.NotBefore.Format(time.RFC3339), "notAfter": leaf.NotAfter.Format(time.RFC3339), "daysLeft": days, "names": leaf.DNSNames, "tls": version, "chainLength": len(chain)}
	if len(chain) == 1 && !leaf.IsCA && leaf.Issuer.String() != leaf.Subject.String() {
		detail["chainWarning"] = "可能缺少中间证书链（仅返回 1 张终端证书）"
	}
	intermediates := x509.NewCertPool()
	for _, cert := range chain[1:] {
		intermediates.AddCert(cert)
	}
	_, verifyErr := leaf.Verify(x509.VerifyOptions{DNSName: spec.Target, Intermediates: intermediates})
	result.Detail = detail
	switch {
	case time.Now().After(leaf.NotAfter):
		result.Error = fmt.Sprintf("证书已过期（%s）", leaf.NotAfter.Format("2006-01-02"))
	case time.Now().Before(leaf.NotBefore):
		result.Error = "证书尚未生效"
	case leaf.VerifyHostname(spec.Target) != nil:
		result.Error = "证书域名不匹配（证书包含：" + strings.Join(leaf.DNSNames, ", ") + "）"
	case verifyErr != nil:
		result.Error = "证书链不受信任：" + clip(verifyErr.Error(), 160)
	default:
		result.OK = true
	}
	detail["valid"] = result.OK
}

func judgePing(spec Spec, result *Result, received int, minimum, average, maximum float64, address string) {
	loss := 100 - received*100/spec.Count
	detail := map[string]any{"sent": spec.Count, "received": received, "lossPercent": loss, "address": address}
	result.Detail = detail
	if received == 0 {
		result.Error = "全部丢包（主机不可达或禁止 ICMP）"
		return
	}
	detail["minMs"], detail["avgMs"], detail["maxMs"] = minimum, average, maximum
	result.Latency = average
	if loss >= 50 {
		result.Error = fmt.Sprintf("丢包率 %d%%", loss)
		return
	}
	result.OK = true
}

var hopPattern = regexp.MustCompile(`^\s*(\d+)[?:]?\s+(.*)$`)

// parseHops reads tracepath output: one probe per hop.
func parseHops(output string) []Hop {
	hops := []Hop{}
	last := -1
	for _, line := range strings.Split(output, "\n") {
		match := hopPattern.FindStringSubmatch(line)
		if match == nil || strings.Contains(line, "pmtu") && !strings.Contains(line, "ms") && !strings.Contains(line, "no reply") {
			continue
		}
		number, _ := strconv.Atoi(match[1])
		if number == last {
			continue // tracepath repeats a hop on MTU changes
		}
		fields := strings.Fields(match[2])
		address := "*"
		if len(fields) > 0 && fields[0] != "*" && !strings.HasPrefix(fields[0], "no") {
			address = fields[0]
		}
		rtts := []float64{}
		for index, field := range fields {
			if strings.HasSuffix(field, "ms") || index+1 < len(fields) && fields[index+1] == "ms" {
				if value, err := strconv.ParseFloat(strings.TrimSuffix(field, "ms"), 64); err == nil {
					rtts = append(rtts, value)
					break
				}
			}
		}
		hops = append(hops, newHop(number, address, rtts, 1))
		last = number
	}
	return hops
}
