package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gorilla/websocket"
	"golang.org/x/net/http2"
)

// Extended probe protocols (Stage 1) and forensics/percentile helpers (Stage 2):
// - KindWebSocket ("ws"): ws:// / wss:// handshake + optional message echo & keyword check
// - KindUDP ("udp"): UDP reachability & round-trip latency
// - KindGRPC ("grpc"): gRPC Health Checking Protocol (grpc.health.v1.Health/Check)
// - KindDomain ("domain"): RDAP domain registration expiry check
// - KindHeartbeat ("heartbeat"): passive push monitor evaluated on schedule

const (
	KindWebSocket = "ws"
	KindUDP       = "udp"
	KindGRPC      = "grpc"
	KindDomain    = "domain"
	KindHeartbeat = "heartbeat"
)

func panelWebSocket(ctx context.Context, spec Spec, result *Result) {
	headers := http.Header{}
	headers.Set("User-Agent", "ServerPanel-Probe/1.0")
	for _, line := range spec.Headers {
		if name, val, ok := strings.Cut(line, ":"); ok {
			headers.Add(strings.TrimSpace(name), strings.TrimSpace(val))
		}
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: time.Duration(spec.Timeout) * time.Second,
		TLSClientConfig:  &tls.Config{InsecureSkipVerify: spec.InsecureSkipVerify}, //nolint:gosec // explicit per-check option
		NetDialContext:   newDialer(ctx, time.Duration(spec.Timeout)*time.Second).DialContext,
	}
	start := time.Now()
	conn, resp, err := dialer.DialContext(ctx, spec.Target, headers)
	result.Latency = ms(time.Since(start))
	if resp != nil {
		result.Code = resp.StatusCode
	}
	if err != nil {
		result.Error = friendlyNetError(err)
		return
	}
	defer conn.Close()
	detail := map[string]any{
		"handshakeMs": result.Latency,
		"remote":      conn.RemoteAddr().String(),
	}
	if spec.Body != "" {
		_ = conn.SetWriteDeadline(time.Now().Add(time.Duration(spec.Timeout) * time.Second))
		if err := conn.WriteMessage(websocket.TextMessage, []byte(spec.Body)); err != nil {
			result.Error = "WebSocket 发送探针消息失败：" + clip(err.Error(), 140)
			result.Detail = detail
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, reply, rerr := conn.ReadMessage()
		if rerr != nil {
			result.Error = "WebSocket 未收到响应消息：" + clip(rerr.Error(), 140)
			result.Detail = detail
			return
		}
		replyText := printableClip(reply, 256)
		detail["reply"] = replyText
		if spec.Keyword != "" {
			found := strings.Contains(string(reply), spec.Keyword)
			if found && spec.KeywordAbsent {
				result.Error = "WebSocket 响应出现了不应出现的关键字「" + spec.Keyword + "」"
				result.Detail = detail
				return
			}
			if !found && !spec.KeywordAbsent {
				result.Error = "WebSocket 响应未包含关键字「" + spec.Keyword + "」"
				result.Detail = detail
				return
			}
		}
	}
	result.Detail = detail
	result.OK = true
}

func panelUDP(ctx context.Context, spec Spec, result *Result) {
	dialer := newDialer(ctx, time.Duration(spec.Timeout)*time.Second)
	start := time.Now()
	conn, err := dialer.DialContext(ctx, "udp", net.JoinHostPort(spec.Target, strconv.Itoa(spec.Port)))
	if err != nil {
		result.Latency = ms(time.Since(start))
		result.Error = friendlyNetError(err)
		return
	}
	defer conn.Close()
	payload := []byte(spec.Body)
	if len(payload) == 0 {
		payload = []byte{0x00}
	}
	_ = conn.SetDeadline(time.Now().Add(time.Duration(spec.Timeout) * time.Second))
	if _, err := conn.Write(payload); err != nil {
		result.Latency = ms(time.Since(start))
		result.Error = friendlyNetError(err)
		return
	}
	buf := make([]byte, 512)
	_ = conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	n, rerr := conn.Read(buf)
	result.Latency = ms(time.Since(start))
	detail := map[string]any{"remote": conn.RemoteAddr().String()}
	if rerr != nil {
		// ICMP port unreachable surfaces as connection refused on connected UDP sockets.
		if strings.Contains(strings.ToLower(rerr.Error()), "refused") {
			result.Error = "UDP 端口不可达（connection refused）"
			result.Detail = detail
			return
		}
		// Timeout with no ICMP unreachable means open|filtered for stateless UDP.
		detail["note"] = "no reply (open|filtered)"
	} else {
		detail["replyBytes"] = n
		if spec.Keyword != "" && !bytes.Contains(buf[:n], []byte(spec.Keyword)) {
			result.Error = "UDP 响应未包含关键字「" + spec.Keyword + "」"
			result.Detail = detail
			return
		}
	}
	result.Detail = detail
	result.OK = true
}

func panelGRPC(ctx context.Context, spec Spec, result *Result) {
	// Standard gRPC Health Checking Protocol: HTTP/2 POST /grpc.health.v1.Health/Check
	// with 5-byte gRPC frame header (compressed=0, length=0) for empty HealthCheckRequest.
	target := spec.Target
	useTLS := true
	if strings.HasPrefix(strings.ToLower(target), "http://") {
		useTLS = false
	}
	if !strings.Contains(target, "://") {
		target = "https://" + target
	}
	u, err := url.Parse(target)
	if err != nil {
		result.Error = err.Error()
		return
	}
	hostPort := u.Host
	if u.Port() == "" {
		port := spec.Port
		if port <= 0 {
			if useTLS {
				port = 443
			} else {
				port = 50051
			}
		}
		hostPort = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
	}
	endpoint := fmt.Sprintf("%s://%s/grpc.health.v1.Health/Check", u.Scheme, hostPort)
	var transport http.RoundTripper
	netDialer := newDialer(ctx, time.Duration(spec.Timeout)*time.Second)
	if useTLS {
		transport = &http2.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: spec.InsecureSkipVerify, //nolint:gosec // explicit per-check option
				NextProtos:         []string{"h2"},
			},
			DialTLSContext: func(dctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error) {
				raw, derr := netDialer.DialContext(dctx, network, addr)
				if derr != nil {
					return nil, derr
				}
				tlsConn := tls.Client(raw, cfg)
				if herr := tlsConn.HandshakeContext(dctx); herr != nil {
					_ = raw.Close()
					return nil, herr
				}
				return tlsConn, nil
			},
		}
	} else {
		transport = &http2.Transport{
			AllowHTTP: true,
			DialTLSContext: func(dctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
				return netDialer.DialContext(dctx, network, addr)
			},
		}
	}
	client := &http.Client{Transport: transport, Timeout: time.Duration(spec.Timeout) * time.Second}
	frame := []byte{0, 0, 0, 0, 0} // empty HealthCheckRequest
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(frame))
	if err != nil {
		result.Error = err.Error()
		return
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("TE", "trailers")
	start := time.Now()
	resp, err := client.Do(req)
	result.Latency = ms(time.Since(start))
	if err != nil {
		result.Error = friendlyNetError(err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
	result.Code = resp.StatusCode
	grpcStatus := resp.Trailer.Get("Grpc-Status")
	if grpcStatus == "" {
		grpcStatus = resp.Header.Get("Grpc-Status")
	}
	result.Detail = map[string]any{
		"protocol":   resp.Proto,
		"grpcStatus": grpcStatus,
		"endpoint":   endpoint,
	}
	if resp.StatusCode == http.StatusOK && (grpcStatus == "" || grpcStatus == "0") {
		result.OK = true
		return
	}
	result.Error = fmt.Sprintf("gRPC 健康检查失败（HTTP %d, grpc-status=%s）", resp.StatusCode, grpcStatus)
}

var rdapBaseURL = "https://rdap.org/domain/"

func panelDomainRDAP(ctx context.Context, spec Spec, result *Result) {
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(spec.Target), "."))
	client := &http.Client{Timeout: time.Duration(spec.Timeout) * time.Second}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rdapBaseURL+url.PathEscape(domain), nil)
	if err != nil {
		result.Error = err.Error()
		return
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	req.Header.Set("User-Agent", "ServerPanel-Probe/1.0")
	resp, err := client.Do(req)
	result.Latency = ms(time.Since(start))
	if err != nil {
		result.Error = friendlyNetError(err)
		return
	}
	defer resp.Body.Close()
	result.Code = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		result.Error = fmt.Sprintf("RDAP 查询返回 HTTP %d", resp.StatusCode)
		return
	}
	var payload struct {
		LDHName string   `json:"ldhName"`
		Status  []string `json:"status"`
		Events  []struct {
			EventAction string `json:"eventAction"`
			EventDate   string `json:"eventDate"`
		} `json:"events"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&payload); err != nil {
		result.Error = "RDAP 响应解析失败：" + clip(err.Error(), 120)
		return
	}
	detail := map[string]any{"domain": domain, "status": payload.Status}
	var expiresAt time.Time
	for _, ev := range payload.Events {
		if strings.EqualFold(ev.EventAction, "expiration") {
			if t, perr := time.Parse(time.RFC3339, ev.EventDate); perr == nil {
				expiresAt = t.UTC()
			}
		}
	}
	if !expiresAt.IsZero() {
		days := int(time.Until(expiresAt).Hours() / 24)
		detail["domainExpires"] = expiresAt.Format(time.RFC3339)
		detail["domainDays"] = days
		result.CertDays = &days // reuse expiry alert machinery
		if days <= 0 {
			result.Error = "域名已过期"
			result.Detail = detail
			return
		}
	}
	result.Detail = detail
	result.OK = true
}

// captureFailureSnippet produces a sanitized forensic snapshot for failed HTTP probes.
func captureFailureSnippet(statusCode int, headers http.Header, body []byte) string {
	var b strings.Builder
	fmt.Fprintf(&b, "HTTP %d\n", statusCode)
	for _, key := range []string{"Content-Type", "Server", "X-Request-Id", "Location", "CF-Ray"} {
		if val := headers.Get(key); val != "" {
			fmt.Fprintf(&b, "%s: %s\n", key, clip(val, 120))
		}
	}
	if len(body) > 0 {
		b.WriteString("\n")
		b.WriteString(printableClip(body, 512))
	}
	return b.String()
}

func printableClip(data []byte, maxLen int) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || (unicode.IsPrint(r) && r != unicode.ReplacementChar) {
			return r
		}
		return -1
	}, string(data))
	return clip(strings.TrimSpace(cleaned), maxLen)
}
