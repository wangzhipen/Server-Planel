package api

import (
	"encoding/json"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"io"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/vmlabdesktop"
	"github.com/gin-gonic/gin"
)

// VMLabDesktopHandler lists the labs in users' desktop clients and passes
// power actions to them (see package vmlabdesktop).
type VMLabDesktopHandler struct{ registry *vmlabdesktop.Registry }

func NewVMLabDesktopHandler(registry *vmlabdesktop.Registry) *VMLabDesktopHandler {
	return &VMLabDesktopHandler{registry: registry}
}

func RegisterVMLabDesktopRoutes(group *gin.RouterGroup, handler *VMLabDesktopHandler) {
	group.GET(generated.GinPath("vmlab.desktops"), handler.List)
	group.POST(generated.GinPath("vmlab.desktop.report"), handler.Report)
	group.POST(generated.GinPath("vmlab.desktop.action"), handler.Action)
}

func (h *VMLabDesktopHandler) List(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.registry == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "desktop lab registry unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "desktops": h.registry.List(actor.ID, actor.Role == "admin")})
}

func (h *VMLabDesktopHandler) Report(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.registry == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "desktop lab registry unavailable"})
		return
	}
	var body struct {
		Name         string                 `json:"name"`
		Client       string                 `json:"client"`
		Machines     []vmlabdesktop.Machine `json:"machines"`
		Results      []vmlabdesktop.Result  `json:"results"`
		LabReady     bool                   `json:"labReady"`
		OnBattery    bool                   `json:"onBattery"`
		DrillAllowed bool                   `json:"drillAllowed"`
	}
	dec := json.NewDecoder(io.LimitReader(c.Request.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid desktop lab report"})
		return
	}
	actions, err := h.registry.Report(actor.ID, c.Param("computerId"), body.Name, body.Client, body.Machines, body.Results)
	if err != nil {
		writeVMLabDesktopError(c, err)
		return
	}
	h.registry.SetStatus(actor.ID, c.Param("computerId"), vmlabdesktop.Status{LabReady: body.LabReady, OnBattery: body.OnBattery, DrillAllowed: body.DrillAllowed})
	if actions == nil {
		actions = []vmlabdesktop.Action{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "actions": actions})
}

func (h *VMLabDesktopHandler) Action(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var body struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 4096)).Decode(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid desktop lab action"})
		return
	}
	action, err := h.registry.Queue(actor.ID, actor.Role == "admin", c.Param("computerId"), c.Param("machineId"), body.Action)
	if err != nil {
		writeVMLabDesktopError(c, err)
		return
	}
	logctx.Info(c.Request.Context(), "vmlab desktop action", "action", body.Action, "machine", c.Param("machineId"), "computer", c.Param("computerId"))
	c.JSON(http.StatusAccepted, gin.H{"success": true, "action": action})
}

func writeVMLabDesktopError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, vmlabdesktop.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, vmlabdesktop.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, vmlabdesktop.ErrOffline):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "desktop_offline", "message": err.Error()})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	}
}
