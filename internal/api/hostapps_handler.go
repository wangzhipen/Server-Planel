package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostapps"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// HostAppsHandler serves the apps the panel runs as systemd services
// (projects and 「设为守护服务」). Admins only; changes are audited.
type HostAppsHandler struct {
	Service *hostapps.Service
	Audit   *audit.Service
}

func RegisterHostAppsRoutes(group *gin.RouterGroup, handler *HostAppsHandler) {
	group.GET(generated.GinPath("hostapps.list"), handler.List)
	group.POST(generated.GinPath("hostapps.create"), handler.Create)
	group.PUT(generated.GinPath("hostapps.update"), handler.Update)
	group.POST(generated.GinPath("hostapps.control"), handler.Control)
	group.POST(generated.GinPath("hostapps.delete"), handler.Delete)
	group.GET(generated.GinPath("hostapps.logs"), handler.Logs)
	group.GET(generated.GinPath("hostapps.env"), handler.Env)
	group.POST(generated.GinPath("hostapps.inspect"), handler.Inspect)
}

func (h *HostAppsHandler) ready(c *gin.Context) (server.Principal, hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, hosts.User{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, hosts.User{}, false
	}
	if h == nil || h.Service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "app hosting is unavailable"})
		return server.Principal{}, hosts.User{}, false
	}
	return principal, hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func (h *HostAppsHandler) record(c *gin.Context, principal server.Principal, action, target string, err error) {
	outcome, message := "success", ""
	if err != nil {
		outcome, message = "failure", err.Error()
		if len(message) > 300 {
			message = message[:300]
		}
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "apps." + action, HostID: c.Param("hostId"), Target: target, Outcome: outcome, Message: message})
}

func writeHostAppsError(c *gin.Context, err error) {
	reason := err.Error()
	for _, sentinel := range []error{hostapps.ErrInvalid, hostapps.ErrFailed, hostapps.ErrUnsupported, hostapps.ErrNotFound} {
		reason = strings.ReplaceAll(reason, sentinel.Error()+": ", "")
	}
	switch {
	case errors.Is(err, hostapps.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": reason})
	case errors.Is(err, hostapps.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": reason})
	case errors.Is(err, hostapps.ErrFailed):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": reason})
	case errors.Is(err, hostapps.ErrUnsupported):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": reason})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	case errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "主机执行超时"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

func specFrom(input generated.V8ManagedAppSpec) hostapps.Spec {
	return hostapps.Spec{Name: input.Name, Kind: input.Kind, Dir: input.Dir, Entry: input.Entry, Args: input.Args, Options: input.Options, Command: input.Command, User: input.User, Env: input.Env, Port: input.Port, Description: input.Description}
}

func (h *HostAppsHandler) List(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	apps, err := h.Service.List(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		writeHostAppsError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "apps": apps})
}

func (h *HostAppsHandler) save(c *gin.Context, create bool) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8ManagedAppSpec
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	spec := specFrom(input)
	if !create {
		spec.Name = c.Param("name")
	}
	app, log, err := h.Service.Save(c.Request.Context(), user, c.Param("hostId"), spec, create)
	action := map[bool]string{true: "create", false: "update"}[create]
	h.record(c, principal, action, spec.Name, err)
	if err != nil {
		writeHostAppsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "app": app, "log": log})
}

func (h *HostAppsHandler) Create(c *gin.Context) { h.save(c, true) }
func (h *HostAppsHandler) Update(c *gin.Context) { h.save(c, false) }

func (h *HostAppsHandler) Control(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8ManagedAppControl
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	name := c.Param("name")
	err := h.Service.Control(c.Request.Context(), user, c.Param("hostId"), name, input.Action)
	h.record(c, principal, input.Action, name, err)
	if err != nil {
		writeHostAppsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *HostAppsHandler) Delete(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8ManagedAppDelete
	name := c.Param("name")
	if c.ShouldBindJSON(&input) != nil || strings.TrimSpace(input.Confirm) != name {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请输入应用名称确认"})
		return
	}
	err := h.Service.Delete(c.Request.Context(), user, c.Param("hostId"), name)
	h.record(c, principal, "delete", name, err)
	if err != nil {
		writeHostAppsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *HostAppsHandler) Logs(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	lines, _ := strconv.Atoi(c.Query("lines"))
	log, err := h.Service.Logs(c.Request.Context(), user, c.Param("hostId"), c.Param("name"), lines)
	if err != nil {
		writeHostAppsError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "log": log})
}

func (h *HostAppsHandler) Env(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	env, err := h.Service.Env(c.Request.Context(), user, c.Param("hostId"), c.Param("name"))
	if err != nil {
		writeHostAppsError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "env": env})
}

func (h *HostAppsHandler) Inspect(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8ManagedAppInspect
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	project, err := h.Service.Inspect(c.Request.Context(), user, c.Param("hostId"), input.Dir)
	if err != nil {
		writeHostAppsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "project": project})
}
