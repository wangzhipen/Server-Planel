// Package web renders V4 pages from server-owned authentication and Host state.
package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

const sessionCookie = "panel_v4_session"

type Services struct {
	Database            *sql.DB
	Auth                *auth.Service
	Credentials         *credentials.Resolver
	SSH                 *remote.SSHClient
	HostKey             ssh.HostKeyCallback
	Hosts               *hosts.AccessResolver
	HostManager         *hosts.Service
	Dashboard           *dashboard.Service
	Operations          *hostoperations.Service
	Audit               *audit.Service
	StaticDir           string
	LegacyRoot          string
	ProxyPolicy         TrustedProxyPolicy
	Monitor             monitoringCollector
	Terminal            http.Handler
	DirectFiles         http.Handler
	Agents              *agent.Repository
	AgentTunnel         *agenttunnel.Manager
	AgentSessions       *agentsession.Manager
	Transfers           *transfer.Service
	TransferCoordinator *transfer.Coordinator
	RemoteDesktop       *remote.RemoteDesktopService
	Software            *software.Service
	Alerts              *alerts.Service
	Settings            *settings.Service
	AI                  *ai.Service
}

type monitoringCollector interface {
	Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
}
type Server struct {
	services               Services
	mux                    *http.ServeMux
	shell                  *template.Template
	monitorShell           *template.Template
	terminalShell          *template.Template
	filesShell             *template.Template
	desktopShell           *template.Template
	legacyShell            *template.Template
	serversPage            *template.Template
	uploadShell            *template.Template
	uploadUnavailableShell *template.Template
	dashboardShell         *template.Template
	operationsShell        *template.Template
	softwareShell          *template.Template
	alertsShell            *template.Template
	settingsShell          *template.Template
	auditShell             *template.Template
}

func NewServer(services Services) *Server {
	server := &Server{services: services, mux: http.NewServeMux(), shell: template.Must(template.New("shell").Parse(shellTemplatePhase21)), monitorShell: template.Must(template.New("monitor").Parse(monitoringTemplatePhase21Fixed)), terminalShell: template.Must(template.New("terminal").Parse(terminalTemplateClean)), filesShell: template.Must(template.New("files").Parse(filesTemplate)), desktopShell: template.Must(template.New("desktop").Parse(productionRemoteDesktopContent)), legacyShell: template.Must(template.New("production-layout").Parse(productionLayout)), serversPage: template.Must(template.New("production-servers").Parse(productionServersContentV2)), uploadShell: template.Must(template.New("production-upload").Parse(productionUploadContent)), uploadUnavailableShell: template.Must(template.New("production-upload-unavailable").Parse(productionUploadUnavailableContent)), dashboardShell: template.Must(template.New("production-dashboard").Parse(productionDashboardContent)), operationsShell: template.Must(template.New("production-operations").Parse(productionOperationsContent)), softwareShell: template.Must(template.New("production-software").Parse(productionSoftwareContent)), alertsShell: template.Must(template.New("production-alerts").Parse(productionAlertsContent)), settingsShell: template.Must(template.New("production-settings").Parse(productionSettingsContent)), auditShell: template.Must(template.New("production-audit").Parse(productionAuditContent))}
	server.routes()
	return server
}
func (s *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	s.mux.ServeHTTP(writer, request)
}
func (s *Server) routes() {
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir(s.services.StaticDir))))
	if strings.TrimSpace(s.services.LegacyRoot) != "" {
		// The legacy shell only consumes its CSS. Keep the configurable root
		// from becoming a static project-root or legacy business-code mount.
		prefix := "/legacy/css/"
		directory := filepath.Join(s.services.LegacyRoot, "css")
		s.mux.Handle(prefix, http.StripPrefix(prefix, http.FileServer(http.Dir(directory))))
	}
	// Do not let other legacy-looking paths fall through to the application
	// root handler. This also makes the static boundary explicit to callers.
	s.mux.HandleFunc("/legacy/", http.NotFound)
	s.mux.HandleFunc("/", s.home)
	s.mux.HandleFunc("/health", s.health)
	s.mux.HandleFunc("/ready", s.ready)
	s.mux.HandleFunc("/login", s.login)
	s.mux.HandleFunc("/logout", s.logout)
	s.mux.HandleFunc("/api/v4/hosts", s.hostAPI)
	s.mux.HandleFunc("/api/v4/hosts/", s.hostAPI)
	s.mux.HandleFunc("/api/v4/credentials", s.credentialAPI)
	s.mux.HandleFunc("/api/v4/dashboard", s.dashboardAPI)
	s.mux.HandleFunc("/api/v4/audit", s.auditAPI)
	s.mux.HandleFunc("/api/v4/transfers", s.transferAPI)
	s.mux.HandleFunc("/api/v4/transfers/", s.transferAPI)
	s.mux.HandleFunc("/api/v4/remote-desktop/", s.remoteDesktopAPI)
	// Keep the established V3 UI contract while the V4 API is adopted.
	s.mux.HandleFunc("/api/transfers", s.transferAPI)
	s.mux.HandleFunc("/api/transfers/", s.transferAPI)
	s.mux.HandleFunc("/api/v4/agent/enrollment-token", s.agentEnrollmentToken)
	s.mux.HandleFunc("/api/v4/agent/windows/bootstrap.ps1", s.windowsBootstrapScript)
	s.mux.HandleFunc("/agent/v4/register", s.agentRegister)
	s.mux.HandleFunc("/agent/v4/heartbeat", s.agentHeartbeat)
	s.mux.HandleFunc("/agent/v4/metrics", s.agentMetrics)
	if s.services.AgentTunnel != nil {
		s.mux.Handle("/agent/v4/tunnel", s.services.AgentTunnel)
	}
	s.mux.HandleFunc("/api/v4/software/catalog", s.softwareAPI)
	s.mux.HandleFunc("/api/v4/software/preflight", s.softwareAPI)
	s.mux.HandleFunc("/api/v4/software/bundles", s.softwareAPI)
	s.mux.HandleFunc("/api/v4/software/bundles/plan", s.softwareAPI)
	s.mux.HandleFunc("/api/v4/software/bundles/deploy", s.softwareAPI)
	s.mux.HandleFunc("/api/v4/software/tasks", s.softwareAPI)
	s.mux.HandleFunc("/api/v4/software/tasks/", s.softwareAPI)
	// Keep every SoftwareService sub-resource inside the Go API namespace so a
	// newly added endpoint cannot fall through to the page router.
	s.mux.HandleFunc("/api/v4/software/", s.softwareAPI)
	s.mux.HandleFunc("/api/v4/alerts", s.alertAPI)
	s.mux.HandleFunc("/api/v4/alerts/", s.alertAPI)
	s.mux.HandleFunc("/api/v4/settings/panel", s.settingsAPI)
	s.mux.HandleFunc("/api/v4/ai/", s.aiAPI)
	if s.services.AgentTunnel != nil && s.services.AgentSessions != nil {
		s.mux.Handle("/ws/v4/agent", &agenttunnel.BrowserHandler{Auth: s.services.Auth, Sessions: s.services.AgentSessions, Tunnel: s.services.AgentTunnel, Agents: s.services.Agents, Desktop: s.services.RemoteDesktop, Audit: s.services.Audit})
	}
	if s.services.Terminal != nil {
		s.mux.Handle("/ws/v4/terminal", s.services.Terminal)
	}
	if s.services.DirectFiles != nil {
		s.mux.Handle("/ws/v4/files", s.services.DirectFiles)
	}
	for _, path := range []string{"/dashboard", "/servers", "/terminal", "/monitor", "/files", "/transfers", "/remote-desktop", "/software", "/host-operations", "/services", "/processes", "/ports", "/alerts", "/audit", "/ai", "/agents", "/settings"} {
		s.mux.HandleFunc(path, s.pagePhase21)
	}
	s.mux.HandleFunc("/hosts/", s.hostWorkspace)
}

func (s *Server) auditAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Audit == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "audit unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	limit := queryInt(request, "limit", 100)
	if limit < 1 || limit > 500 {
		limit = 100
	}
	filter := audit.Filter{HostID: request.URL.Query().Get("hostId"), Action: request.URL.Query().Get("action"), Outcome: request.URL.Query().Get("outcome"), Limit: limit + 1, Offset: queryInt(request, "offset", 0)}
	if filter.HostID != "" {
		if s.services.Hosts == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "host access unavailable")
			return
		}
		if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, filter.HostID); err != nil {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
	}
	if user.Role != "admin" {
		filter.UserID = user.ID
	}
	items, err := s.services.Audit.List(request.Context(), filter)
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "audit unavailable")
		return
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "events": items, "hasMore": hasMore})
}

func (s *Server) recordAudit(ctx context.Context, user auth.User, action, hostID, target, outcome, message string) {
	if s.services.Audit == nil {
		return
	}
	_ = s.services.Audit.Record(ctx, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome, Message: message})
}

func (s *Server) dashboardAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Dashboard == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "dashboard unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	snapshot, err := s.services.Dashboard.Snapshot(request.Context(), hosts.User{ID: user.ID, Role: user.Role})
	if err != nil {
		if errors.Is(err, hosts.ErrDenied) {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
		writeAPIError(writer, http.StatusBadGateway, "dashboard data unavailable")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "dashboard": snapshot})
}

// hostAPI keeps every host mutation on the Go control plane. It deliberately
// accepts credential references only; secrets have their own encrypted service.
func (s *Server) hostAPI(writer http.ResponseWriter, request *http.Request) {
	if strings.HasSuffix(request.URL.Path, "/test-connection") {
		s.testConnectionAPI(writer, request)
		return
	}
	if strings.Contains(request.URL.Path, "/monitor/") || strings.HasSuffix(request.URL.Path, "/agent/registration-token") {
		s.monitorAPIPhase21(writer, request)
		return
	}
	if strings.HasSuffix(request.URL.Path, "/agent") {
		s.agentStatusAPI(writer, request)
		return
	}
	if strings.HasSuffix(request.URL.Path, "/operations") || strings.Contains(request.URL.Path, "/operations/") || strings.HasSuffix(request.URL.Path, "/services") || strings.HasSuffix(request.URL.Path, "/processes") || strings.HasSuffix(request.URL.Path, "/ports") {
		s.operationAPI(writer, request)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts"), "/")
	if path == "" {
		switch request.Method {
		case http.MethodGet:
			items, listErr := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
			if listErr != nil {
				writeAPIError(writer, http.StatusInternalServerError, "host list unavailable")
				return
			}
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hosts": items})
			return
		case http.MethodPost:
			s.createHost(writer, request, user)
			return
		default:
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
	}
	if strings.Contains(path, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	switch request.Method {
	case http.MethodGet:
		host, authorizationErr := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, path)
		if authorizationErr != nil {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "host": host})
	case http.MethodPatch:
		s.updateHost(writer, request, user, path)
	case http.MethodDelete:
		s.deleteHost(writer, request, user, path)
	default:
		writer.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) testConnectionAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.SSH == nil || s.services.HostKey == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "direct connection test unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	var input struct {
		Address    string `json:"address"`
		Port       int    `json:"port"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		PrivateKey string `json:"privateKey"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	if strings.TrimSpace(input.Address) == "" || input.Port < 1 || input.Port > 65535 || strings.TrimSpace(input.Username) == "" || (input.Password == "" && input.PrivateKey == "") {
		writeAPIError(writer, http.StatusBadRequest, "connection parameters are invalid")
		return
	}
	if err := s.services.SSH.Test(request.Context(), input.Address, input.Port, input.Username, input.Password, input.PrivateKey, s.services.HostKey); err != nil {
		writeAPIError(writer, http.StatusBadGateway, "direct connection failed")
		return
	}
	s.recordAudit(request.Context(), user, "host.connection.test", "", input.Address, "success", "direct connection tested")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
}

// credentialAPI is intentionally write-only from the browser's perspective:
// secrets are encrypted by the server and only the public reference is
// returned. Host records store the reference, never the credential material.
func (s *Server) credentialAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.services.Credentials == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "credential service unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	var input struct {
		ID         string `json:"id"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		PrivateKey string `json:"privateKey"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	input.ID = strings.TrimSpace(input.ID)
	if input.ID == "" {
		input.ID = "credential-" + uuid.NewString()
	}
	public, err := s.services.Credentials.Store(input.ID, strings.TrimSpace(input.Username), input.Password, input.PrivateKey)
	if err != nil {
		writeAPIError(writer, http.StatusBadRequest, "credential metadata is invalid")
		return
	}
	s.recordAudit(request.Context(), user, "credential.create", "", "managed-value", "success", "stored")
	writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "credential": public})
}

func (s *Server) agentStatusAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Agents == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "agent service unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/")
	if !strings.HasSuffix(path, "/agent") {
		writeAPIError(writer, http.StatusBadRequest, "invalid agent path")
		return
	}
	hostID := strings.TrimSuffix(path, "/agent")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	record, err := s.services.Agents.ByHost(request.Context(), hostID)
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "agent not registered")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "agent": map[string]any{
		"agentId": record.AgentID, "hostId": record.HostID, "version": record.Version,
		"status": record.Status, "lastHeartbeat": record.LastHeartbeat,
		"identity": record.Identity, "latestSample": record.LatestSample,
	}})
}

func (s *Server) operationAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Operations == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host operations unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		writeAPIError(writer, http.StatusBadRequest, "invalid operation path")
		return
	}
	var operation protocol.OperationRequest
	if !decodeAgentRequest(writer, request, &operation) {
		return
	}
	if operation.Area == "" {
		operation.Area = parts[1]
	} else if parts[1] != "operations" && strings.ToLower(strings.TrimSpace(operation.Area)) != strings.ToLower(parts[1]) {
		writeAPIError(writer, http.StatusBadRequest, "operation area does not match route")
		return
	}
	result, err := s.services.Operations.Run(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, parts[0], operation)
	if err != nil {
		s.recordAudit(request.Context(), user, "host.operation."+operation.Area+"."+operation.Action, parts[0], operation.Name, "failed", "host operation failed")
		status := http.StatusBadGateway
		message := "host operation failed"
		switch {
		case errors.Is(err, hosts.ErrDenied):
			status, message = http.StatusForbidden, "host access denied"
		case errors.Is(err, hostoperations.ErrInvalidRequest), errors.Is(err, hostoperations.ErrConfirmation):
			status, message = http.StatusBadRequest, err.Error()
		case errors.Is(err, hostoperations.ErrUnavailable):
			status, message = http.StatusServiceUnavailable, err.Error()
		}
		writeAPIError(writer, status, message)
		return
	}
	s.recordAudit(request.Context(), user, "host.operation."+operation.Area+"."+operation.Action, parts[0], operation.Name, "success", "host operation completed")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "result": result})
}

func (s *Server) createHost(writer http.ResponseWriter, request *http.Request, user auth.User) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if s.services.HostManager == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host management unavailable")
		return
	}
	var host hosts.Host
	if !decodeAgentRequest(writer, request, &host) {
		return
	}
	created, err := s.services.HostManager.Create(request.Context(), host)
	if err != nil {
		s.recordAudit(request.Context(), user, "host.create", host.ID, host.Name, "failed", "host could not be created")
		writeHostServiceError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "host.create", created.ID, created.Name, "success", "host created")
	writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "host": created})
}

func (s *Server) updateHost(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if s.services.HostManager == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host management unavailable")
		return
	}
	var host hosts.Host
	if !decodeAgentRequest(writer, request, &host) {
		return
	}
	updated, err := s.services.HostManager.Update(request.Context(), id, host)
	if err != nil {
		s.recordAudit(request.Context(), user, "host.update", id, host.Name, "failed", "host could not be updated")
		writeHostServiceError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "host.update", updated.ID, updated.Name, "success", "host updated")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "host": updated})
}

func (s *Server) deleteHost(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if s.services.HostManager == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host management unavailable")
		return
	}
	if err := s.services.HostManager.Delete(request.Context(), id); err != nil {
		s.recordAudit(request.Context(), user, "host.delete", id, "", "failed", "host could not be deleted")
		writeHostServiceError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "host.delete", id, "", "success", "host deleted")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
}

func writeHostServiceError(writer http.ResponseWriter, err error) {
	if errors.Is(err, hosts.ErrInvalidHost) {
		writeAPIError(writer, http.StatusBadRequest, "invalid host metadata")
		return
	}
	if errors.Is(err, hosts.ErrDenied) {
		writeAPIError(writer, http.StatusNotFound, "host not found")
		return
	}
	writeAPIError(writer, http.StatusConflict, "host could not be saved")
}

func writeHostJSON(writer http.ResponseWriter, status int, body any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
}

func (s *Server) remoteDesktopAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.RemoteDesktop == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "remote desktop unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	hostID := strings.TrimPrefix(request.URL.Path, "/api/v4/remote-desktop/")
	hostID = strings.Trim(hostID, "/")
	if strings.HasPrefix(hostID, "sessions/") {
		if request.Method != http.MethodDelete {
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		desktopID := strings.TrimPrefix(hostID, "sessions/")
		session, sessionErr := s.services.RemoteDesktop.Get(user.ID, desktopID)
		if sessionErr != nil {
			writeAPIError(writer, http.StatusNotFound, "remote desktop session not found")
			return
		}
		s.services.RemoteDesktop.Close(desktopID)
		s.recordAudit(request.Context(), user, "remote_desktop.disconnect", session.HostID, string(session.Protocol), "success", "remote desktop session closed")
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	if strings.HasSuffix(hostID, "/capability") {
		hostID = strings.TrimSuffix(hostID, "/capability")
		if hostID == "capability" {
			hostID = request.URL.Query().Get("hostId")
		}
		cap, capErr := s.services.RemoteDesktop.Capability(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID)
		if capErr != nil {
			writeAPIError(writer, http.StatusForbidden, "remote desktop capability unavailable")
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "capability": cap})
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		HostID     string                 `json:"hostId"`
		Protocol   remote.DesktopProtocol `json:"protocol"`
		Credential remote.Credential      `json:"credential"`
	}
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if payload.HostID == "" {
		payload.HostID = hostID
	}
	cap, capErr := s.services.RemoteDesktop.Capability(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, payload.HostID)
	if capErr != nil {
		writeAPIError(writer, http.StatusForbidden, "remote desktop capability unavailable")
		return
	}
	if !cap.Supported {
		writeAPIError(writer, http.StatusConflict, "remote desktop protocol unavailable")
		return
	}
	session, sessionErr := s.services.RemoteDesktop.ConnectAs(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, payload.HostID, payload.Protocol, payload.Credential)
	if sessionErr != nil {
		writeAPIError(writer, http.StatusConflict, "remote desktop protocol unavailable")
		return
	}
	s.recordAudit(request.Context(), user, "remote_desktop.connect", payload.HostID, string(session.Protocol), "success", "remote desktop session prepared")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "protocol": session.Protocol, "capability": cap, "url": "/ws/v4/agent?hostId=" + url.QueryEscape(payload.HostID) + "&purpose=" + url.QueryEscape(string(session.Protocol)) + "&desktopSessionId=" + url.QueryEscape(session.ID)})
}

func (s *Server) health(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	checks := map[string]bool{"database": s.services.Database != nil}
	if checks["database"] {
		ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		checks["database"] = s.services.Database.PingContext(ctx) == nil
		cancel()
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"status": "ok", "version": "v4", "checks": checks, "time": time.Now().UTC().Format(time.RFC3339Nano)})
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
		"database":       s.services.Database != nil,
		"auth_session":   s.services.Auth != nil && s.services.Database != nil,
		"agent":          s.services.Agents != nil && s.services.AgentTunnel != nil && s.services.AgentSessions != nil,
		"monitoring":     s.services.Monitor != nil,
		"transfer":       s.services.Transfers != nil,
		"remote_desktop": s.services.RemoteDesktop != nil,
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
	_ = json.NewEncoder(writer).Encode(map[string]any{"status": state, "version": "v4", "checks": checks, "time": time.Now().UTC().Format(time.RFC3339Nano)})
}

func (s *Server) transferAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Transfers == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "transfer unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if request.Method == http.MethodPost && (strings.HasSuffix(request.URL.Path, "/start") || strings.HasSuffix(request.URL.Path, "/resume") || strings.HasSuffix(request.URL.Path, "/cancel")) {
		parts := strings.Split(strings.Trim(request.URL.Path, "/"), "/")
		if len(parts) < 4 {
			writeAPIError(writer, http.StatusBadRequest, "transfer id required")
			return
		}
		id, action := transferPathID(request.URL.Path), parts[len(parts)-1]
		if id == "" {
			writeAPIError(writer, http.StatusBadRequest, "transfer id required")
			return
		}
		task, readErr := s.services.Transfers.Get(request.Context(), id)
		if readErr != nil || task.UserID != user.ID {
			writeAPIError(writer, http.StatusNotFound, "transfer not found")
			return
		}
		if action == "cancel" {
			if s.services.TransferCoordinator != nil {
				s.services.TransferCoordinator.Cancel(id)
			}
			updated, updateErr := s.services.Transfers.Update(id, transfer.Cancelled, task.Transferred, "")
			if updateErr != nil {
				s.recordAudit(request.Context(), user, "transfer.cancel", task.SourceHostID, id, "failed", "transfer cancellation failed")
				writeAPIError(writer, http.StatusConflict, "transfer cannot be cancelled")
				return
			}
			s.recordAudit(request.Context(), user, "transfer.cancel", updated.SourceHostID, updated.ID, "success", "transfer cancelled")
			_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": updated})
			return
		}
		if s.services.TransferCoordinator == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "transfer coordinator unavailable")
			return
		}
		var updated transfer.Task
		var updateErr error
		if action == "resume" {
			updated, updateErr = s.services.Transfers.Resume(id)
		} else {
			updated, updateErr = s.services.Transfers.Start(id)
		}
		if updateErr != nil {
			s.recordAudit(request.Context(), user, "transfer."+action, task.SourceHostID, id, "failed", "transfer could not be started")
			writeAPIError(writer, http.StatusConflict, "transfer cannot be started")
			return
		}
		s.recordAudit(request.Context(), user, "transfer."+action, updated.SourceHostID, updated.ID, "success", "transfer started")
		go s.services.TransferCoordinator.Run(context.Background(), hosts.User{ID: user.ID, Role: user.Role}, id)
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": updated})
		return
	}
	if request.Method == http.MethodPatch && strings.HasSuffix(request.URL.Path, "/progress") {
		id := transferPathID(request.URL.Path)
		task, readErr := s.services.Transfers.Get(request.Context(), id)
		if readErr != nil || task.UserID != user.ID {
			writeAPIError(writer, http.StatusNotFound, "transfer not found")
			return
		}
		var payload struct {
			Transferred int64  `json:"transferredBytes"`
			Checksum    string `json:"checksum"`
		}
		if !decodeAgentRequest(writer, request, &payload) {
			return
		}
		updated, updateErr := s.services.Transfers.Progress(id, payload.Transferred)
		if updateErr != nil {
			writeAPIError(writer, http.StatusConflict, updateErr.Error())
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": updated})
		return
	}
	if request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/complete") {
		id := transferPathID(request.URL.Path)
		task, readErr := s.services.Transfers.Get(request.Context(), id)
		if readErr != nil || task.UserID != user.ID {
			writeAPIError(writer, http.StatusNotFound, "transfer not found")
			return
		}
		var payload struct {
			Status      string `json:"status"`
			Transferred int64  `json:"transferredBytes"`
			Checksum    string `json:"checksum"`
		}
		if !decodeAgentRequest(writer, request, &payload) {
			return
		}
		if payload.Transferred >= 0 && payload.Transferred != task.Transferred {
			_, _ = s.services.Transfers.Progress(id, payload.Transferred)
		}
		var updated transfer.Task
		var updateErr error
		if strings.EqualFold(payload.Status, string(transfer.Success)) {
			updated, updateErr = s.services.Transfers.Finalize(id, payload.Checksum)
		} else if strings.EqualFold(payload.Status, string(transfer.Cancelled)) {
			updated, updateErr = s.services.Transfers.Cancel(id)
		} else {
			updated, updateErr = s.services.Transfers.Fail(id)
		}
		if updateErr != nil {
			s.recordAudit(request.Context(), user, "transfer.complete", task.SourceHostID, id, "failed", "transfer completion failed")
			writeAPIError(writer, http.StatusConflict, updateErr.Error())
			return
		}
		outcome := "success"
		message := "transfer completed"
		if updated.Status != transfer.Success {
			outcome = "failed"
			message = "transfer did not complete"
		}
		s.recordAudit(request.Context(), user, "transfer.complete", updated.SourceHostID, updated.ID, outcome, message)
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": updated})
		return
	}
	if request.Method == http.MethodPost {
		var task transfer.Task
		if !decodeAgentRequest(writer, request, &task) {
			return
		}
		task.UserID = user.ID
		if task.SourceHostID != "" {
			if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, task.SourceHostID); err != nil {
				writeAPIError(writer, http.StatusForbidden, "source host access denied")
				return
			}
		}
		if task.DestinationHostID != "" {
			if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, task.DestinationHostID); err != nil {
				writeAPIError(writer, http.StatusForbidden, "destination host access denied")
				return
			}
		}
		created, err := s.services.Transfers.Create(request.Context(), task)
		if err != nil {
			s.recordAudit(request.Context(), user, "transfer.create", task.SourceHostID, "", "failed", "transfer creation failed")
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
		s.recordAudit(request.Context(), user, "transfer.create", created.SourceHostID, created.ID, "success", "transfer created")
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": created})
		return
	}
	if request.Method == http.MethodGet {
		id := transferPathID(request.URL.Path)
		if id == "" {
			items, listErr := s.services.Transfers.List(request.Context(), user.ID, transfer.Status(request.URL.Query().Get("status")))
			if listErr != nil {
				writeAPIError(writer, http.StatusInternalServerError, "transfer list failed")
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "tasks": items})
			return
		}
		task, err := s.services.Transfers.Get(request.Context(), id)
		if err != nil || task.UserID != user.ID {
			writeAPIError(writer, http.StatusNotFound, "transfer not found")
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": task})
		return
	}
	writer.WriteHeader(http.StatusMethodNotAllowed)
}

func transferPathID(path string) string {
	trimmed := strings.Trim(path, "/")
	parts := strings.Split(trimmed, "/")
	for i, part := range parts {
		if part == "transfers" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}

type monitoringHistorian interface {
	History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
}

func (s *Server) monitorAPIPhase21(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	const prefix = "/api/v4/hosts/"
	remainder := strings.TrimPrefix(request.URL.Path, prefix)
	endpoint := ""
	switch {
	case strings.HasSuffix(remainder, "/agent/registration-token"):
		s.agentRegistrationToken(writer, request, strings.TrimSuffix(remainder, "/agent/registration-token"))
		return
	case strings.HasSuffix(remainder, "/monitor/current"):
		endpoint, remainder = "current", strings.TrimSuffix(remainder, "/monitor/current")
	case strings.HasSuffix(remainder, "/monitor/history"):
		endpoint, remainder = "history", strings.TrimSuffix(remainder, "/monitor/history")
	default:
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	hostID := strings.TrimSuffix(remainder, "/")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	hostUser := hosts.User{ID: user.ID, Role: user.Role}
	if _, err := s.services.Hosts.AuthorizeHost(hostUser, hostID); err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	if s.services.Monitor == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "monitoring unavailable")
		return
	}
	if endpoint == "history" {
		history, ok := s.services.Monitor.(monitoringHistorian)
		if !ok {
			writeAPIError(writer, http.StatusServiceUnavailable, "monitoring history unavailable")
			return
		}
		points, err := history.History(request.Context(), hostID, request.URL.Query().Get("range"))
		if err != nil {
			writeAPIError(writer, http.StatusBadGateway, "monitoring history unavailable")
			return
		}
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "range": monitoring.ParseHistoryRange(request.URL.Query().Get("range")).Name, "points": points})
		return
	}
	sample, err := s.services.Monitor.Collect(request.Context(), hostUser, hostID)
	if err != nil {
		status, message := monitorErrorStatus(err)
		writeAPIError(writer, status, message)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "sample": sample})
}

func (s *Server) agentRegistrationToken(writer http.ResponseWriter, request *http.Request, hostID string) {
	if request.Method != http.MethodPost || strings.Trim(hostID, "/") == "" {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil || user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, strings.Trim(hostID, "/"))
	if err != nil || s.services.Agents == nil {
		writeAPIError(writer, http.StatusBadRequest, "agent host is unavailable")
		return
	}
	record, id, token, err := s.services.Agents.Issue(request.Context(), host, 15*time.Minute)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "could not issue registration token")
		return
	}
	_ = record
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "agentId": id, "hostId": host.ID, "registrationToken": token, "expiresInSeconds": 900, "installCommand": s.windowsInstallCommand(request, token)})
}

// agentEnrollmentToken issues a one-time capability without requiring a pre-created Host.
func (s *Server) agentEnrollmentToken(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Agents == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	token, enrollment, err := s.services.Agents.IssueEnrollment(request.Context(), user.ID, 15*time.Minute)
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "could not issue enrollment token")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "registrationToken": token, "expiresAt": enrollment.ExpiresAt, "installCommand": s.windowsInstallCommand(request, token)})
}

func (s *Server) windowsInstallCommand(request *http.Request, token string) string {
	panelScheme := "http"
	if s.services.ProxyPolicy.IsHTTPS(request) {
		panelScheme = "https"
	}
	panelURL := panelScheme + "://" + request.Host
	agentURI, agentSHA := strings.TrimSpace(os.Getenv("PANEL_V4_WINDOWS_AGENT_URI")), strings.TrimSpace(os.Getenv("PANEL_V4_WINDOWS_AGENT_SHA256"))
	if !validArtifactURL(agentURI) || !validSHA256(agentSHA) {
		return ""
	}
	bootstrapURL := panelURL + "/api/v4/agent/windows/bootstrap.ps1"
	return "$p=Join-Path $env:TEMP ('server-panel-v4-bootstrap-'+[guid]::NewGuid().ToString('N')+'.ps1'); Invoke-WebRequest -UseBasicParsing " + powerShellSingleQuote(bootstrapURL) + " -OutFile $p; & $p -PanelUrl " + powerShellSingleQuote(panelURL) + " -AgentUri " + powerShellSingleQuote(agentURI) + " -AgentSha256 " + powerShellSingleQuote(agentSHA) + " -RegistrationToken " + powerShellSingleQuote(token)
}

func powerShellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func validArtifactURL(raw string) bool {
	value, err := url.Parse(raw)
	return err == nil && (value.Scheme == "http" || value.Scheme == "https") && value.Host != "" && value.User == nil && value.Fragment == ""
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9') && !(character >= 'a' && character <= 'f') && !(character >= 'A' && character <= 'F') {
			return false
		}
	}
	return true
}

func (s *Server) windowsBootstrapScript(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := os.ReadFile(filepath.Join("deploy", "agent", "install-windows.ps1"))
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "Windows bootstrap is unavailable")
		return
	}
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = writer.Write(body)
}
func decodeAgentRequest(writer http.ResponseWriter, request *http.Request, destination any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
	if request.Header.Get("Content-Type") != "" && !strings.Contains(request.Header.Get("Content-Type"), "application/json") {
		writeAPIError(writer, http.StatusUnsupportedMediaType, "JSON is required")
		return false
	}
	if json.NewDecoder(request.Body).Decode(destination) != nil {
		writeAPIError(writer, http.StatusBadRequest, "invalid agent payload")
		return false
	}
	return true
}
func validEnvelope(value protocol.Envelope) bool {
	if value.ProtocolVersion != protocol.Version || value.AgentID == "" || value.HostID == "" || value.AgentVersion == "" || value.Timestamp == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value.Timestamp)
	return err == nil
}
func validEnrollmentEnvelope(value protocol.Envelope) bool {
	if value.ProtocolVersion != protocol.Version || value.AgentID == "" || value.AgentVersion == "" || value.HostID != "" || value.Timestamp == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value.Timestamp)
	return err == nil
}
func observedRemoteAddress(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err == nil {
		return host
	}
	return strings.TrimSpace(request.RemoteAddr)
}
func agentCredential(request *http.Request) string {
	value := request.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Agent ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "Agent "))
}
func (s *Server) agentRegister(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Agents == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	var payload protocol.RegisterRequest
	if !decodeAgentRequest(writer, request, &payload) || (!validEnvelope(payload.Envelope) && !validEnrollmentEnvelope(payload.Envelope)) {
		writeAPIError(writer, http.StatusBadRequest, "invalid registration envelope")
		return
	}
	if payload.HostID == "" {
		result, host, err := s.services.Agents.RegisterEnrollment(request.Context(), payload, s.services.ProxyPolicy.ClientAddress(request))
		if err != nil {
			writeAPIError(writer, http.StatusUnauthorized, "agent enrollment rejected")
			return
		}
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "agentId": result.AgentID, "hostId": result.HostID, "credential": result.Credential, "host": map[string]any{"name": host.Name, "address": host.Address, "connectionMode": "agent"}})
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: "agent", Role: "admin"}, payload.HostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "agent host is unavailable")
		return
	}
	result, err := s.services.Agents.Register(request.Context(), payload, host)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "agent registration rejected")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "agentId": result.AgentID, "hostId": result.HostID, "credential": result.Credential})
}
func (s *Server) authenticatedAgent(request *http.Request, envelope protocol.Envelope) (hosts.Host, bool) {
	if !validEnvelope(envelope) || s.services.Agents == nil {
		return hosts.Host{}, false
	}
	record, err := s.services.Agents.Authenticate(request.Context(), envelope.AgentID, agentCredential(request), envelope.HostID)
	if err != nil || record.HostID != envelope.HostID {
		return hosts.Host{}, false
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: "agent", Role: "admin"}, envelope.HostID)
	if err != nil || host.ConnectionMode != "agent" || !host.Enabled {
		return hosts.Host{}, false
	}
	return host, true
}
func (s *Server) agentHeartbeat(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.HeartbeatRequest
	if !decodeAgentRequest(writer, request, &payload) || !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid heartbeat envelope")
		return
	}
	if _, ok := s.authenticatedAgent(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	record, err := s.services.Agents.Heartbeat(request.Context(), payload)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "heartbeat failed")
		return
	}
	if s.services.Alerts != nil {
		// A successful authenticated heartbeat is the authoritative recovery
		// signal for Agent-offline rules; no browser timer is involved.
		_ = s.services.Alerts.EvaluateAvailability(request.Context(), hosts.User{ID: "agent", Role: "admin"}, payload.HostID, "agent_offline", true)
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "status": record.Status})
}
func (s *Server) agentMetrics(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.MetricsRequest
	if !decodeAgentRequest(writer, request, &payload) || !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid metrics envelope")
		return
	}
	if _, ok := s.authenticatedAgent(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	record, err := s.services.Agents.SaveMetrics(request.Context(), payload)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "metrics failed")
		return
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "status": record.Status})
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

func (s *Server) pagePhase21(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path == "/ai" || request.URL.Path == "/agents" {
		http.Redirect(writer, request, "/servers#/connect", http.StatusFound)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	if request.URL.Path == "/settings" && user.Role != "admin" {
		http.Error(writer, "admin access required", http.StatusForbidden)
		return
	}
	session, err := s.services.Auth.Session(request.Context(), cookie.Value)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	visible, err := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
	if err != nil {
		http.Error(writer, "host list is unavailable", http.StatusInternalServerError)
		return
	}
	requestedHost := request.URL.Query().Get("host")
	selection := hosts.ResolveSelected(visible, requestedHost, session.SelectedHostID)
	if requestedHost != "" && selection.Host == nil {
		_ = s.services.Auth.SetSelectedHost(request.Context(), cookie.Value, "")
		http.Error(writer, "host access denied", http.StatusForbidden)
		return
	}
	if selection.PersistID != "" || (selection.Host == nil && session.SelectedHostID != "") {
		if err := s.services.Auth.SetSelectedHost(request.Context(), cookie.Value, selection.PersistID); err != nil {
			http.Error(writer, "unable to save the selected host", http.StatusInternalServerError)
			return
		}
	}
	var currentSample *monitoring.Sample
	monitorError := ""
	var dashboardSnapshot *dashboard.Snapshot
	dashboardError := ""
	if request.URL.Path == "/dashboard" && s.services.Dashboard != nil {
		snapshot, dashboardErr := s.services.Dashboard.Snapshot(request.Context(), hosts.User{ID: user.ID, Role: user.Role})
		if dashboardErr != nil {
			dashboardError = "当前聚合数据暂不可用"
		} else {
			dashboardSnapshot = &snapshot
		}
	}
	if request.URL.Path == "/monitor" && selection.Host != nil && s.services.Monitor != nil {
		sample, collectErr := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, selection.Host.ID)
		if collectErr != nil {
			monitorError = "当前监控暂不可用"
		} else {
			currentSample = &sample
		}
	}
	view := s.shell
	if request.URL.Path == "/servers" {
		view = s.serversPage
	} else if request.URL.Path == "/dashboard" {
		view = s.dashboardShell
	} else if request.URL.Path == "/host-operations" || request.URL.Path == "/services" || request.URL.Path == "/processes" || request.URL.Path == "/ports" {
		view = s.operationsShell
	} else if request.URL.Path == "/software" {
		view = s.softwareShell
	} else if request.URL.Path == "/alerts" {
		view = s.alertsShell
	} else if request.URL.Path == "/settings" {
		view = s.settingsShell
	} else if request.URL.Path == "/audit" {
		view = s.auditShell
	}
	terminalURL, terminalTransport, filesURL := "", "", ""
	if selection.Host != nil {
		if selection.Host.ConnectionMode == "agent" {
			filesURL = "/ws/v4/agent?hostId=" + url.QueryEscape(selection.Host.ID) + "&purpose=file"
			purpose := "shell"
			if s.services.Agents != nil {
				if record, readErr := s.services.Agents.ByHost(request.Context(), selection.Host.ID); readErr == nil && strings.Contains(strings.ToLower(record.Identity.OS), "windows") {
					purpose = "powershell"
				}
			}
			terminalURL = "/ws/v4/agent?hostId=" + url.QueryEscape(selection.Host.ID) + "&purpose=" + purpose
			terminalTransport = "agent"
		} else if selection.Host.ConnectionMode == "direct" || selection.Host.ConnectionMode == "" {
			terminalURL = "/ws/v4/terminal?hostId=" + url.QueryEscape(selection.Host.ID)
			terminalTransport = "direct"
			if directFiles, ok := s.services.DirectFiles.(interface{ Available(string) bool }); ok && directFiles.Available(selection.Host.ID) {
				filesURL = "/ws/v4/files?hostId=" + url.QueryEscape(selection.Host.ID)
			}
		}
	}
	if request.URL.Path == "/monitor" {
		view = s.monitorShell
	} else if request.URL.Path == "/terminal" {
		view = s.terminalShell
	} else if request.URL.Path == "/files" {
		view = s.filesShell
	} else if request.URL.Path == "/transfers" {
		if filesURL == "" {
			view = s.uploadUnavailableShell
		} else {
			view = s.uploadShell
		}
	} else if request.URL.Path == "/remote-desktop" {
		view = s.desktopShell
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	data := map[string]any{"User": user, "Hosts": visible, "Selected": selection.Host, "SelectionNotice": selection.Notice, "Page": request.URL.Path, "Now": time.Now().Format("2006-01-02 15:04"), "Monitor": currentSample, "MonitorError": monitorError, "Dashboard": dashboardSnapshot, "DashboardError": dashboardError, "OperationArea": operationArea(request.URL.Path), "TerminalURL": terminalURL, "TerminalTransport": terminalTransport, "FilesURL": filesURL, "Title": request.URL.Path, "Route": productionRoute(request.URL.Path), "Navigation": productionNavigation()}
	if err := s.renderUnifiedPage(writer, request.URL.Path, data, view); err != nil {
		http.Error(writer, "page rendering failed", http.StatusInternalServerError)
	}
}

func operationArea(path string) string {
	switch path {
	case "/services":
		return "services"
	case "/processes":
		return "processes"
	case "/ports":
		return "ports"
	default:
		return "overview"
	}
}

// hostWorkspace adapts the legacy host-detail URLs to the same Go-rendered
// pages. The selected host remains session-owned; the URL is only a request
// for a host and is checked by pagePhase21 through AccessibleHosts.
func (s *Server) hostWorkspace(writer http.ResponseWriter, request *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(request.URL.Path, "/hosts/"), "/"), "/")
	if len(parts) != 2 || parts[0] == "" {
		http.NotFound(writer, request)
		return
	}
	routes := map[string]string{"overview": "/dashboard", "monitoring": "/monitor", "terminal": "/terminal", "files": "/files", "transfers": "/transfers", "software": "/software", "operations": "/host-operations", "remote-desktop": "/remote-desktop"}
	page, ok := routes[parts[1]]
	if !ok {
		http.NotFound(writer, request)
		return
	}
	clone := request.Clone(request.Context())
	clone.URL.Path = page
	clone.URL.RawPath = ""
	clone.URL.RawQuery = "host=" + url.QueryEscape(parts[0])
	s.pagePhase21(writer, clone)
}

func (s *Server) monitorCurrent(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	const prefix = "/api/v4/hosts/"
	remainder := strings.TrimPrefix(request.URL.Path, prefix)
	if !strings.HasSuffix(remainder, "/monitor/current") {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	hostID := strings.TrimSuffix(remainder, "/monitor/current")
	hostID = strings.TrimSuffix(hostID, "/")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if s.services.Monitor == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "monitoring unavailable")
		return
	}
	sample, err := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID)
	if err != nil {
		status := http.StatusBadGateway
		message := "monitoring unavailable"
		if errors.Is(err, hosts.ErrDenied) {
			status, message = http.StatusForbidden, "host access denied"
		} else if errors.Is(err, remote.ErrAgentChannelRequired) {
			status, message = http.StatusConflict, "host requires agent channel"
		} else if errors.Is(err, remote.ErrTimeout) {
			status, message = http.StatusGatewayTimeout, "monitoring timed out"
		}
		writeAPIError(writer, status, message)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "sample": sample})
}

func writeAPIError(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": false, "message": message})
}
func (s *Server) home(writer http.ResponseWriter, request *http.Request) {
	http.Redirect(writer, request, "/servers", http.StatusFound)
}
func (s *Server) login(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodGet {
		renderLogin(writer, "")
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 8<<10)
	if err := request.ParseForm(); err != nil {
		http.Error(writer, "登录请求无效", http.StatusBadRequest)
		return
	}
	session, _, err := s.services.Auth.Login(request.Context(), request.FormValue("username"), request.FormValue("password"))
	if err != nil {
		s.recordAudit(request.Context(), auth.User{ID: "unknown", Username: request.FormValue("username"), Role: "unknown"}, "auth.login", "", "", "failed", "authentication failed")
		renderLogin(writer, "用户名或密码错误")
		return
	}
	if user, userErr := s.services.Auth.CurrentUser(request.Context(), session.Token); userErr == nil {
		s.recordAudit(request.Context(), user, "auth.login", "", "", "success", "login succeeded")
	}
	http.SetCookie(writer, &http.Cookie{Name: sessionCookie, Value: session.Token, Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, Expires: session.ExpiresAt})
	http.Redirect(writer, request, "/servers", http.StatusFound)
}
func (s *Server) logout(writer http.ResponseWriter, request *http.Request) {
	if cookie, err := request.Cookie(sessionCookie); err == nil {
		if user, userErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value); userErr == nil {
			s.recordAudit(request.Context(), user, "auth.logout", "", "", "success", "logout succeeded")
		}
		if err := s.services.Auth.Logout(request.Context(), cookie.Value); err != nil {
			http.Error(writer, "退出登录失败，请重试", http.StatusInternalServerError)
			return
		}
	}
	http.SetCookie(writer, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(writer, request, "/login", http.StatusFound)
}

func (s *Server) secureCookie(request *http.Request) bool {
	return s.services.ProxyPolicy.IsHTTPS(request)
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
func (s *Server) page(writer http.ResponseWriter, request *http.Request) {
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	session, err := s.services.Auth.Session(request.Context(), cookie.Value)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	hostID := request.URL.Query().Get("host")
	if hostID == "" {
		hostID = session.SelectedHostID
	}
	if hostID != "" {
		if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
			http.Error(writer, "当前账号无权访问该服务器", http.StatusForbidden)
			return
		}
		if request.URL.Query().Get("host") != "" {
			if err := s.services.Auth.SetSelectedHost(request.Context(), cookie.Value, hostID); err != nil {
				http.Error(writer, "保存当前服务器失败，请重试", http.StatusInternalServerError)
				return
			}
		}
	}
	visible, err := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
	if err != nil {
		http.Error(writer, "服务器列表暂不可用", http.StatusInternalServerError)
		return
	}
	var selected *hosts.Host
	for index := range visible {
		if visible[index].ID == hostID {
			selected = &visible[index]
			break
		}
	}
	var currentSample *monitoring.Sample
	monitorError := ""
	if request.URL.Path == "/monitor" && selected != nil && s.services.Monitor != nil {
		sample, collectErr := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, selected.ID)
		if collectErr != nil {
			monitorError = "当前监控暂不可用"
		} else {
			currentSample = &sample
		}
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	view := s.shell
	if request.URL.Path == "/monitor" {
		view = s.monitorShell
	} else if request.URL.Path == "/terminal" {
		view = s.terminalShell
	}
	if err := view.Execute(writer, map[string]any{"User": user, "Hosts": visible, "Selected": selected, "Page": request.URL.Path, "Now": time.Now().Format("2006-01-02 15:04"), "Monitor": currentSample, "MonitorError": monitorError}); err != nil {
		http.Error(writer, "页面渲染失败，请重试", http.StatusInternalServerError)
	}
}
func renderLogin(writer http.ResponseWriter, message string) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = template.Must(template.New("login").Parse(productionLoginTemplate)).Execute(writer, map[string]string{"Message": message})
}

const loginTemplate = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/legacy/css/styles.css"><link rel="stylesheet" href="/legacy/css/v3.css"><title>Server Panel Login</title><style>.auth-page{min-height:100vh;display:grid;place-items:center;padding:24px}.auth-card{width:min(420px,100%);padding:32px}.auth-card .app-brand{margin-bottom:24px}.auth-card input{box-sizing:border-box;width:100%;margin:8px 0;padding:10px}.auth-card button{width:100%;margin-top:12px}.error{color:var(--error,#b93838)}</style></head><body><main class="auth-page"><form class="card auth-card" method="post" action="/login"><h1 class="app-brand">Server Panel</h1><p class="panel-subtitle">Unified Go control plane</p>{{if .Message}}<p class="error">{{.Message}}</p>{{end}}<label>Username<input name="username" autocomplete="username" placeholder="Username"></label><label>Password<input name="password" type="password" autocomplete="current-password" placeholder="Password"></label><button class="btn btn-primary" type="submit">Sign in</button></form></main></body></html>`
const shellTemplate = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/static/css/styles.css"><title>服务器管理面板</title><style>:root{--primary:#635bdf;--ink:#17233d;--muted:#6d7b95;--line:#e1e7f1;--surface:#fff;--page:#f5f7fb}*{box-sizing:border-box}body{margin:0;background:var(--page);color:var(--ink);font:14px system-ui}.top{height:62px;background:var(--surface);border-bottom:1px solid var(--line);display:flex;align-items:center;gap:20px;padding:0 28px}.brand{font-weight:700}.user{margin-left:auto;color:var(--muted)}.layout{display:grid;grid-template-columns:190px 1fr;min-height:calc(100vh - 62px)}nav{padding:18px 12px;background:var(--surface);border-right:1px solid var(--line)}nav a{display:block;padding:10px 12px;margin:3px 0;border-radius:6px;color:var(--muted);text-decoration:none}nav a.active{background:var(--primary);color:#fff}main{padding:24px}.card{background:var(--surface);border:1px solid var(--line);border-radius:8px;padding:18px;margin-bottom:16px}.host{display:flex;gap:10px;align-items:center}.badge{font-size:12px;padding:3px 7px;border-radius:4px;background:#e8f7ed;color:#22763b}.muted{color:var(--muted)}select{padding:8px;border:1px solid var(--line);border-radius:6px;background:#fff}</style></head><body><header class="top"><strong class="brand">服务器管理面板</strong><form method="get" action="{{.Page}}"><select name="host" onchange="this.form.submit()"><option value="">选择服务器</option>{{range .Hosts}}<option value="{{.ID}}" {{if $.Selected}}{{if eq $.Selected.ID .ID}}selected{{end}}{{end}}>{{.Name}}</option>{{end}}</select></form><span class="user">{{.User.Username}} · {{.User.Role}}</span><a href="/logout">退出</a></header><div class="layout"><nav><a class="{{if eq $.Page "/servers"}}active{{end}}" href="/servers">服务器</a><a class="{{if eq $.Page "/terminal"}}active{{end}}" href="/terminal">终端</a><a class="{{if eq $.Page "/monitor"}}active{{end}}" href="/monitor">监控</a><a class="{{if eq $.Page "/files"}}active{{end}}" href="/files">文件</a><a class="{{if eq $.Page "/settings"}}active{{end}}" href="/settings">设置</a></nav><main><section class="card"><h1>{{if eq .Page "/servers"}}服务器{{else}}{{.Page}}{{end}}</h1>{{if .Selected}}<div class="host"><strong>{{.Selected.Name}}</strong><span>{{.Selected.Address}}</span><span class="badge">{{.Selected.ConnectionMode}}</span></div>{{else}}<p class="muted">请选择一台已授权服务器后继续操作。</p>{{end}}</section><section class="card"><p class="muted">V4 Phase 1 服务端渲染 Shell。当前时间：{{.Now}}</p></section></main></div></body></html>`
