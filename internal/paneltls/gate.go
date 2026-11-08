package paneltls

import (
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// agentPath reports paths Agents and Agent installers use.
func agentPath(path string) bool {
	return strings.HasPrefix(path, "/agent/") || strings.HasPrefix(path, "/api/v8/agent/")
}

// Gate wraps the plain-HTTP listener: requests that already arrived over
// HTTPS (a trusted proxy) or from this machine pass; Agents pass unless the
// administrator blocked plain HTTP for them; browsers are sent to HTTPS.
func (m *Manager) Gate(next http.Handler, clientAddress func(*http.Request) string, isHTTPS func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if isHTTPS(request) {
			next.ServeHTTP(writer, request)
			return
		}
		if ip := net.ParseIP(clientAddress(request)); ip != nil && ip.IsLoopback() {
			next.ServeHTTP(writer, request)
			return
		}
		path := request.URL.Path
		settings := m.Settings()
		switch {
		case path == "/health" || path == "/ready" || path == "/metrics" || path == "/migration-proof":
			next.ServeHTTP(writer, request)
		case agentPath(path):
			if settings.BlockAgentHTTP && strings.HasPrefix(path, "/agent/v8/") {
				reject(writer, "此面板已禁止 Agent 使用明文 HTTP，请把 Agent 升级到当前版本（会自动切换到 HTTPS），或重新执行安装命令。Plain HTTP is disabled for Agents; upgrade the Agent or reinstall it with the current install command.")
				return
			}
			next.ServeHTTP(writer, request)
		case !settings.RedirectBrowsers:
			next.ServeHTTP(writer, request)
		case request.Method == http.MethodGet || request.Method == http.MethodHead:
			http.Redirect(writer, request, m.HTTPSURL(request.Host)+request.URL.RequestURI(), http.StatusPermanentRedirect)
		default:
			reject(writer, "请通过 HTTPS 访问面板："+m.HTTPSURL(request.Host)+" Use HTTPS.")
		}
	})
}

// Strict adds HSTS to HTTPS answers while a browser-trusted certificate is
// served. A self-signed certificate never gets it: HSTS would remove the
// browser's "continue anyway" choice and lock users out.
func (m *Manager) Strict(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.TLS != nil && m.Settings().RedirectBrowsers && !m.Info().SelfSigned {
			writer.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(writer, request)
	})
}

// HTTPSURL is the HTTPS address for a request's host.
func (m *Manager) HTTPSURL(hostHeader string) string {
	host := hostHeader
	if parsed, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = parsed
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	if m.Port == 443 {
		return "https://" + host
	}
	return "https://" + host + ":" + strconv.Itoa(m.Port)
}

func reject(writer http.ResponseWriter, message string) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": false, "message": message})
}

// Transports remembers whether each host's Agent last reported over HTTPS,
// so the panel can show how many still use plain HTTP.
type Transports struct {
	mu     sync.Mutex
	byHost map[string]transport
}

type transport struct {
	secure bool
	at     time.Time
}

func (t *Transports) Observe(hostID string, secure bool) {
	if hostID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byHost == nil {
		t.byHost = map[string]transport{}
	}
	t.byHost[hostID] = transport{secure: secure, at: time.Now()}
}

// Snapshot returns host ID -> "https" | "http" for Agents seen in the last
// ten minutes.
func (t *Transports) Snapshot() map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[string]string{}
	for host, value := range t.byHost {
		if time.Since(value.at) > 10*time.Minute {
			continue
		}
		if value.secure {
			out[host] = "https"
		} else {
			out[host] = "http"
		}
	}
	return out
}
