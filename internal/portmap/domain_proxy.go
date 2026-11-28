package portmap

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var domainLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

func normalizeDomains(raw []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		d := strings.ToLower(strings.TrimSpace(item))
		d = strings.TrimSuffix(d, ".")
		if d == "" {
			continue
		}
		if len(d) > 253 || !domainLabelRe.MatchString(d) {
			return nil, fmt.Errorf("%w: invalid domain %q", ErrInvalid, item)
		}
		// The proxy answers before the panel's own routes: an IP address or
		// localhost as a "domain" would hand the panel's own address, login
		// page included, to the tunnel target.
		if net.ParseIP(d) != nil || d == "localhost" || strings.HasSuffix(d, ".localhost") {
			return nil, fmt.Errorf("%w: %q is an address, not a domain name; domain mode needs a real domain name", ErrInvalid, item)
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: domain mode requires at least one domain", ErrInvalid)
	}
	return out, nil
}

func stripHostPort(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		return strings.Trim(h, "[]")
	}
	return strings.Trim(host, "[]")
}

// MatchDomain looks up an active, non-expired domain-mode rule matching host.
func (s *Service) MatchDomain(host string) *runtime {
	if s == nil {
		return nil
	}
	clean := stripHostPort(host)
	if clean == "" {
		return nil
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.rules {
		item.mu.Lock()
		match := false
		if item.rule.Mode == "domain" && item.rule.Enabled && !item.revoked {
			if item.rule.ExpiresAt == nil || !now.After(*item.rule.ExpiresAt) {
				for _, d := range item.rule.Domains {
					if d == clean {
						match = true
						break
					}
				}
			}
		}
		item.mu.Unlock()
		if match {
			return item
		}
	}
	return nil
}

func requestClientIP(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	remote, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err == nil {
		remote = remote.Unmap()
		// Trust X-Forwarded-For only when arriving via loopback/private reverse proxy.
		if remote.IsLoopback() || remote.IsPrivate() {
			if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
				first := strings.TrimSpace(strings.Split(xff, ",")[0])
				if parsed, perr := netip.ParseAddr(strings.Trim(first, "[]")); perr == nil {
					return parsed.Unmap()
				}
			}
			if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
				if parsed, perr := netip.ParseAddr(strings.Trim(xri, "[]")); perr == nil {
					return parsed.Unmap()
				}
			}
		}
		return remote
	}
	return netip.Addr{}
}

// ServeDomainHTTP intercepts incoming HTTP requests whose Host header matches
// a domain-mode intranet tunnel rule and proxies them through the managed host
// (Agent tunnel or SSH direct-tcpip). Returns true if handled.
func (s *Service) ServeDomainHTTP(w http.ResponseWriter, r *http.Request) bool {
	item := s.MatchDomain(r.Host)
	if item == nil {
		return false
	}

	// Clear panel-imposed frame/CSP headers so the proxied web app controls its own.
	w.Header().Del("X-Frame-Options")
	w.Header().Del("Content-Security-Policy")
	w.Header().Del("Referrer-Policy")

	clientIP := requestClientIP(r)
	clientIPStr := clientIP.String()
	if !clientIP.IsValid() {
		clientIPStr = r.RemoteAddr
	}
	if !clientIP.IsValid() || !s.allowedAddr(item, clientIP) {
		item.rejected.Add(1)
		item.recordEvent(clientIPStr, "rejected", "domain access denied by allowFrom")
		http.Error(w, "403 Forbidden: source IP not in tunnel allowlist", http.StatusForbidden)
		return true
	}

	item.mu.Lock()
	rule := item.rule
	item.mu.Unlock()

	if rule.AuthMode == "basic" && rule.BasicUser != "" {
		u, p, ok := r.BasicAuth()
		uOK := subtle.ConstantTimeCompare([]byte(u), []byte(rule.BasicUser)) == 1
		pOK := subtle.ConstantTimeCompare([]byte(p), []byte(rule.BasicPass)) == 1
		if !ok || !uOK || !pOK {
			item.rejected.Add(1)
			item.recordEvent(clientIPStr, "rejected", "basic auth failed")
			w.Header().Set("WWW-Authenticate", `Basic realm="Intranet Tunnel"`)
			http.Error(w, "401 Unauthorized", http.StatusUnauthorized)
			return true
		}
	}

	actor, err := s.mappingUser(r.Context(), rule.CreatedBy)
	if err != nil {
		item.recordEvent(clientIPStr, "error", err.Error())
		writeDomain502(w, rule.Name, err.Error())
		return true
	}
	host, err := s.Hosts.AuthorizeHost(actor, rule.HostID)
	if err != nil {
		item.recordEvent(clientIPStr, "error", err.Error())
		writeDomain502(w, rule.Name, "host unavailable or unauthorized")
		return true
	}

	item.total.Add(1)
	item.active.Add(1)
	defer item.active.Add(-1)
	now := time.Now().UTC()
	item.mu.Lock()
	item.lastAt = &now
	item.mu.Unlock()
	item.recordEvent(clientIPStr, "accepted", r.Method+" "+r.URL.Path)

	scheme := "http"
	if strings.EqualFold(rule.TargetScheme, "https") {
		scheme = "https"
	}
	targetURL := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(rule.TargetHost, strconv.Itoa(rule.TargetPort)),
	}

	bucket := newTokenBucket(rule.RateLimitKbps)
	if r.Body != nil {
		r.Body = &countingReadCloser{
			ctx:    r.Context(),
			rc:     r.Body,
			bucket: bucket,
			onRead: func(n int) { item.in.Add(int64(n)) },
		}
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return s.dial(ctx, item, host)
		},
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: rule.SkipTLSVerify, //nolint:gosec // explicit per-rule option for self-signed LAN services
		},
		ForceAttemptHTTP2: false,
	}
	defer transport.CloseIdleConnections()

	preserveHost := rule.PreserveHost == nil || *rule.PreserveHost
	origHost := r.Host
	origProto := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		origProto = "https"
	}

	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: 100 * time.Millisecond, // SSE & streaming support
		Director: func(req *http.Request) {
			req.URL.Scheme = targetURL.Scheme
			req.URL.Host = targetURL.Host
			if preserveHost {
				req.Host = origHost
			} else {
				req.Host = targetURL.Host
			}
			req.Header.Set("X-Forwarded-Host", origHost)
			req.Header.Set("X-Forwarded-Proto", origProto)
			if clientIP.IsValid() {
				req.Header.Set("X-Forwarded-For", clientIPStr)
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
			if errors.Is(proxyErr, context.Canceled) {
				return
			}
			item.mu.Lock()
			item.lastError = proxyErr.Error()
			item.mu.Unlock()
			item.recordEvent(clientIPStr, "error", proxyErr.Error())
			writeDomain502(rw, rule.Name, proxyErr.Error())
		},
	}

	cw := &countingResponseWriter{
		ResponseWriter: w,
		onWrite:        func(n int) { item.out.Add(int64(n)) },
	}
	proxy.ServeHTTP(cw, r)
	return true
}

func writeDomain502(w http.ResponseWriter, name, reason string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>502 - 隧道目标不可达</title><style>body{font-family:system-ui,-apple-system,sans-serif;background:#0f172a;color:#e2e8f0;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0}main{max-width:480px;background:#1e293b;border:1px solid #334155;border-radius:12px;padding:24px}h1{margin:0 0 8px;font-size:18px;color:#f87171}p{margin:8px 0;font-size:14px;color:#cbd5e1;line-height:1.5}code{display:block;margin-top:12px;padding:10px;border-radius:8px;background:#0f172a;color:#fca5a5;font-size:12px;word-break:break-all}</style></head><body><main><h1>502 Bad Gateway · 内网服务暂不可达</h1><p>隧道映射 <strong>%s</strong> 无法连接到内网目标服务，请检查 Agent 是否在线以及目标端口是否正在监听。</p><code>%s</code></main></body></html>`,
		html.EscapeString(name), html.EscapeString(reason))
}

// BuildNginxWildcardConfig generates an OpenResty/Nginx wildcard reverse-proxy
// server block that forwards *.panelDomain to the panel's HTTP listener while
// preserving Host and WebSocket Upgrade headers.
func BuildNginxWildcardConfig(panelDomain, panelUpstream string) string {
	d := stripHostPort(panelDomain)
	if d == "" {
		d = "panel.example.com"
	}
	up := strings.TrimSpace(panelUpstream)
	if up == "" {
		up = "http://127.0.0.1:8080"
	}
	return fmt.Sprintf(`server {
    listen 80;
    server_name *.%s;

    location / {
        proxy_pass %s;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
    }
}`, d, up)
}

type countingReadCloser struct {
	ctx    context.Context
	rc     io.ReadCloser
	bucket *tokenBucket
	onRead func(int)
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.rc.Read(p)
	if n > 0 {
		c.onRead(n)
		if c.bucket != nil {
			if werr := c.bucket.wait(c.ctx, n); werr != nil {
				return n, werr
			}
		}
	}
	return n, err
}

func (c *countingReadCloser) Close() error { return c.rc.Close() }

type countingResponseWriter struct {
	http.ResponseWriter
	onWrite func(int)
}

func (w *countingResponseWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	if n > 0 {
		w.onWrite(n)
	}
	return n, err
}

func (w *countingResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *countingResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijack not supported")
}
