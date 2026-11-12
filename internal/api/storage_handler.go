package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hoststorage"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// StorageHandler serves a host's disks, mounts and swap. Every route is for
// admins and every change is audited.
type StorageHandler struct {
	service *hoststorage.Service
	audit   *audit.Service
}

func NewStorageHandler(service *hoststorage.Service, auditService *audit.Service) *StorageHandler {
	return &StorageHandler{service: service, audit: auditService}
}

func RegisterStorageRoutes(group *gin.RouterGroup, handler *StorageHandler) {
	group.GET(generated.GinPath("storage.overview"), handler.Overview)
	group.POST(generated.GinPath("storage.mount"), handler.Mount)
	group.POST(generated.GinPath("storage.unmount"), handler.Unmount)
	group.POST(generated.GinPath("storage.format"), handler.Format)
	group.POST(generated.GinPath("storage.grow"), handler.Grow)
	group.POST(generated.GinPath("storage.swap.create"), handler.CreateSwap)
	group.PUT(generated.GinPath("storage.swap.resize"), handler.ResizeSwap)
	group.POST(generated.GinPath("storage.swap.remove"), handler.RemoveSwap)
	group.PUT(generated.GinPath("storage.swappiness"), handler.Swappiness)
	group.GET(generated.GinPath("storage.clock"), handler.Clock)
	group.PUT(generated.GinPath("storage.clock.hostname"), handler.Hostname)
	group.PUT(generated.GinPath("storage.clock.timezone"), handler.Timezone)
	group.PUT(generated.GinPath("storage.clock.ntp"), handler.NTP)
	group.POST(generated.GinPath("storage.clock.sync"), handler.SyncClock)
}

func (h *StorageHandler) ready(c *gin.Context) (server.Principal, hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, hosts.User{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, hosts.User{}, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "storage management is unavailable"})
		return server.Principal{}, hosts.User{}, false
	}
	return principal, hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func (h *StorageHandler) record(c *gin.Context, principal server.Principal, action, target string, err error) {
	outcome, message := "success", ""
	if err != nil {
		outcome, message = "failure", err.Error()
		if len(message) > 300 {
			message = message[:300]
		}
	}
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "storage." + action, HostID: c.Param("hostId"), Target: target, Outcome: outcome, Message: message})
}

func writeStorageError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, hoststorage.ErrInvalid):
		message := err.Error()
		if _, reason, ok := strings.Cut(message, ": "); ok {
			message = reason
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": message})
	case errors.Is(err, hoststorage.ErrFailed):
		message := err.Error()
		if _, reason, ok := strings.Cut(message, ": "); ok {
			message = reason
		}
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": message})
	case errors.Is(err, hoststorage.ErrUnsupported):
		message := err.Error()
		if _, reason, ok := strings.Cut(message, ": "); ok {
			message = reason
		}
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": message})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	case errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "主机执行超时"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

func (h *StorageHandler) Overview(c *gin.Context) {
	if _, user, ok := h.ready(c); ok {
		overview, err := h.service.Overview(c.Request.Context(), user, c.Param("hostId"))
		if err != nil {
			writeStorageError(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"success": true, "storage": overview})
	}
}

// change binds the body, runs one change, records it and answers.
func storageChange[T any](h *StorageHandler, c *gin.Context, action string, target func(T) string, run func(context.Context, hosts.User, string, T) (hoststorage.Result, error)) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input T
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	result, err := run(c.Request.Context(), user, c.Param("hostId"), input)
	h.record(c, principal, action, target(input), err)
	if err != nil {
		writeStorageError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *StorageHandler) Mount(c *gin.Context) {
	storageChange(h, c, "mount", func(r hoststorage.MountRequest) string { return r.Device + " " + r.Mountpoint }, h.serviceOrNil().Mount)
}

func (h *StorageHandler) Unmount(c *gin.Context) {
	storageChange(h, c, "unmount", func(r hoststorage.UnmountRequest) string { return r.Mountpoint }, h.serviceOrNil().Unmount)
}

func (h *StorageHandler) Format(c *gin.Context) {
	storageChange(h, c, "format", func(r hoststorage.FormatRequest) string { return r.Device + " " + r.FSType }, h.serviceOrNil().Format)
}

func (h *StorageHandler) Grow(c *gin.Context) {
	storageChange(h, c, "grow", func(r hoststorage.GrowRequest) string { return r.Mountpoint }, h.serviceOrNil().Grow)
}

func swapTarget(r hoststorage.SwapRequest) string {
	path := r.Path
	if path == "" {
		path = "/swapfile"
	}
	if r.SizeMB > 0 {
		return path + " " + strconv.Itoa(r.SizeMB) + "MiB"
	}
	return path
}

func (h *StorageHandler) CreateSwap(c *gin.Context) {
	storageChange(h, c, "swap.create", swapTarget, h.serviceOrNil().CreateSwap)
}

func (h *StorageHandler) ResizeSwap(c *gin.Context) {
	storageChange(h, c, "swap.resize", swapTarget, h.serviceOrNil().ResizeSwap)
}

func (h *StorageHandler) RemoveSwap(c *gin.Context) {
	storageChange(h, c, "swap.remove", swapTarget, h.serviceOrNil().RemoveSwap)
}

type swappinessRequest struct {
	Value *int `json:"value"`
}

func (h *StorageHandler) Swappiness(c *gin.Context) {
	storageChange(h, c, "swappiness", func(r swappinessRequest) string {
		if r.Value == nil {
			return ""
		}
		return strconv.Itoa(*r.Value)
	}, func(ctx context.Context, user hosts.User, hostID string, r swappinessRequest) (hoststorage.Result, error) {
		if r.Value == nil {
			return hoststorage.Result{}, fmt.Errorf("%w: 请填写 0 到 100 之间的数值", hoststorage.ErrInvalid)
		}
		return h.service.SetSwappiness(ctx, user, hostID, *r.Value)
	})
}

// serviceOrNil lets the method values above be taken before ready() has
// checked the handler; ready() answers 503 before any of them runs.
func (h *StorageHandler) serviceOrNil() *hoststorage.Service {
	if h == nil || h.service == nil {
		return &hoststorage.Service{}
	}
	return h.service
}

// ---- host name, time zone and time synchronisation ----

func (h *StorageHandler) Clock(c *gin.Context) {
	if _, user, ok := h.ready(c); ok {
		clock, err := h.service.Clock(c.Request.Context(), user, c.Param("hostId"))
		if err != nil {
			writeStorageError(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"success": true, "clock": clock})
	}
}

type hostnameRequest struct {
	Hostname string `json:"hostname"`
}

type timezoneRequest struct {
	Timezone string `json:"timezone"`
}

func (h *StorageHandler) Hostname(c *gin.Context) {
	storageChange(h, c, "hostname", func(r hostnameRequest) string { return r.Hostname }, func(ctx context.Context, user hosts.User, hostID string, r hostnameRequest) (hoststorage.Result, error) {
		return h.service.SetHostname(ctx, user, hostID, r.Hostname)
	})
}

func (h *StorageHandler) Timezone(c *gin.Context) {
	storageChange(h, c, "timezone", func(r timezoneRequest) string { return r.Timezone }, func(ctx context.Context, user hosts.User, hostID string, r timezoneRequest) (hoststorage.Result, error) {
		return h.service.SetTimezone(ctx, user, hostID, r.Timezone)
	})
}

func (h *StorageHandler) NTP(c *gin.Context) {
	storageChange(h, c, "ntp", func(r hoststorage.NTPChange) string {
		state := "off"
		if r.Enabled {
			state = "on"
		}
		return strings.TrimSpace(state + " " + strings.Join(r.Servers, " "))
	}, h.serviceOrNil().SetNTP)
}

func (h *StorageHandler) SyncClock(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	result, err := h.service.SyncNow(c.Request.Context(), user, c.Param("hostId"))
	h.record(c, principal, "ntp.sync", "", err)
	if err != nil {
		writeStorageError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}
