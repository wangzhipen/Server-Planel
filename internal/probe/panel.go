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
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// Panel-node probes run in the panel process, without privileges.

func ms(d time.Duration) float64 { return math.Round(float64(d.Microseconds())/10) / 100 }

func (s *Service) runPanel(ctx context.Context, spec Spec) Result {
	result := Result{Node: PanelNode, NodeName: "面板服务器", At: s.now()}
	if err := checkAddress(ctx, spec.Host(), spec.AllowPrivate); err != nil {
		result.Error = err.Error()
		return result
	}
	budget := time.Duration(spec.Timeout+2) * time.Second
	switch spec.Kind {
	case KindTrace:
		budget = 75 * time.Second // tracepath buffers its output; a killed run returns nothing
	case KindPing:
		budget += time.Duration(spec.Count) * 2200 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	switch spec.Kind {
	case KindHTTP:
		panelHTTP(ctx, spec, &result)
	case KindTCP:
		panelTCP(ctx, spec, &result)
	case KindDNS:
		panelDNS(ctx, spec, &result)
	case KindSSL:
		panelSSL(ctx, spec, &result)
	case KindPing:
		panelPing(ctx, spec, &result)
	case KindTrace:
		panelTrace(ctx, spec, &result)
	}
	return result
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
func judgeHTTP(spec Spec, result *Result, body []byte) {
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
	result.OK = result.Code != 0 && result.Error == ""
}

func panelHTTP(ctx context.Context, spec Spec, result *Result) {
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
	dialer := &net.Dialer{Timeout: time.Duration(spec.Timeout) * time.Second}
	transport := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the certificate is judged separately below
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, address)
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
		redirects++
		if redirects > 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), spec.Method, spec.Target, nil)
	if err != nil {
		result.Error = err.Error()
		return
	}
	request.Header.Set("User-Agent", "ServerPanel-Probe/1.0")
	start := time.Now()
	response, err := client.Do(request)
	if err != nil {
		result.Error = friendlyNetError(err)
		result.Latency = ms(time.Since(start))
		return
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
	}
	result.Detail = detail
	judgeHTTP(spec, result, body)
}

func friendlyNetError(err error) string {
	text := err.Error()
	switch {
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
	case strings.Contains(text, "certificate"), strings.Contains(text, "tls:"):
		return "TLS 握手失败：" + clip(text, 160)
	}
	return clip(text, 200)
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "…"
}

func panelTCP(ctx context.Context, spec Spec, result *Result) {
	dialer := &net.Dialer{Timeout: time.Duration(spec.Timeout) * time.Second}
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

func resolver(server string, timeout time.Duration) *net.Resolver {
	if server == "" {
		return net.DefaultResolver
	}
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: timeout}
		return dialer.DialContext(ctx, network, net.JoinHostPort(server, "53"))
	}}
}

func panelDNS(ctx context.Context, spec Spec, result *Result) {
	r := resolver(spec.DNSServer, time.Duration(spec.Timeout)*time.Second)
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
	dialer := &net.Dialer{Timeout: time.Duration(spec.Timeout) * time.Second}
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
	detail := map[string]any{"subject": leaf.Subject.CommonName, "issuer": leaf.Issuer.CommonName, "notBefore": leaf.NotBefore.Format(time.RFC3339), "notAfter": leaf.NotAfter.Format(time.RFC3339), "daysLeft": days, "names": leaf.DNSNames, "tls": version}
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

// panelPing uses unprivileged ICMP sockets (net.ipv4.ping_group_range).
func panelPing(ctx context.Context, spec Spec, result *Result) {
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", spec.Target)
	if err != nil || len(ips) == 0 {
		result.Error = "域名无法解析"
		return
	}
	ip := ips[0]
	for _, candidate := range ips {
		if candidate.To4() != nil {
			ip = candidate
			break
		}
	}
	network, proto := "udp4", 1
	if ip.To4() == nil {
		network, proto = "udp6", 58
	}
	conn, err := icmp.ListenPacket(network, "")
	if err != nil {
		result.Error = "面板服务器不允许发送 ICMP（系统参数 net.ipv4.ping_group_range 未包含面板用户），请改用 TCP 检测或选择主机节点"
		return
	}
	defer conn.Close()
	rtts := []float64{}
	id := os.Getpid() & 0xffff
	for seq := 1; seq <= spec.Count; seq++ {
		var kind icmp.Type = ipv4.ICMPTypeEcho
		if proto == 58 {
			kind = ipv6.ICMPTypeEchoRequest
		}
		payload := []byte(fmt.Sprintf("server-panel-%d", seq))
		message, _ := (&icmp.Message{Type: kind, Body: &icmp.Echo{ID: id, Seq: seq, Data: payload}}).Marshal(nil)
		start := time.Now()
		if _, err := conn.WriteTo(message, &net.UDPAddr{IP: ip}); err != nil {
			continue
		}
		deadline := start.Add(2 * time.Second)
		_ = conn.SetReadDeadline(deadline)
		buffer := make([]byte, 1500)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			n, _, err := conn.ReadFrom(buffer)
			if err != nil {
				break
			}
			reply, err := icmp.ParseMessage(proto, buffer[:n])
			if err != nil {
				continue
			}
			if echo, ok := reply.Body.(*icmp.Echo); ok && echo.Seq == seq && bytes.Equal(echo.Data, payload) {
				rtts = append(rtts, ms(time.Since(start)))
				break
			}
		}
		if seq < spec.Count {
			time.Sleep(200 * time.Millisecond)
		}
	}
	minimum, average, maximum := 0.0, 0.0, 0.0
	if len(rtts) > 0 {
		sort.Float64s(rtts)
		sum := 0.0
		for _, value := range rtts {
			sum += value
		}
		minimum, average, maximum = rtts[0], math.Round(sum/float64(len(rtts))*100)/100, rtts[len(rtts)-1]
	}
	judgePing(spec, result, len(rtts), minimum, average, maximum, ip.String())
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

func panelTrace(ctx context.Context, spec Spec, result *Result) {
	ctx, cancel := context.WithTimeout(ctx, 72*time.Second)
	defer cancel()
	var output []byte
	var err error
	if path, lookErr := exec.LookPath("tracepath"); lookErr == nil {
		output, err = exec.CommandContext(ctx, path, "-n", "-m", "18", spec.Target).CombinedOutput()
	} else if path, lookErr := exec.LookPath("traceroute"); lookErr == nil {
		output, err = exec.CommandContext(ctx, path, "-n", "-q", "1", "-w", "2", "-m", "20", spec.Target).CombinedOutput()
	} else {
		result.Error = "面板服务器没有安装 tracepath / traceroute"
		return
	}
	hops := parseHops(string(output))
	result.Detail = map[string]any{"hops": hops, "raw": clip(string(output), 6000)}
	if len(hops) == 0 {
		result.Error = "路由追踪没有结果：" + clip(strings.TrimSpace(string(output)), 200)
		if err != nil && result.Error == "" {
			result.Error = err.Error()
		}
		return
	}
	result.OK = true
	result.Latency = float64(len(hops))
}

// parseHops reads tracepath and traceroute output into hop, address, time.
func parseHops(output string) []map[string]any {
	hops := []map[string]any{}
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
		hop := map[string]any{"hop": number, "address": "*"}
		if len(fields) > 0 && fields[0] != "*" && !strings.HasPrefix(fields[0], "no") {
			hop["address"] = fields[0]
		}
		for index, field := range fields {
			if strings.HasSuffix(field, "ms") || index+1 < len(fields) && fields[index+1] == "ms" {
				if value, err := strconv.ParseFloat(strings.TrimSuffix(field, "ms"), 64); err == nil {
					hop["ms"] = value
					break
				}
			}
		}
		hops = append(hops, hop)
		last = number
	}
	return hops
}
