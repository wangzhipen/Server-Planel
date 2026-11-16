package api

import (
	"errors"
	"net/http"
	"strconv"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
	"github.com/gin-gonic/gin"
)

// TrialHandler lists trials and lets a person keep or revert one (F2).
type TrialHandler struct {
	Trials *trial.Service
	Audit  *audit.Service
	// CanHost reports whether a user may see a host's trials.
	CanHost func(user hosts.User, hostID string) bool
}

func RegisterTrialRoutes(group *gin.RouterGroup, handler *TrialHandler) {
	group.GET(generated.GinPath("trials.list"), handler.List)
	group.POST(generated.GinPath("trials.keep"), handler.Keep)
	group.POST(generated.GinPath("trials.revert"), handler.Revert)
}

func (h *TrialHandler) ready(c *gin.Context) (hosts.User, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return hosts.User{}, false
	}
	if h == nil || h.Trials == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "trials unavailable"})
		return hosts.User{}, false
	}
	return actor, true
}

func (h *TrialHandler) canSee(actor hosts.User, hostID string) bool {
	switch {
	case actor.Role == "admin":
		return true
	case hostID == "":
		// Cluster trials have no host; only admins see them.
		return false
	default:
		return h.CanHost != nil && h.CanHost(actor, hostID)
	}
}

// List is ?hostId= (optional), ?open=1 for unfinished ones, ?limit= (≤200).
func (h *TrialHandler) List(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	hostID := c.Query("hostId")
	if hostID != "" && !h.canSee(actor, hostID) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "no access to this host"})
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	list, err := h.Trials.List(c.Request.Context(), trial.Filter{HostID: hostID, Open: c.Query("open") == "1", Limit: limit})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "trials unavailable"})
		return
	}
	visible := make([]trial.Trial, 0, len(list))
	for _, item := range list {
		if h.canSee(actor, item.HostID) {
			visible = append(visible, item)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "trials": visible, "kinds": h.Trials.Registry.Kinds()})
}

func (h *TrialHandler) Keep(c *gin.Context)   { h.decide(c, false) }
func (h *TrialHandler) Revert(c *gin.Context) { h.decide(c, true) }

func (h *TrialHandler) decide(c *gin.Context, revert bool) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	if actor.Role == "readonly" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "只读账号不能处理试用期"})
		return
	}
	id := c.Param("id")
	ctx := c.Request.Context()
	current, err := h.Trials.Get(ctx, id)
	if err != nil || !h.canSee(actor, current.HostID) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "这个试用期不存在"})
		return
	}
	action, call := "trial.keep", h.Trials.Keep
	if revert {
		action, call = "trial.revert", h.Trials.Revert
	}
	result, err := call(ctx, id, actor.ID)
	message := result.VerdictReason
	if err != nil {
		message = err.Error()
	}
	audit.RecordBestEffort(ctx, h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, Target: current.Kind + ":" + current.Object, HostID: current.HostID, Outcome: outcomeOf(err), Message: message})
	switch {
	case errors.Is(err, trial.ErrNothingToKeep), errors.Is(err, trial.ErrNotOpen):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error(), "trial": result})
	case err != nil && result.State == trial.RevertFailed:
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error(), "trial": result})
	case err != nil:
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "trial": result})
	}
}
