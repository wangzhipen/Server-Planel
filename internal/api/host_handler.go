// Package api contains thin V8 HTTP handlers. It maps transport data to the
// HostService interface and does not own authorization or persistence logic.
package api

import (
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	agentservice "github.com/dapenginfo/server-panel-v4/internal/service/agent"
	hostservice "github.com/dapenginfo/server-panel-v4/internal/service/host"
	softwareservice "github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/gin-gonic/gin"
)

type HostTunnelObserver interface {
	ObservedHost(string, string, string) (bool, int, bool)
}

type HostHandler struct {
	tunnel       HostTunnelObserver
	service      *hostservice.HostService
	agentService *agentservice.Service
	platforms    *softwareservice.PlatformSnapshotCache
	store        softwareservice.PlatformSnapshotStore
	// hidden hosts (restore drill machines) leave the list unless ?all=1.
	hidden  func(hostID string) bool
	sshKeys *SSHHostKeys
}

func NewHostHandler(service *hostservice.HostService, capabilities ...*agentservice.Service) *HostHandler {
	handler := &HostHandler{service: service, platforms: softwareservice.NewPlatformSnapshotCache(5 * time.Minute)}
	if len(capabilities) > 0 {
		handler.agentService = capabilities[0]
	}
	return handler
}

// SetHidden hides hosts from the default list (restore drill machines).
func (h *HostHandler) SetHidden(hidden func(hostID string) bool) { h.hidden = hidden }

func (h *HostHandler) SetTunnelObserver(observer HostTunnelObserver) { h.tunnel = observer }

func (h *HostHandler) SetPlatformSnapshotStore(store softwareservice.PlatformSnapshotStore) {
	if h != nil {
		h.store = store
	}
}

func RegisterHostRoutes(group *gin.RouterGroup, handler *HostHandler) {
	group.GET(generated.GinPath("hosts.list"), handler.List)
	group.POST(generated.GinPath("hosts.create"), handler.Create)
	group.GET(generated.GinPath("hosts.detail"), handler.Get)
	group.PATCH(generated.GinPath("hosts.update"), handler.Update)
	group.DELETE(generated.GinPath("hosts.delete"), handler.Delete)
	group.GET(generated.GinPath("hosts.capabilities"), handler.Capabilities)
	group.GET(generated.GinPath("hosts.workspace"), handler.Workspace)
	group.GET(generated.GinPath("hosts.services"), handler.Services)
	group.GET(generated.GinPath("hosts.service.logs"), handler.ServiceLogs)
	group.POST(generated.GinPath("hosts.service.restart"), handler.RestartService)
	group.POST(generated.GinPath("hosts.service.action"), handler.ServiceAction)
	registerHostSSHKeyRoutes(group, handler)
}

func (h *HostHandler) Create(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8HostInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host request"})
		return
	}
	created, err := h.service.Create(c.Request.Context(), actor, hostFromInput(input), input.Enabled)
	if err != nil {
		writeHostError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "host": mapHost(created)})
}

func (h *HostHandler) Update(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8HostInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host request"})
		return
	}
	updated, err := h.service.Update(c.Request.Context(), actor, c.Param("hostId"), hostFromInput(input), input.Enabled)
	if err != nil {
		writeHostError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "host": mapHost(updated)})
}

func (h *HostHandler) Delete(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8HostConfirmRequest
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "host deletion requires confirm=true"})
		return
	}
	if err := h.service.Delete(c.Request.Context(), actor, c.Param("hostId")); err != nil {
		writeHostError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *HostHandler) List(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.ManagementList(c.Request.Context(), actor)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if h.hidden != nil && c.Query("all") != "1" {
		kept := items[:0]
		for _, item := range items {
			if !h.hidden(item.ID) {
				kept = append(kept, item)
			}
		}
		items = kept
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hosts": mapHosts(items)})
}

func (h *HostHandler) Get(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	item, err := h.service.ManagementGet(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "host": mapHost(item)})
}

func (h *HostHandler) Capabilities(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.agentService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "agent capability service unavailable"})
		return
	}
	result, err := h.agentService.Capabilities(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": result.HostID, "agent": result.Agent, "system": result.System, "software": result.Software, "services": result.Services, "capabilityMatrix": result.CapabilityMatrix})
}

// Workspace returns the small, authorization-checked host context consumed by
// every workspace page. Large histories, files and container lists stay on
// their own endpoints so a slow detail request cannot block route rendering.
func (h *HostHandler) Workspace(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.service == nil || h.agentService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host workspace service unavailable"})
		return
	}
	host, err := h.service.Get(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	capabilities, err := h.agentService.Capabilities(c.Request.Context(), actor, host.ID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	connectionStatus := capabilities.Agent.Status
	if strings.EqualFold(host.ConnectionMode, "direct") && connectionStatus == "" {
		connectionStatus = "online"
	}
	connection := gin.H{"mode": host.ConnectionMode, "status": connectionStatus, "address": host.Address, "sshPort": host.SSHPort, "enabled": host.Enabled, "checkedAt": time.Now().UTC().Format(time.RFC3339Nano)}
	if strings.EqualFold(host.ConnectionMode, "agent") {
		connection["heartbeatStatus"] = capabilities.Agent.Status
		connection["lastHeartbeat"] = capabilities.Agent.LastHeartbeat
		connection["sessionScope"] = "current-user"
		connection["tunnelStatus"] = "UNKNOWN"
		if h.tunnel != nil {
			authenticated, count, configured := h.tunnel.ObservedHost(actor.ID, host.ID, capabilities.Agent.AgentID)
			connection["activeSessions"] = count
			connection["relayConfigured"] = configured
			if authenticated {
				connection["tunnelStatus"] = "AUTHENTICATED"
			} else if capabilities.Agent.Status == "online" {
				connection["tunnelStatus"] = "DISCONNECTED"
			} else {
				connection["tunnelStatus"] = "OFFLINE"
			}
		}
	}
	permissions := append([]string(nil), capabilities.Agent.Capabilities...)
	if strings.EqualFold(host.ConnectionMode, "direct") {
		permissions = []string{"monitoring", "terminal", "files", "services", "processes", "network", "software", "docker", "database", "website", "cron"}
	}
	facts := softwareservice.PlatformFacts{
		OS:           capabilities.System.OS,
		OSVersion:    capabilities.System.OSVersion,
		Architecture: capabilities.System.Architecture,
		Kernel:       capabilities.System.Kernel,
	}
	source := "host"
	if strings.EqualFold(host.ConnectionMode, "agent") && capabilities.Agent.Status == "online" {
		source = "agent"
	} else if strings.EqualFold(host.ConnectionMode, "direct") {
		source = "ssh"
	}
	platform := h.platforms.Resolve(host, facts, source, c.Query("refresh") == "1")
	if h.store != nil {
		stored, found, loadErr := h.store.Load(c.Request.Context(), host.ID)
		storedAt, parseErr := time.Parse(time.RFC3339Nano, stored.CheckedAt)
		if loadErr == nil && found && c.Query("refresh") != "1" && parseErr == nil && time.Since(storedAt) < 5*time.Minute {
			platform = stored
		} else if saveErr := h.store.Save(c.Request.Context(), platform); saveErr != nil {
			// A cache persistence failure must not hide an otherwise valid host
			// context; the in-memory snapshot remains authoritative for this call.
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success":     true,
		"hostId":      host.ID,
		"host":        mapHost(host),
		"agent":       capabilities.Agent,
		"system":      capabilities.System,
		"software":    capabilities.Software,
		"services":    capabilities.Services,
		"connection":  connection,
		"platform":    platform,
		"health":      gin.H{"enabled": host.Enabled, "status": connectionStatus, "lastHeartbeat": capabilities.Agent.LastHeartbeat},
		"permissions": permissions,
	})
}

func (h *HostHandler) Services(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.agentService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "agent capability service unavailable"})
		return
	}
	items, err := h.agentService.ListServices(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": c.Param("hostId"), "services": items})
}

func (h *HostHandler) ServiceLogs(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.agentService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "agent capability service unavailable"})
		return
	}
	lines, err := h.agentService.ServiceLogs(c.Request.Context(), actor, c.Param("hostId"), c.Param("serviceName"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": c.Param("hostId"), "service": c.Param("serviceName"), "readOnly": true, "lines": lines})
}

func (h *HostHandler) RestartService(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.agentService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "agent capability service unavailable"})
		return
	}
	var input generated.V8ServiceRestartRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid service restart request"})
		return
	}
	if err := h.agentService.RestartService(c.Request.Context(), actor, c.Param("hostId"), c.Param("serviceName"), input.Confirm); err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": c.Param("hostId"), "service": c.Param("serviceName"), "action": "restart", "confirmed": true})
}

func (h *HostHandler) ServiceAction(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.agentService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "agent capability service unavailable"})
		return
	}
	var input generated.V8ServiceActionRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid service action request"})
		return
	}
	if input.HostID != c.Param("hostId") || input.ServiceName != c.Param("serviceName") {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "service target does not match request path"})
		return
	}
	report, err := h.agentService.ServiceActionWithReport(c.Request.Context(), actor, c.Param("hostId"), c.Param("serviceName"), input.Action, input.Confirm)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	// The request itself succeeded; report.ok says whether the service ended
	// up where the action should have left it.
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": c.Param("hostId"), "service": c.Param("serviceName"), "action": input.Action, "confirmed": true, "report": report})
}

func actorFromContext(c *gin.Context) (hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, false
	}
	return hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func writeServiceError(c *gin.Context, err error) {
	attachCause(c, err)
	if errors.Is(err, hosts.ErrDenied) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	if errors.Is(err, hosts.ErrHostNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	if errors.Is(err, remote.ErrSSHHostKey) {
		message, detail := hostKeyErrorBody(err)
		body := gin.H{"success": false, "message": message, "code": "SSH_HOST_KEY"}
		if detail != nil {
			body["hostKey"] = detail
		}
		c.JSON(http.StatusPreconditionFailed, body)
		return
	}
	if errors.Is(err, remote.ErrSSHAuth) {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "SSH authentication failed; verify the host credential and retry"})
		return
	}
	if errors.Is(err, remote.ErrCredentialMissing) {
		c.JSON(http.StatusFailedDependency, gin.H{"success": false, "message": "SSH credential is unavailable; select or recreate the host credential"})
		return
	}
	if errors.Is(err, remote.ErrTimeout) {
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "SSH connection timed out; verify the target and retry"})
		return
	}
	if errors.Is(err, remote.ErrSSHConnect) {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "SSH connection failed; verify the address, port, and firewall"})
		return
	}
	if errors.Is(err, hostoperations.ErrConfirmation) || errors.Is(err, hostoperations.ErrInvalidRequest) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host service operation"})
		return
	}
	if errors.Is(err, hostoperations.ErrUnavailable) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host service operation unavailable"})
		return
	}
	if agentOffline(err) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": agentOfflineMessage})
		return
	}
	// An Agent answers an operation it does not know this way: an older
	// version, or a system it does not exist on. Nothing failed.
	if err != nil && err.Error() == "operation is not allowed" {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这台主机的 Agent 不支持这项操作（版本较旧，或操作系统不适用）"})
		return
	}
	// Containers, WSL 1 and some minimal systems run without systemd:
	// systemctl cannot work there, which is a fact about the host and not a
	// panel failure.
	if err != nil && noSystemd(err.Error()) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "NO_SYSTEMD", "message": "这台主机没有使用 systemd（例如容器或 WSL 1），无法在这里管理系统服务"})
		return
	}
	if requestGone(c) {
		return
	}
	// The response stays generic; the log keeps the reason.
	logctx.Error(logctx.With(c.Request.Context(), logctx.Fields{Host: c.Param("hostId")}), "host service failed", "error", err)
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "host service unavailable"})
}

// noSystemd tells systemctl's own "there is no systemd here" answers.
func noSystemd(text string) bool {
	return strings.Contains(text, "not been booted with systemd") || strings.Contains(text, "systemctl: command not found") || strings.Contains(text, "Failed to connect to bus")
}

func writeHostError(c *gin.Context, err error) {
	// Keep the API contract generic so database/credential details never reach
	// the browser, but retain a server-side diagnostic for real acceptance and
	// operator troubleshooting. The request ID in the gateway log correlates
	// this line without exposing secret values.
	if err != nil {
		logctx.Error(logctx.With(c.Request.Context(), logctx.Fields{Host: c.Param("hostId")}), "host change failed", "error", err)
	}
	if errors.Is(err, hosts.ErrDenied) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	if errors.Is(err, hosts.ErrManagedHost) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "this host is managed by VM Lab; use the VM workspace controls"})
		return
	}
	if errors.Is(err, hosts.ErrInvalidHost) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host request"})
		return
	}
	c.JSON(http.StatusConflict, gin.H{"success": false, "message": "host could not be saved"})
}

func hostFromInput(input generated.V8HostInput) hosts.Host {
	return hosts.Host{
		ID: input.ID, Name: input.Name, Address: input.Address, ConnectionMode: input.ConnectionMode,
		OS: input.OS, Environment: input.Environment, MonitorType: input.MonitorType,
		SSHPort: input.SSHPort, RDPPort: input.RDPPort, CredentialID: input.CredentialId,
		Enabled: input.Enabled != nil && *input.Enabled,
	}
}

func mapHosts(items []hosts.Host) []generated.V8Host {
	result := make([]generated.V8Host, 0, len(items))
	for _, item := range items {
		result = append(result, mapHost(item))
	}
	return result
}

func mapHost(item hosts.Host) generated.V8Host {
	return generated.V8Host{ID: item.ID, Name: item.Name, Address: item.Address, ConnectionMode: item.ConnectionMode, OS: item.OS, Environment: item.Environment, MonitorType: item.MonitorType, SSHPort: item.SSHPort, RDPPort: item.RDPPort, Enabled: item.Enabled}
}
