package web

import (
	"context"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/gitdeploy"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/license"
	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
)

func (s *Server) recordAudit(ctx context.Context, user auth.User, action, hostID, target, outcome, message string) {
	if s.services.Audit == nil {
		return
	}
	_ = s.services.Audit.Record(ctx, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome, Message: message})
	if s.services.LogCenter != nil {
		level := "info"
		if outcome == "failed" {
			level = "error"
		}
		_ = s.services.LogCenter.Record(ctx, logcenter.Entry{Source: "user", Level: level, UserID: user.ID, HostID: hostID, Message: action + ": " + message})
	}
}

func (s *Server) validateLicenseCapacity(ctx context.Context, agents, users int) error {
	// The licence file (internal/license) only limits when it sets limits;
	// the free edition has none.
	if s.services.Settings == nil {
		return nil
	}
	return (&license.Files{Store: s.services.Settings}).Capacity(ctx, agents, users)
}

// hostAPI keeps every host mutation on the Go control plane. It deliberately
// accepts credential references only; secrets have their own encrypted service.

func writeHostJSON(writer http.ResponseWriter, status int, body any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
}

func (s *Server) health(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	checks := map[string]bool{"database": s.services.Database != nil, "mcp": s.services.MCPRegistry != nil && s.services.MCP != nil && s.services.MCPRegistry.InitializationError() == nil}
	if checks["database"] {
		ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		checks["database"] = s.services.Database.PingContext(ctx) == nil
		cancel()
	}
	// B7-01: anyone on the internet could read the commit, version and
	// every contract hash. Outside callers (the client, agents, the connection
	// banner) only look at the status code; the full build identity stays
	// available on this machine for the watchdog and deploy checks.
	if host, _, err := net.SplitHostPort(request.RemoteAddr); err != nil || !net.ParseIP(host).IsLoopback() {
		status := "ok"
		if !checks["database"] {
			status = "degraded"
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"status": status, "time": time.Now().UTC().Format(time.RFC3339Nano)})
		return
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"status": "ok", "version": s.runtimeMeta.ServerVersion, "productVersion": s.runtimeMeta.ProductVersion, "commit": s.runtimeMeta.BuildCommit, "contract": s.runtimeMeta.APIContractHash, "apiVersionHash": s.runtimeMeta.APIVersionHash, "schemaHash": s.runtimeMeta.SchemaHash, "pluginHash": s.runtimeMeta.PluginHash, "v8ContractHash": s.runtimeMeta.V8ContractHash, "mcpContract": s.currentMCPContractHash(), "providerCapabilityHash": s.currentProviderCapabilityHash(), "frontend": s.runtimeMeta.FrontendHash, "schemaVersion": s.runtimeMeta.DatabaseSchemaVersion, "checks": checks, "dbCompat": postgres.CompatHealth(), "time": time.Now().UTC().Format(time.RFC3339Nano)})
}

// ready reports whether the V4 runtime dependencies needed by the formal
// HTTP/WS surface are configured and the backing database accepts a ping.
// Transport TLS is intentionally not part of readiness.
func (s *Server) ready(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	checks := map[string]bool{
		"database":                     s.services.Database != nil,
		"auth_session":                 s.services.Auth != nil && s.services.Database != nil,
		"agent":                        s.services.Agents != nil && s.services.AgentTunnel != nil && s.services.AgentSessions != nil,
		"monitoring":                   s.services.Monitor != nil,
		"transfer":                     s.services.Transfers != nil,
		"remote_desktop":               s.services.RemoteDesktop != nil,
		"frontend_manifest":            s.frontendManifestOK && s.runtimeMeta.FrontendHash != "",
		"contract_hash":                s.runtimeMeta.APIContractHash != "",
		"backend_version":              strings.TrimSpace(s.runtimeMeta.ServerVersion) != "",
		"frontend_version":             strings.TrimSpace(s.runtimeMeta.FrontendVersion) != "" && s.runtimeMeta.FrontendVersion == s.runtimeMeta.ServerVersion,
		"feature_manifest":             strings.TrimSpace(s.runtimeMeta.FeatureManifestHash) != "",
		"agent_protocol":               strings.TrimSpace(s.runtimeMeta.AgentProtocolVersion) != "",
		"schema_compatible":            s.runtimeMeta.DatabaseSchemaVersion == runtimecontract.CurrentSchemaVersion,
		"mcp":                          s.services.MCPRegistry != nil && s.services.MCP != nil && s.services.MCPRegistry.InitializationError() == nil,
		"ai":                           s.services.AI == nil || s.services.AI.Ready() == nil,
		"backup":                       s.services.BackupCenter == nil || s.services.BackupCenter.Ready() == nil,
		"provider_capability_contract": s.services.AI == nil || strings.TrimSpace(s.currentProviderCapabilityHash()) != "",
	}
	if checks["database"] {
		ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		checks["database"] = s.services.Database.PingContext(ctx) == nil
		cancel()
		checks["auth_session"] = checks["database"] && s.services.Auth != nil
	}
	ready := true
	for _, ok := range checks {
		ready = ready && ok
	}
	status := http.StatusOK
	state := "ready"
	if !ready {
		status = http.StatusServiceUnavailable
		state = "not_ready"
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]any{"status": state, "version": s.runtimeMeta.ServerVersion, "commit": s.runtimeMeta.BuildCommit, "contract": s.runtimeMeta.APIContractHash, "apiVersionHash": s.runtimeMeta.APIVersionHash, "schemaHash": s.runtimeMeta.SchemaHash, "pluginHash": s.runtimeMeta.PluginHash, "v8ContractHash": s.runtimeMeta.V8ContractHash, "mcpContract": s.currentMCPContractHash(), "providerCapabilityHash": s.currentProviderCapabilityHash(), "frontend": s.runtimeMeta.FrontendHash, "schemaVersion": s.runtimeMeta.DatabaseSchemaVersion, "checks": checks, "time": time.Now().UTC().Format(time.RFC3339Nano)})
}

// migrationProof answers a migration watcher's nonce, only on a panel that
// was restored from the migration backup on another machine.
func (s *Server) migrationProof(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.PanelMigration == nil {
		http.NotFound(writer, request)
		return
	}
	proof, ok := s.services.PanelMigration.Answer(request.Context(), request.URL.Query().Get("nonce"))
	if !ok {
		http.NotFound(writer, request)
		return
	}
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = writer.Write([]byte(proof))
}

type monitoringHistorian interface {
	History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
}

func monitorErrorStatus(err error) (int, string) {
	if errors.Is(err, hosts.ErrDenied) {
		return http.StatusForbidden, "host access denied"
	}
	if errors.Is(err, remote.ErrAgentChannelRequired) {
		return http.StatusConflict, "host requires agent channel"
	}
	if errors.Is(err, remote.ErrTimeout) {
		return http.StatusGatewayTimeout, "monitoring timed out"
	}
	return http.StatusBadGateway, "monitoring unavailable"
}

func writeAPIError(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": false, "message": message})
}
func (s *Server) home(writer http.ResponseWriter, request *http.Request) {
	http.Redirect(writer, request, "/servers", http.StatusFound)
}

// revalidatingFileServer serves a directory but forces browsers to revalidate
// every request (Cache-Control: no-cache) so a redeploy never leaves clients on
// stale JS/CSS. ETag/Last-Modified still make revalidation cheap.
func revalidatingFileServer(dir string) http.Handler {
	files := http.Dir(dir)
	fs := withGzip(files, http.FileServer(files))
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Cache-Control", "no-cache")
		fs.ServeHTTP(writer, request)
	})
}

// The web app manifest (frontend/public/manifest.webmanifest) is served from
// the static tree; Go's built-in table does not know the extension.
func init() {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

func revalidatingFSFileServer(filesystem fs.FS) http.Handler {
	files := http.FS(filesystem)
	fsHandler := withGzip(files, http.FileServer(files))
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Cache-Control", "no-cache")
		fsHandler.ServeHTTP(writer, request)
	})
}

func ValidateStaticDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("static directory is not a directory")
	}
	return nil
}

// metricsAccessGuard exposes host inventory metrics only to a local scraper
// (the managed Prometheus) or to a caller presenting PANEL_V8_METRICS_TOKEN.
// The socket peer is used, never forwarded headers, so a proxy cannot widen it.
// A loopback peer that carries forwarding headers is a local reverse proxy
// (nginx on the plain HTTP port) relaying an outside caller, so it needs the
// token like any remote caller.
func metricsAccessGuard(next http.Handler, token string) http.Handler {
	token = strings.TrimSpace(token)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		host, _, err := net.SplitHostPort(request.RemoteAddr)
		if err != nil {
			host = request.RemoteAddr
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() && !proxied(request) {
			next.ServeHTTP(writer, request)
			return
		}
		presented := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
		if token != "" && subtle.ConstantTimeCompare([]byte(presented), []byte(token)) == 1 {
			next.ServeHTTP(writer, request)
			return
		}
		writer.Header().Set("WWW-Authenticate", `Bearer realm="server-panel-metrics"`)
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
	})
}

// BackupCenter exposes the backup service the server built, for the AI tools.
func (s *Server) BackupCenter() *backupcenter.Service {
	if s == nil {
		return nil
	}
	return s.services.BackupCenter
}

// probeHeartbeatPush receives passive push heartbeats (/probe/heartbeat/<token>).
func (s *Server) probeHeartbeatPush(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodPost && request.Method != http.MethodHead {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.services.Probe == nil {
		http.NotFound(writer, request)
		return
	}
	token := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/probe/heartbeat/"), "/")
	msg := request.URL.Query().Get("msg")
	check, err := s.services.Probe.RecordHeartbeat(request.Context(), token, request.RemoteAddr, msg)
	if err != nil {
		if errors.Is(err, probe.ErrNotFound) {
			http.NotFound(writer, request)
			return
		}
		http.Error(writer, "heartbeat error", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(writer).Encode(map[string]any{
		"success":    true,
		"checkId":    check.ID,
		"name":       check.Name,
		"receivedAt": time.Now().UTC().Format(time.RFC3339),
	})
}

// probeStatusPage serves a public probe status page (/status/<token>),
// plus /status/<token>/badge.svg and /status/<token>/summary.json.
func (s *Server) probeStatusPage(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.services.Probe == nil {
		http.NotFound(writer, request)
		return
	}
	rest := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/status/"), "/")
	if token, ok := strings.CutSuffix(rest, "/badge.svg"); ok {
		s.renderStatusBadge(writer, request, token)
		return
	}
	if token, ok := strings.CutSuffix(rest, "/summary.json"); ok {
		s.renderStatusSummaryJSON(writer, request, token)
		return
	}
	s.renderStatusPage(writer, request, rest)
}

func (s *Server) renderStatusBadge(writer http.ResponseWriter, request *http.Request, token string) {
	svg, err := s.services.Probe.RenderBadgeSVG(request.Context(), token)
	if err != nil {
		if errors.Is(err, probe.ErrNotFound) {
			http.NotFound(writer, request)
			return
		}
		http.Error(writer, "badge unavailable", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache, max-age=30")
	_, _ = writer.Write(svg)
}

func (s *Server) renderStatusSummaryJSON(writer http.ResponseWriter, request *http.Request, token string) {
	summary, err := s.services.Probe.PublicSummary(request.Context(), token)
	if err != nil {
		if errors.Is(err, probe.ErrNotFound) {
			http.NotFound(writer, request)
			return
		}
		http.Error(writer, "summary unavailable", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache, max-age=30")
	_ = json.NewEncoder(writer).Encode(summary)
}

// statusDomain serves a status page on its own domain at "/"; any other path
// on that host is not found, so the domain never reaches the panel.
func (s *Server) statusDomain(writer http.ResponseWriter, request *http.Request) bool {
	if s.services.Probe == nil {
		return false
	}
	token, ok := s.services.Probe.TokenForHost(request.Context(), request.Host)
	if !ok {
		return false
	}
	switch {
	case request.URL.Path == "/badge.svg" && (request.Method == http.MethodGet || request.Method == http.MethodHead):
		s.renderStatusBadge(writer, request, token)
	case request.URL.Path == "/summary.json" && (request.Method == http.MethodGet || request.Method == http.MethodHead):
		s.renderStatusSummaryJSON(writer, request, token)
	case request.URL.Path != "/" && request.URL.Path != "/index.html":
		http.NotFound(writer, request)
	case request.Method != http.MethodGet && request.Method != http.MethodHead:
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
	default:
		s.renderStatusPage(writer, request, token)
	}
	return true
}

func (s *Server) renderStatusPage(writer http.ResponseWriter, request *http.Request, token string) {
	page, err := s.services.Probe.RenderStatus(request.Context(), token)
	if err != nil {
		if errors.Is(err, probe.ErrNotFound) {
			http.NotFound(writer, request)
			return
		}
		log.Printf("probe status page: %v", err)
		http.Error(writer, "status page unavailable", http.StatusInternalServerError)
		return
	}
	header := writer.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	_, _ = writer.Write(page)
}

// deployWebhook starts a Git deploy for a verified push notification.
func (s *Server) deployWebhook(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	appID := strings.Trim(strings.TrimPrefix(request.URL.Path, "/hooks/deploy/"), "/")
	if s.services.GitDeploy == nil || appID == "" || strings.Contains(appID, "/") {
		http.NotFound(writer, request)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 1<<20))
	if err != nil {
		http.Error(writer, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	run, started, err := s.services.GitDeploy.Webhook(request.Context(), appID, request.Header.Get, request.URL.Query().Get, body)
	writer.Header().Set("Content-Type", "application/json")
	switch {
	case errors.Is(err, gitdeploy.ErrNotFound), errors.Is(err, gitdeploy.ErrDenied):
		// The same answer for both, so app ids cannot be probed.
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte(`{"success":false,"message":"forbidden"}` + "\n"))
	case errors.Is(err, gitdeploy.ErrBusy):
		writer.WriteHeader(http.StatusConflict)
		_, _ = writer.Write([]byte(`{"success":false,"message":"a deploy is already running"}` + "\n"))
	case err != nil:
		log.Printf("deploy webhook %s: %v", appID, err)
		writer.WriteHeader(http.StatusInternalServerError)
		_, _ = writer.Write([]byte(`{"success":false,"message":"deploy failed to start"}` + "\n"))
	case !started:
		_, _ = writer.Write([]byte(`{"success":true,"started":false,"message":"ignored: not a push to the deploy branch"}` + "\n"))
	default:
		_, _ = writer.Write([]byte(`{"success":true,"started":true,"runId":"` + run.ID + `"}` + "\n"))
	}
}

// certificateSHA1 is the Windows thumbprint of the first certificate in pem.
func certificateSHA1(pemText string) string {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return ""
	}
	sum := sha1.Sum(block.Bytes) //nolint:gosec // Windows certificate thumbprints are SHA-1 by definition
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// StartNotificationDelivery binds persistent notification delivery to the process lifecycle.
func (s *Server) StartNotificationDelivery(ctx context.Context) {
	if s != nil && s.services.NotifyChannels != nil {
		s.services.NotifyChannels.Start(ctx)
	}
	if s != nil && s.panelHTTPS != nil {
		s.panelHTTPS.StartCertificateCheck(ctx)
	}
	s.startAuditChainCheck(ctx)
}

// proxied reports whether a request was relayed by a reverse proxy.
func proxied(request *http.Request) bool {
	for _, name := range []string{"X-Forwarded-For", "X-Real-Ip", "Forwarded", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if request.Header.Get(name) != "" {
			return true
		}
	}
	return false
}
