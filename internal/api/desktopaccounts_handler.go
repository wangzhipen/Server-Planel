package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/desktopaccounts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// DesktopAccountsHandler manages remote desktop sign-in accounts (admin).
type DesktopAccountsHandler struct {
	service *desktopaccounts.Service
	audit   *audit.Service
}

func NewDesktopAccountsHandler(service *desktopaccounts.Service, auditService *audit.Service) *DesktopAccountsHandler {
	return &DesktopAccountsHandler{service: service, audit: auditService}
}

func RegisterDesktopAccountRoutes(group *gin.RouterGroup, handler *DesktopAccountsHandler) {
	group.POST(generated.GinPath("desktop.accounts"), handler.List)
	group.POST(generated.GinPath("desktop.accountCreate"), handler.Create)
	group.POST(generated.GinPath("desktop.accountPassword"), handler.Password)
	group.POST(generated.GinPath("desktop.accountDelete"), handler.Delete)
	group.POST(generated.GinPath("desktop.accountTest"), handler.Test)
	group.POST(generated.GinPath("desktop.rdpEnable"), handler.EnableRDP)
	group.POST(generated.GinPath("desktop.install"), handler.InstallDesktop)
}

type desktopAccountInput struct {
	HostID   string `json:"hostId"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (h *DesktopAccountsHandler) input(c *gin.Context) (server.Principal, desktopAccountInput, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, desktopAccountInput{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, desktopAccountInput{}, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "desktop accounts are unavailable"})
		return server.Principal{}, desktopAccountInput{}, false
	}
	var input desktopAccountInput
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return server.Principal{}, desktopAccountInput{}, false
	}
	return principal, input, true
}

func writeDesktopAccountError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, desktopaccounts.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, desktopaccounts.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "这台主机暂时无法管理桌面账号（Agent 离线或不支持）"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

func (h *DesktopAccountsHandler) record(c *gin.Context, principal server.Principal, action string, input desktopAccountInput) {
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: input.HostID, Target: input.Name, Outcome: "success"})
}

func (h *DesktopAccountsHandler) List(c *gin.Context) {
	_, input, ok := h.input(c)
	if !ok {
		return
	}
	overview, err := h.service.List(c.Request.Context(), input.HostID)
	if err != nil {
		writeDesktopAccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "overview": overview})
}

func (h *DesktopAccountsHandler) Create(c *gin.Context) {
	principal, input, ok := h.input(c)
	if !ok {
		return
	}
	if err := h.service.Create(c.Request.Context(), input.HostID, input.Name, input.Password); err != nil {
		writeDesktopAccountError(c, err)
		return
	}
	h.record(c, principal, "desktop.account.create", input)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DesktopAccountsHandler) Password(c *gin.Context) {
	principal, input, ok := h.input(c)
	if !ok {
		return
	}
	if err := h.service.SetPassword(c.Request.Context(), input.HostID, input.Name, input.Password); err != nil {
		writeDesktopAccountError(c, err)
		return
	}
	h.record(c, principal, "desktop.account.password", input)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DesktopAccountsHandler) Delete(c *gin.Context) {
	principal, input, ok := h.input(c)
	if !ok {
		return
	}
	if err := h.service.Delete(c.Request.Context(), input.HostID, input.Name); err != nil {
		writeDesktopAccountError(c, err)
		return
	}
	h.record(c, principal, "desktop.account.delete", input)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DesktopAccountsHandler) Test(c *gin.Context) {
	principal, input, ok := h.input(c)
	if !ok {
		return
	}
	result, err := h.service.Test(c.Request.Context(), input.HostID, input.Name, input.Password)
	if err != nil {
		writeDesktopAccountError(c, err)
		return
	}
	h.record(c, principal, "desktop.account.test", input)
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *DesktopAccountsHandler) InstallDesktop(c *gin.Context) {
	principal, input, ok := h.input(c)
	if !ok {
		return
	}
	if err := h.service.InstallDesktop(c.Request.Context(), input.HostID); err != nil {
		writeDesktopAccountError(c, err)
		return
	}
	h.record(c, principal, "desktop.environment.install", input)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DesktopAccountsHandler) EnableRDP(c *gin.Context) {
	principal, input, ok := h.input(c)
	if !ok {
		return
	}
	if err := h.service.EnableRDP(c.Request.Context(), input.HostID); err != nil {
		writeDesktopAccountError(c, err)
		return
	}
	h.record(c, principal, "desktop.rdp.enable", input)
	c.JSON(http.StatusOK, gin.H{"success": true})
}
