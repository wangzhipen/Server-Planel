package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type DesktopHandler struct {
	service     *remote.RemoteDesktopService
	rdpRenderer func(context.Context) bool
}

func NewDesktopHandler(service *remote.RemoteDesktopService) *DesktopHandler {
	return &DesktopHandler{service: service}
}

// WithRDPRenderer reports whether the browser can render RDP (guacd is up).
func (h *DesktopHandler) WithRDPRenderer(available func(context.Context) bool) *DesktopHandler {
	h.rdpRenderer = available
	return h
}

func RegisterDesktopRoutes(group *gin.RouterGroup, handler *DesktopHandler) {
	group.GET(generated.GinPath("desktop.capabilities"), handler.Capabilities)
	group.GET(generated.GinPath("desktop.status"), handler.Status)
	group.POST(generated.GinPath("desktop.sessions.create"), handler.Create)
	group.GET(generated.GinPath("desktop.sessions.detail"), handler.Detail)
	group.DELETE(generated.GinPath("desktop.sessions.delete"), handler.Delete)
	group.POST(generated.GinPath("desktop.provision"), handler.Provision)
}

func (h *DesktopHandler) Status(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "remote desktop service unavailable"})
		return
	}
	target := remote.DesktopTarget{Mode: remote.DesktopTargetMode(strings.ToLower(strings.TrimSpace(c.Query("targetMode")))), Host: strings.TrimSpace(c.Query("targetHost"))}
	if value := strings.TrimSpace(c.Query("targetPort")); value != "" {
		var port int
		if _, err := fmt.Sscanf(value, "%d", &port); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "desktop target port is invalid"})
			return
		}
		target.Port = port
	}
	status, err := h.service.Status(c.Request.Context(), actor, c.Param("hostId"), target)
	if err != nil {
		writeDesktopError(c, err)
		return
	}
	body := mapDesktopStatus(status)
	body["rdpRenderer"] = h.rdpRenderer != nil && h.rdpRenderer(c.Request.Context())
	c.JSON(http.StatusOK, body)
}

func (h *DesktopHandler) Capabilities(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "remote desktop service unavailable"})
		return
	}
	hostID := c.Param("hostId")
	capability, err := h.service.Capability(c.Request.Context(), actor, hostID)
	if err != nil {
		writeDesktopError(c, err)
		return
	}
	protocols := map[string]any{}
	for _, protocol := range []remote.DesktopProtocol{remote.ProtocolRDP, remote.ProtocolVNC} {
		if value, exists := capability.Protocols[protocol]; exists {
			protocols[string(protocol)] = value
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "supported": capability.Supported, "recommendedProtocol": string(capability.PreferredProtocol), "protocols": protocols, "reason": capability.Reason})
}

func (h *DesktopHandler) Create(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "remote desktop service unavailable"})
		return
	}
	var input generated.V8DesktopSessionRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid desktop session request"})
		return
	}
	if len(input.Password) > 512 || len(input.Username) > 256 || len(input.Domain) > 256 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "desktop credential is too long"})
		return
	}
	protocol := remote.DesktopProtocol(strings.ToLower(strings.TrimSpace(input.Protocol)))
	if protocol == "" {
		protocol = remote.ProtocolAuto
	}
	if input.Width < 0 || input.Width > 3840 || input.Height < 0 || input.Height > 2160 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "desktop dimensions are invalid"})
		return
	}
	target := remote.DesktopTarget{Mode: remote.TargetLocal}
	if input.Target.Mode != "" {
		target = remote.DesktopTarget{Mode: remote.DesktopTargetMode(strings.ToLower(strings.TrimSpace(input.Target.Mode))), Host: strings.TrimSpace(input.Target.Host), Port: input.Target.Port}
	}
	session, err := h.service.ConnectAsWithTarget(c.Request.Context(), actor, c.Param("hostId"), protocol, remote.Credential{Username: input.Username, Password: input.Password, Domain: input.Domain}, target)
	if err != nil {
		writeDesktopError(c, err)
		return
	}
	// Dimensions are browser hints only; never persist or echo credentials.
	if input.Width > 0 {
		session.Width = input.Width
	}
	if input.Height > 0 {
		session.Height = input.Height
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "session": mapDesktopSession(session)})
}

func (h *DesktopHandler) Detail(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "remote desktop service unavailable"})
		return
	}
	session, err := h.service.Get(actor.ID, c.Param("sessionId"))
	if err != nil {
		writeDesktopError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "session": mapDesktopSession(session)})
}

func (h *DesktopHandler) Delete(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "remote desktop service unavailable"})
		return
	}
	if _, err := h.service.Get(actor.ID, c.Param("sessionId")); err != nil {
		writeDesktopError(c, err)
		return
	}
	h.service.Close(c.Param("sessionId"))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DesktopHandler) Provision(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "desktop provisioning requires administrator access"})
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "remote desktop service unavailable"})
		return
	}
	var input generated.V8DesktopProvisionRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid desktop provision request"})
		return
	}
	if input.Password != "" {
		if !input.Confirm {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "state": "confirmation_required", "message": "desktop provisioning requires confirm=true"})
			return
		}
		result, err := h.service.ProvisionDirect(c.Request.Context(), actor, c.Param("hostId"), remote.DirectProvisionRequest{Password: input.Password, Desktop: strings.ToLower(strings.TrimSpace(input.Desktop))})
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{"success": false, "state": result.State, "message": result.Message})
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"success": true, "state": result.State, "message": result.Message})
		return
	}
	result, err := h.service.Provision(c.Request.Context(), actor, c.Param("hostId"), remote.DesktopProtocol(strings.ToLower(strings.TrimSpace(input.Provider))), input.Confirm)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "state": result.State, "message": result.Message})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "state": result.State, "message": result.Message})
}

func mapDesktopSession(session remote.Session) generated.V8DesktopSession {
	return generated.V8DesktopSession{ID: session.ID, HostID: session.HostID, Protocol: string(session.Protocol), Provider: session.Provider, Status: session.Status, WebsocketPath: session.WebSocketPath, CreatedAt: session.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"), ExpiresAt: session.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z07:00")}
}

func mapDesktopStatus(status remote.RemoteDesktopStatus) gin.H {
	return gin.H{"success": true, "hostId": status.HostID, "agentOnline": status.AgentOnline, "transport": status.Transport, "relayOnline": status.RelayOnline, "recommendedProtocol": string(status.RecommendedProtocol), "target": status.Target, "vnc": status.VNC, "rdp": status.RDP, "desktopReady": status.DesktopReady, "state": status.State, "reasonCode": status.ReasonCode, "reason": status.Reason, "updatedAt": status.UpdatedAt.UTC().Format(time.RFC3339Nano), "revision": status.Revision}
}

func writeDesktopError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, remote.ErrInvalidTarget):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "desktop target is invalid"})
	case errors.Is(err, remote.ErrInvalidProtocol):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid desktop protocol"})
	case errors.Is(err, remote.ErrUnsupportedProtocol):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "desktop protocol unavailable"})
	case errors.Is(err, remote.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "desktop provider unavailable"})
	case errors.Is(err, remote.ErrSessionUnavailable):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "desktop session unavailable"})
	default:
		// Preserve the established host authorization semantics without exposing
		// provider internals or credentials.
		if principal, exists := server.CurrentPrincipal(c); !exists || principal.ID == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		} else {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "desktop request denied"})
		}
	}
}
