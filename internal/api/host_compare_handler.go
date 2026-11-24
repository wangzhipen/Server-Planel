package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/changetrack"
	"github.com/dapenginfo/server-panel-v4/internal/hostcompare"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/gin-gonic/gin"
)

// One host compared with another (O3): what only one has, what differs, and
// a plan that brings this host in line with the other.

type hostComparison struct {
	this, other hosts.Host
	differences []hostcompare.Difference
	fingerprint bool
	crossDistro bool
}

// compareHosts authorizes both hosts and compares them; it has answered
// the request when ok is false.
func (h *AssetChangesHandler) compareHosts(c *gin.Context, write bool, otherID string) (hosts.User, hostComparison, bool) {
	user, this, ok := h.host(c, write)
	if !ok {
		return user, hostComparison{}, false
	}
	otherID = strings.TrimSpace(otherID)
	if otherID == "" || otherID == this.ID {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "选择另一台主机来对比"})
		return user, hostComparison{}, false
	}
	other, err := h.Hosts.AuthorizeHost(user, otherID)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return user, hostComparison{}, false
	}
	if other.ID == "" {
		other.ID = otherID
	}
	ctx := c.Request.Context()
	thisItems, thisPrint := h.fingerprint(ctx, this.ID)
	otherItems, otherPrint := h.fingerprint(ctx, other.ID)
	thisState := hostcompare.Comparable(inventory.StableIndex(thisItems))
	otherState := hostcompare.Comparable(inventory.StableIndex(otherItems))
	rules := h.rulesOf(ctx, this.ID, other.ID)
	result := hostComparison{this: this, other: other, fingerprint: thisPrint && otherPrint}
	result.differences = hostcompare.Compare(thisState, otherState, rules)
	thisManager, otherManager := thisState["package\x00manager"], otherState["package\x00manager"]
	result.crossDistro = thisManager != "" && otherManager != "" && thisManager != otherManager
	return user, result, true
}

func (h *AssetChangesHandler) rulesOf(ctx context.Context, hostIDs ...string) []changetrack.IgnoreRule {
	out := []changetrack.IgnoreRule{}
	if h.Rules == nil {
		return out
	}
	for _, hostID := range hostIDs {
		if list, err := h.Rules.Rules(ctx, hostID); err == nil {
			// A rule of either host applies to the pair.
			for _, rule := range list {
				rule.HostID = ""
				out = append(out, rule)
			}
		}
	}
	return out
}

// HostCompare lists how this host differs from another one.
func (h *AssetChangesHandler) HostCompare(c *gin.Context) {
	_, result, ok := h.compareHosts(c, false, c.Query("with"))
	if !ok {
		return
	}
	alignable := 0
	for _, item := range result.differences {
		if item.Align != nil {
			alignable++
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true, "hostId": result.this.ID, "withId": result.other.ID, "withName": result.other.Name,
		"differences": result.differences, "alignable": alignable, "fingerprint": result.fingerprint, "crossDistro": result.crossDistro,
	})
}

type alignPlanInput struct {
	From string   `json:"from"`
	Keys []string `json:"keys"`
}

// AlignPlan turns the chosen differences into a plan that waits for the
// person's confirmation (L2) like any other multi-step plan; nothing runs
// here. Configuration files are never overwritten: they have no step.
func (h *AssetChangesHandler) AlignPlan(c *gin.Context) {
	var input alignPlanInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid align plan"})
		return
	}
	user, result, ok := h.compareHosts(c, true, input.From)
	if !ok {
		return
	}
	if user.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "只有管理员可以生成对齐计划"})
		return
	}
	if h.Plan == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI Ops service unavailable"})
		return
	}
	steps := hostcompare.Plan(result.differences, input.Keys)
	if len(steps) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "选中的差异里没有可以自动对齐的项"})
		return
	}
	if len(steps) > 32 {
		steps = steps[:32]
	}
	planSteps := make([]aiops.Step, len(steps))
	for i, step := range steps {
		planSteps[i] = aiops.Step{Tool: step.Tool, TargetHostID: result.this.ID, Arguments: step.Arguments}
	}
	goal := aiops.Goal{Intent: "align " + hostLabel(result.this) + " with " + hostLabel(result.other), TargetType: "host", HostIDs: []string{result.this.ID}, Resource: result.other.ID, DesiredState: "aligned", Risk: "L2"}
	plan, err := h.Plan(c.Request.Context(), user, aiops.PlanInput{Goal: goal, Steps: planSteps})
	if err != nil {
		writeAIOpsError(c, err)
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "host.align.plan", HostID: result.this.ID, Target: result.other.ID, Outcome: "planned", Message: plan.PlanID})
	c.JSON(http.StatusCreated, gin.H{"success": true, "plan": plan})
}

func hostLabel(host hosts.Host) string {
	if strings.TrimSpace(host.Name) != "" {
		return host.Name
	}
	return host.ID
}
