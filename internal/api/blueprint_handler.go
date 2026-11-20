package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/blueprint"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// BlueprintHandler serves the blueprints (design B): the list, a plan (the
// checks and steps, changing nothing), starting a run, and a run's state,
// retry and undo. Each step's own route writes its audit row; the run
// writes one more for the whole.
type BlueprintHandler struct {
	Runner *blueprint.Runner
	Hosts  interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	Audit *audit.Service
}

func RegisterBlueprintRoutes(group *gin.RouterGroup, handler *BlueprintHandler) {
	group.GET(generated.GinPath("blueprints.list"), handler.List)
	group.GET(generated.GinPath("blueprints.runs"), handler.Runs)
	group.GET(generated.GinPath("blueprints.run.detail"), handler.Run)
	group.POST(generated.GinPath("blueprints.run.retry"), handler.Retry)
	group.POST(generated.GinPath("blueprints.run.undo"), handler.Undo)
	group.POST(generated.GinPath("blueprints.plan"), handler.Plan)
	group.POST(generated.GinPath("blueprints.run"), handler.Start)
}

func (h *BlueprintHandler) actor(c *gin.Context) (hosts.User, blueprint.Actor, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, blueprint.Actor{}, false
	}
	if h == nil || h.Runner == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "蓝图不可用"})
		return hosts.User{}, blueprint.Actor{}, false
	}
	user := hosts.User{ID: principal.ID, Role: principal.Role}
	return user, blueprint.Actor{ID: principal.ID, Admin: principal.Role == "admin"}, true
}

func (h *BlueprintHandler) blueprintError(c *gin.Context, err error) {
	attachCause(c, err)
	var invalid blueprint.InvalidError
	var blocked blueprint.BlockedError
	switch {
	case errors.As(err, &invalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": invalid.Error(), "problems": invalid.Problems})
	case errors.As(err, &blocked):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": blocked.Error(), "plan": blocked.Plan})
	case errors.Is(err, blueprint.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "没有这份蓝图"})
	case errors.Is(err, blueprint.ErrRunNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "没有这次运行"})
	case errors.Is(err, blueprint.ErrRunBusy), errors.Is(err, blueprint.ErrRunState), errors.Is(err, blueprint.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, blueprint.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": err.Error()})
	default:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": clipText(err.Error(), 300)})
	}
}

func (h *BlueprintHandler) List(c *gin.Context) {
	if _, _, ok := h.actor(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "blueprints": h.Runner.Catalog.List()})
}

func (h *BlueprintHandler) host(c *gin.Context, user hosts.User, hostID string) bool {
	if strings.TrimSpace(hostID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择主机"})
		return false
	}
	if h.Hosts != nil {
		if _, err := h.Hosts.AuthorizeHost(user, hostID); err != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return false
		}
	}
	return true
}

func values(raw map[string]any) blueprint.Values {
	out := blueprint.Values{}
	for key, value := range raw {
		switch typed := value.(type) {
		case string:
			out[key] = typed
		case float64:
			out[key] = strconv.FormatFloat(typed, 'f', -1, 64)
		}
	}
	return out
}

func (h *BlueprintHandler) Plan(c *gin.Context) {
	user, actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8BlueprintInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid blueprint request"})
		return
	}
	if !h.host(c, user, input.HostID) {
		return
	}
	item, err := h.Runner.Catalog.Get(c.Param("blueprintId"))
	if err != nil {
		h.blueprintError(c, err)
		return
	}
	given := values(input.Values)
	if missing := item.Missing(given); len(missing) > 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "plan": nil, "missing": missing})
		return
	}
	plan, err := h.Runner.Plan(c.Request.Context(), actor, item.ID, input.HostID, given)
	if err != nil {
		h.blueprintError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan, "missing": []blueprint.Param{}})
}

func (h *BlueprintHandler) Start(c *gin.Context) {
	user, actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8BlueprintRunInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid blueprint request"})
		return
	}
	if !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "需要确认计划后才能执行"})
		return
	}
	if user.Role == "readonly" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "只读账号只能查看计划"})
		return
	}
	if !h.host(c, user, input.HostID) {
		return
	}
	run, err := h.Runner.Start(c.Request.Context(), actor, c.Param("blueprintId"), input.HostID, values(input.Values))
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "blueprint.run", HostID: input.HostID, Target: c.Param("blueprintId") + " " + run.ID, Outcome: outcome, Message: clipText(runTitle(run, input.Values), 300)})
	if err != nil {
		h.blueprintError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run, "taskId": BlueprintTaskID(run.ID)})
}

// BlueprintTaskID is the task center entry that mirrors a run.
func BlueprintTaskID(runID string) string { return "blueprint-" + runID }

func runTitle(run blueprint.Run, raw map[string]any) string {
	for _, key := range []string{"domain", "database", "app"} {
		if value, ok := raw[key].(string); ok && value != "" {
			return run.Name.Zh + " · " + value
		}
	}
	return run.Name.Zh
}

func (h *BlueprintHandler) Runs(c *gin.Context) {
	_, actor, ok := h.actor(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	runs, err := h.Runner.List(c.Request.Context(), actor, blueprint.Filter{HostID: c.Query("hostId"), Status: c.Query("status"), Limit: limit})
	if err != nil {
		h.blueprintError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runs": runs})
}

func (h *BlueprintHandler) Run(c *gin.Context) {
	_, actor, ok := h.actor(c)
	if !ok {
		return
	}
	run, err := h.Runner.Get(c.Request.Context(), actor, c.Param("runId"))
	if err != nil {
		h.blueprintError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run, "taskId": BlueprintTaskID(run.ID)})
}

func (h *BlueprintHandler) Retry(c *gin.Context) {
	user, actor, ok := h.actor(c)
	if !ok {
		return
	}
	if user.Role == "readonly" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "只读账号只能查看计划"})
		return
	}
	run, err := h.Runner.Retry(c.Request.Context(), actor, c.Param("runId"))
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "blueprint.retry", HostID: run.HostID, Target: c.Param("runId"), Outcome: outcomeOf(err)})
	if err != nil {
		h.blueprintError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run, "taskId": BlueprintTaskID(run.ID)})
}

func (h *BlueprintHandler) Undo(c *gin.Context) {
	user, actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8BlueprintUndoInput
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "需要确认撤销"})
		return
	}
	if user.Role == "readonly" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "只读账号只能查看计划"})
		return
	}
	run, err := h.Runner.Undo(c.Request.Context(), actor, c.Param("runId"))
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "blueprint.undo", HostID: run.HostID, Target: c.Param("runId"), Outcome: outcomeOf(err)})
	if err != nil {
		h.blueprintError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "run": run, "taskId": BlueprintTaskID(run.ID)})
}
