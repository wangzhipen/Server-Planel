package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/aieval"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

// AIWorkflowHandler exposes durable multi-step AI Agent workflow routes,
// World Model dependency graph, Incident Agent investigations, and Trace-to-Eval
// regression exports (all owner/permission scoped).
type AIWorkflowHandler struct {
	Core    *ai.Service
	Hosts   *hosts.AccessResolver
	K8s     *k8s.Service
	Backups *backupcenter.Service
}

func RegisterAIWorkflowRoutes(group *gin.RouterGroup, handler *AIWorkflowHandler) {
	group.GET(generated.GinPath("ai.workflows.list"), handler.List)
	group.POST(generated.GinPath("ai.workflows.create"), handler.Create)
	group.GET(generated.GinPath("ai.workflows.get"), handler.Get)
	group.POST(generated.GinPath("ai.workflows.approve"), handler.Approve)
	group.POST(generated.GinPath("ai.workflows.pause"), handler.Pause)
	group.POST(generated.GinPath("ai.workflows.resume"), handler.Resume)
	group.POST(generated.GinPath("ai.workflows.rollback"), handler.Rollback)
	group.POST(generated.GinPath("ai.workflows.export_eval"), handler.ExportEval)
	group.GET(generated.GinPath("ai.worldmodel.get"), handler.WorldModel)
	group.GET(generated.GinPath("ai.incidents.list"), handler.ListIncidents)
	group.POST(generated.GinPath("ai.incidents.investigate"), handler.InvestigateIncident)
}

func (h *AIWorkflowHandler) actor(c *gin.Context) (string, string, bool) {
	if h == nil || h.Core == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "ai workflow service unavailable"})
		return "", "", false
	}
	user, ok := actorFromContext(c)
	if !ok || strings.TrimSpace(user.ID) == "" {
		return "", "", false
	}
	return user.ID, user.Role, true
}

func (h *AIWorkflowHandler) operator(c *gin.Context) (string, string, bool) {
	id, role, ok := h.actor(c)
	if ok && hosts.RoleCap(role) < hosts.LevelOperate {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "workflow changes require operator access"})
		return "", "", false
	}
	return id, role, ok
}

// Never turn a malformed or null approval into the default contract.
func workflowBody[T any](c *gin.Context, out *T) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	var value *T
	if dec.Decode(&value) != nil || value == nil || dec.Decode(new(any)) != io.EOF {
		writeWorkflowError(c, ai.ErrWorkflowInvalid)
		return false
	}
	*out = *value
	return true
}

func writeWorkflowError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ai.ErrWorkflowConflict):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": ai.ErrWorkflowConflict.Error()})
	case errors.Is(err, ai.ErrWorkflowNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "workflow not found"})
	case errors.Is(err, ai.ErrWorkflowInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid workflow request"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "workflow operation failed"})
	}
}

func (h *AIWorkflowHandler) List(c *gin.Context) {
	userID, _, ok := h.actor(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	list, err := h.Core.ListWorkflows(c.Request.Context(), userID, c.Query("conversationId"), limit)
	if err != nil {
		writeWorkflowError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workflows": list})
}

func (h *AIWorkflowHandler) Create(c *gin.Context) {
	userID, _, ok := h.operator(c)
	if !ok {
		return
	}
	var input ai.WorkflowCreateInput
	if !workflowBody(c, &input) {
		return
	}
	wf, err := h.Core.CreateWorkflow(c.Request.Context(), userID, input)
	if err != nil {
		writeWorkflowError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workflow": wf})
}

func (h *AIWorkflowHandler) Get(c *gin.Context) {
	userID, _, ok := h.actor(c)
	if !ok {
		return
	}
	wf, err := h.Core.GetWorkflow(c.Request.Context(), userID, c.Param("workflowId"))
	if err != nil {
		writeWorkflowError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workflow": wf})
}

func (h *AIWorkflowHandler) Approve(c *gin.Context) {
	userID, role, ok := h.operator(c)
	if !ok {
		return
	}
	var input ai.WorkflowApproveInput
	if !workflowBody(c, &input) {
		return
	}
	if len(input.AutoStepIDs) > 0 {
		if len(input.AllowedHosts) != 1 || h.Hosts == nil {
			writeWorkflowError(c, ai.ErrWorkflowInvalid)
			return
		}
		host, err := h.Hosts.AuthorizeLevel(hosts.User{ID: userID, Role: role}, input.AllowedHosts[0], hosts.LevelOperate)
		if err != nil || !host.Enabled {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host operation not allowed"})
			return
		}
	}
	wf, err := h.Core.ApproveWorkflow(c.Request.Context(), userID, c.Param("workflowId"), input)
	if err != nil {
		writeWorkflowError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workflow": wf})
}

func (h *AIWorkflowHandler) Pause(c *gin.Context) {
	userID, _, ok := h.operator(c)
	if !ok {
		return
	}
	wf, err := h.Core.PauseWorkflow(c.Request.Context(), userID, c.Param("workflowId"))
	if err != nil {
		writeWorkflowError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workflow": wf})
}

func (h *AIWorkflowHandler) Resume(c *gin.Context) {
	userID, _, ok := h.operator(c)
	if !ok {
		return
	}
	wf, err := h.Core.ResumeWorkflow(c.Request.Context(), userID, c.Param("workflowId"))
	if err != nil {
		writeWorkflowError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workflow": wf})
}

func (h *AIWorkflowHandler) Rollback(c *gin.Context) {
	userID, _, ok := h.operator(c)
	if !ok {
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if !workflowBody(c, &input) {
		return
	}
	wf, err := h.Core.RollbackWorkflow(c.Request.Context(), userID, c.Param("workflowId"), input.Reason)
	if err != nil {
		writeWorkflowError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workflow": wf})
}

func (h *AIWorkflowHandler) ExportEval(c *gin.Context) {
	userID, _, ok := h.actor(c)
	if !ok {
		return
	}
	wf, err := h.Core.GetWorkflow(c.Request.Context(), userID, c.Param("workflowId"))
	if err != nil {
		writeWorkflowError(c, err)
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&input)
	tools := make([]string, 0, len(wf.Steps))
	for _, st := range wf.Steps {
		if st.Tool != "" {
			tools = append(tools, st.Tool)
		}
	}
	reason := input.Reason
	if reason == "" {
		reason = wf.RollbackReason
	}
	sc := aieval.ExportTraceToScenario(aieval.TraceExportInput{
		ID:            wf.ID,
		Goal:          wf.Goal,
		Scenario:      wf.Scenario,
		ToolsUsed:     tools,
		FailureReason: reason,
	})
	c.JSON(http.StatusOK, gin.H{"success": true, "scenario": sc})
}

func (h *AIWorkflowHandler) WorldModel(c *gin.Context) {
	userID, role, ok := h.actor(c)
	if !ok {
		return
	}
	user := hosts.User{ID: userID, Role: role}
	g := aiops.WorldGraph{
		GeneratedAt: time.Now().UTC(),
		Nodes:       []aiops.WorldNode{},
		Edges:       []aiops.WorldEdge{},
	}
	if h.Hosts != nil {
		if list, err := h.Hosts.AccessibleHosts(user); err == nil {
			for _, item := range list {
				st := "enabled"
				if !item.Enabled {
					st = "disabled"
				}
				g.Nodes = append(g.Nodes, aiops.WorldNode{
					ID:     "host:" + item.ID,
					Kind:   "host",
					Name:   item.Name,
					Status: st,
					Meta:   map[string]string{"address": item.Address},
				})
			}
		}
	}
	if h.K8s != nil {
		if clusters, err := h.K8s.Clusters(c.Request.Context(), user); err == nil {
			for _, cl := range clusters {
				cid := "k8s:" + cl.ID
				g.Nodes = append(g.Nodes, aiops.WorldNode{
					ID:     cid,
					Kind:   "k8s_cluster",
					Name:   cl.Name,
					Status: cl.Status,
					Meta:   map[string]string{"version": cl.Version},
				})
				if cl.HostID != "" {
					g.Edges = append(g.Edges, aiops.WorldEdge{From: cid, To: "host:" + cl.HostID, Relation: "runs_on"})
				}
			}
		}
	}
	if h.Backups != nil {
		if policies, err := h.Backups.ListPoliciesForActor(c.Request.Context(), user); err == nil {
			for _, p := range policies {
				pid := "backup:" + p.ID
				st := "disabled"
				if p.Enabled {
					st = "enabled"
				}
				g.Nodes = append(g.Nodes, aiops.WorldNode{
					ID:     pid,
					Kind:   "backup_policy",
					Name:   p.Name,
					Status: st,
					Meta:   map[string]string{"schedule": p.Schedule, "kind": string(p.Source.Kind)},
				})
				if p.Source.HostID != "" && p.Enabled {
					g.Edges = append(g.Edges, aiops.WorldEdge{From: "host:" + p.Source.HostID, To: pid, Relation: "protected_by"})
				}
			}
		}
	}
	resp := gin.H{
		"success":       true,
		"graph":         g,
		"promptContext": aiops.RenderWorldPromptContext(g, 1400),
	}
	if focus := strings.TrimSpace(c.Query("focus")); focus != "" {
		resp["impact"] = aiops.ComputeImpact(g, focus)
	}
	c.JSON(http.StatusOK, resp)
}

func (h *AIWorkflowHandler) ListIncidents(c *gin.Context) {
	if _, _, ok := h.actor(c); !ok {
		return
	}
	user, _ := actorFromContext(c)
	all := aiauto.RecentIncidents(20)
	if user.Role == "admin" {
		c.JSON(http.StatusOK, gin.H{"success": true, "incidents": all})
		return
	}
	visible := map[string]bool{}
	if h.Hosts != nil {
		if items, err := h.Hosts.AccessibleHosts(user); err == nil {
			for _, item := range items {
				visible[item.ID] = true
			}
		}
	}
	filtered := make([]aiauto.IncidentInvestigation, 0, len(all))
	for _, inv := range all {
		if inv.Signal.HostID != "" && visible[inv.Signal.HostID] {
			filtered = append(filtered, inv)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "incidents": filtered})
}

func (h *AIWorkflowHandler) InvestigateIncident(c *gin.Context) {
	if _, _, ok := h.actor(c); !ok {
		return
	}
	user, _ := actorFromContext(c)
	if user.Role != "admin" && user.Role != "member" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "operator access required"})
		return
	}
	var input aiauto.IncidentSignal
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.Title) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "incident title is required"})
		return
	}
	if user.Role != "admin" && strings.TrimSpace(input.HostID) != "" && h.Hosts != nil {
		allowed := false
		if items, err := h.Hosts.AccessibleHosts(user); err == nil {
			for _, item := range items {
				if item.ID == strings.TrimSpace(input.HostID) {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return
		}
	}
	inv := aiauto.InvestigateIncident(c.Request.Context(), input, aiauto.IncidentEvidenceProviders{})
	c.JSON(http.StatusOK, gin.H{"success": true, "investigation": inv})
}
