package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
)

// fatigueWindow is the period the noisiest-rules check looks back over.
const fatigueWindow = 30 * 24 * time.Hour

// P95 reads a metric's 95th percentile on a host over the last days.
type P95 func(ctx context.Context, metric, hostID string) (float64, bool)

func RegisterAlertFatigueRoutes(group *gin.RouterGroup, handler *AlertCenterHandler) {
	group.GET(generated.GinPath("alerts.center.fatigue"), handler.Fatigue)
	group.POST(generated.GinPath("alerts.center.fatigue.apply"), handler.ApplyFatigue)
}

// fatigue builds the noisiest-rules list with suggestions.
func (h *AlertCenterHandler) fatigue(ctx context.Context, admin hosts.User) ([]alerts.RuleFatigue, []alerts.Rule, error) {
	rules, err := h.Alerts.ListRules(ctx, admin, "")
	if err != nil {
		return nil, nil, err
	}
	instances, _, err := h.Alerts.List(ctx, admin, alerts.Filter{Limit: 5000})
	if err != nil {
		return nil, nil, err
	}
	since := time.Now().Add(-fatigueWindow)
	acked := map[string]int{}
	if h.Hub != nil {
		events, _, _ := h.Hub.List(ctx, alerthub.Filter{Source: "monitor", Limit: 5000})
		for _, event := range events {
			if event.AckAt == nil || event.FirstAt.Before(since) {
				continue
			}
			ruleID, _, _ := strings.Cut(event.Key, ":")
			acked[ruleID]++
		}
	}
	items := alerts.Fatigue(rules, instances, acked, since, 10)
	for index := range items {
		item := &items[index]
		if !item.RarelyAcknowledged() {
			continue
		}
		p95, hasP95 := 0.0, false
		if h.P95 != nil && alerts.Tunable(item.Metric) {
			// The rule must suit every host it fired on: the highest P95.
			for _, hostID := range item.Hosts {
				if len(item.Hosts) > 5 {
					break
				}
				if value, ok := h.P95(ctx, item.Metric, hostID); ok && (!hasP95 || value > p95) {
					p95, hasP95 = value, true
				}
			}
		}
		item.Suggestion = alerts.Suggest(*item, instances, since, p95, hasP95)
	}
	return items, rules, nil
}

// Fatigue lists the rules that fired most in the last 30 days, how long
// their alerts lasted and how many were acknowledged, with suggested
// thresholds for the noisy ones. Administrators only: it covers every host.
func (h *AlertCenterHandler) Fatigue(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if h.Alerts == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "items": []alerts.RuleFatigue{}})
		return
	}
	items, _, err := h.fatigue(c.Request.Context(), actor)
	if err != nil {
		writeAlertRuleError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items, "days": int(fatigueWindow.Hours() / 24)})
}

// ApplyFatigue applies a rule's current suggestion: only the threshold or
// duration the check proposes now, so a stale page cannot set other values.
func (h *AlertCenterHandler) ApplyFatigue(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	var input struct {
		RuleID string `json:"ruleId"`
	}
	if c.ShouldBindJSON(&input) != nil || input.RuleID == "" || h.Alerts == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	ctx := c.Request.Context()
	items, rules, err := h.fatigue(ctx, actor)
	if err != nil {
		writeAlertRuleError(c, err)
		return
	}
	var suggestion *alerts.Suggestion
	for _, item := range items {
		if item.RuleID == input.RuleID {
			suggestion = item.Suggestion
		}
	}
	var rule *alerts.Rule
	for index := range rules {
		if rules[index].ID == input.RuleID {
			rule = &rules[index]
		}
	}
	if rule == nil || suggestion == nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这条规则现在没有调整建议，请刷新"})
		return
	}
	request := alerts.RuleInput{Name: rule.Name, HostID: rule.HostID, Metric: rule.Metric, Operator: rule.Operator, Threshold: suggestion.Threshold, Severity: rule.Severity, DurationSeconds: suggestion.DurationSeconds, RecoveryDurationSeconds: rule.RecoveryDurationSeconds, CooldownSeconds: rule.CooldownSeconds, ChannelID: rule.ChannelID, Enabled: rule.Enabled}
	updated, err := h.Alerts.UpdateRule(ctx, actor, rule.ID, request)
	audit.RecordBestEffort(ctx, h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "alert.rule.tune", Target: rule.ID, Outcome: outcomeOf(err)})
	if err != nil {
		writeAlertRuleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "rule": viewRule(updated), "suggestion": suggestion})
}
