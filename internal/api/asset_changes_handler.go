package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/changetrack"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// AssetChangesHandler serves what changed on a host (hardware, system,
// software and, from the Agent's state fingerprint, configuration files,
// ports, services, firewall, containers, accounts and scheduled jobs), who
// made each change, the answers to "was this you", the rules that stop
// asking, and the host's state compared between two times (design C).
type AssetChangesHandler struct {
	Inventory *inventory.Service
	Hosts     interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	// CanChange: the user may operate the host (answers and rules).
	CanChange func(user hosts.User, hostID string) bool
	Rules     changetrack.RuleStore
	Profile   func(ctx context.Context) string
	// Report files a security event for a change nobody owns up to and
	// returns its id.
	Report  func(ctx context.Context, host hosts.Host, changes []inventory.Change, by hosts.User) (string, error)
	Audit   *audit.Service
	Changed func()
	Now     func() time.Time
	// Plan files a multi-step plan that waits for confirmation (the
	// align plan of a host comparison).
	Plan func(ctx context.Context, actor hosts.User, input aiops.PlanInput) (aiops.Plan, error)
}

func RegisterAssetChangeRoutes(group *gin.RouterGroup, handler *AssetChangesHandler) {
	group.GET(generated.GinPath("hosts.asset-changes"), handler.List)
	group.POST(generated.GinPath("hosts.asset-changes.ack"), handler.Ack)
	group.GET(generated.GinPath("hosts.state-diff"), handler.StateDiff)
	group.GET(generated.GinPath("hosts.compare"), handler.HostCompare)
	group.POST(generated.GinPath("hosts.align-plan"), handler.AlignPlan)
	group.GET(generated.GinPath("hosts.change-ignore-rules"), handler.ListRules)
	group.POST(generated.GinPath("hosts.change-ignore-rules.create"), handler.AddRule)
	group.DELETE(generated.GinPath("hosts.change-ignore-rules.delete"), handler.DeleteRule)
}

func (h *AssetChangesHandler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

// host authorizes the caller for the host; write also needs operate rights
// on it and a writable account.
func (h *AssetChangesHandler) host(c *gin.Context, write bool) (hosts.User, hosts.Host, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, hosts.Host{}, false
	}
	if h == nil || h.Inventory == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "asset history is unavailable"})
		return hosts.User{}, hosts.Host{}, false
	}
	user := hosts.User{ID: principal.ID, Role: principal.Role}
	host, err := h.Hosts.AuthorizeHost(user, c.Param("hostId"))
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return user, host, false
	}
	if host.ID == "" {
		host.ID = c.Param("hostId")
	}
	if write && (user.Role == "readonly" || h.CanChange != nil && !h.CanChange(user, host.ID)) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "需要这台主机的操作权限"})
		return user, host, false
	}
	return user, host, true
}

func (h *AssetChangesHandler) fingerprint(ctx context.Context, hostID string) ([]inventory.Item, bool) {
	items, err := h.Inventory.List(ctx, hostID)
	if err != nil {
		return nil, false
	}
	_, ok := inventory.StateEntries(items, "config")
	return items, ok
}

func (h *AssetChangesHandler) List(c *gin.Context) {
	_, host, ok := h.host(c, false)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	query := inventory.ChangeQuery{HostID: host.ID, Source: strings.TrimSpace(c.Query("source")), Category: strings.TrimSpace(c.Query("category")), Limit: limit}
	if since, err := time.Parse(time.RFC3339, c.Query("since")); err == nil {
		query.Since = since
	}
	changes, err := h.Inventory.QueryChanges(c.Request.Context(), query)
	if errors.Is(err, inventory.ErrNoChangeLog) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read the asset history"})
		return
	}
	_, fingerprint := h.fingerprint(c.Request.Context(), host.ID)
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": host.ID, "changes": changes, "fingerprint": fingerprint})
}

// Ack answers "was this you" for a change found outside the panel, and for
// the changes of the same kind found with it.
func (h *AssetChangesHandler) Ack(c *gin.Context) {
	user, host, ok := h.host(c, true)
	if !ok {
		return
	}
	var input generated.V8ChangeAckInput
	if err := c.ShouldBindJSON(&input); err != nil || input.Answer != changetrack.AckMine && input.Answer != changetrack.AckNotMine {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid answer"})
		return
	}
	ctx := c.Request.Context()
	log := h.Inventory.ChangeLog()
	if log == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": inventory.ErrNoChangeLog.Error()})
		return
	}
	note := strings.TrimSpace(input.Note)
	if input.Answer == changetrack.AckMine && note == "" && h.Profile != nil && h.Profile(ctx) == changetrack.ProfileBusiness {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请写一句改动原因"})
		return
	}
	first, err := log.Get(ctx, host.ID, c.Param("changeId"))
	if errors.Is(err, inventory.ErrChangeNotFound) || err == nil && first.Source != changetrack.SourceOutside {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "这条改动不存在或不是面板外的改动"})
		return
	}
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read the asset history"})
		return
	}
	if first.AckState != "" {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这条改动已经有人确认过了", "changes": []inventory.Change{first}})
		return
	}
	group := []inventory.Change{first}
	if siblings, err := log.Query(ctx, inventory.ChangeQuery{HostID: host.ID, Source: changetrack.SourceOutside, Category: first.Category, Since: first.ChangedAt, Until: first.ChangedAt, Limit: 500}); err == nil {
		for _, sibling := range siblings {
			if sibling.ID != first.ID && sibling.AckState == "" && sibling.ChangedAt.Equal(first.ChangedAt) {
				group = append(group, sibling)
			}
		}
	}
	now := h.now()
	answered := []inventory.Change{}
	for _, change := range group {
		if updated, err := log.Ack(ctx, host.ID, change.ID, input.Answer, user.ID, note, now); err == nil {
			answered = append(answered, updated)
		}
	}
	response := gin.H{"success": true, "changes": answered}
	message := input.Answer + " " + first.Category + " " + first.Key
	if input.Answer == changetrack.AckMine && input.IgnoreFuture && h.Rules != nil {
		if rule, err := h.Rules.AddRule(ctx, changetrack.IgnoreRule{HostID: host.ID, Category: first.Category, CreatedBy: user.ID}); err == nil {
			response["rule"] = rule
			message += "; stop asking about " + first.Category
		}
	}
	if input.Answer == changetrack.AckNotMine && h.Report != nil {
		if id, err := h.Report(ctx, host, answered, user); err == nil {
			response["securityEventId"] = id
		}
	}
	audit.RecordBestEffort(ctx, h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "host.change.ack", HostID: host.ID, Target: first.ID, Outcome: "success", Message: clipText(message+" "+note, 500)})
	if h.Changed != nil {
		h.Changed()
	}
	c.JSON(http.StatusOK, response)
}

// StateDiff compares the host's state at two times (default: a day ago and
// now), rebuilt from the current state and the recorded changes.
func (h *AssetChangesHandler) StateDiff(c *gin.Context) {
	_, host, ok := h.host(c, false)
	if !ok {
		return
	}
	now := h.now()
	parse := func(name string, fallback time.Time) (time.Time, bool) {
		value := strings.TrimSpace(c.Query(name))
		if value == "" {
			return fallback, true
		}
		parsed, err := time.Parse(time.RFC3339, value)
		return parsed.UTC(), err == nil
	}
	from, okFrom := parse("from", now.Add(-24*time.Hour))
	to, okTo := parse("to", now)
	if !okFrom || !okTo || !from.Before(to) || to.After(now.Add(time.Minute)) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "选择两个时间点，前一个早于后一个"})
		return
	}
	ctx := c.Request.Context()
	items, fingerprint := h.fingerprint(ctx, host.ID)
	changes, err := h.Inventory.QueryChanges(ctx, inventory.ChangeQuery{HostID: host.ID, Since: from, Limit: inventory.MaxChangesPerHost})
	if errors.Is(err, inventory.ErrNoChangeLog) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read the asset history"})
		return
	}
	current := inventory.StableIndex(items)
	differences := changetrack.Compare(changetrack.StateAt(current, changes, from), changetrack.StateAt(current, changes, to))
	response := gin.H{"success": true, "hostId": host.ID, "from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339), "differences": differences, "fingerprint": fingerprint}
	if all, err := h.Inventory.QueryChanges(ctx, inventory.ChangeQuery{HostID: host.ID, Limit: inventory.MaxChangesPerHost}); err == nil && len(all) > 0 {
		response["historyFrom"] = all[len(all)-1].ChangedAt.UTC().Format(time.RFC3339)
	}
	c.JSON(http.StatusOK, response)
}

func (h *AssetChangesHandler) ListRules(c *gin.Context) {
	_, host, ok := h.host(c, false)
	if !ok {
		return
	}
	if h.Rules == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "rules": []changetrack.IgnoreRule{}})
		return
	}
	rules, err := h.Rules.Rules(c.Request.Context(), host.ID)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read the ignore rules"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "rules": rules})
}

func (h *AssetChangesHandler) AddRule(c *gin.Context) {
	user, host, ok := h.host(c, true)
	if !ok {
		return
	}
	var input generated.V8ChangeIgnoreRuleInput
	if err := c.ShouldBindJSON(&input); err != nil || h.Rules == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid ignore rule"})
		return
	}
	rule, err := h.Rules.AddRule(c.Request.Context(), changetrack.IgnoreRule{HostID: host.ID, Category: input.Category, Pattern: input.Pattern, CreatedBy: user.ID})
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "host.change.ignore.add", HostID: host.ID, Target: input.Category + " " + input.Pattern, Outcome: outcomeOf(err)})
	if errors.Is(err, changetrack.ErrInvalidRule) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "规则无效：选择一个类别，路径模式可以用 * 通配"})
		return
	}
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not save the ignore rule"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "rule": rule})
}

func (h *AssetChangesHandler) DeleteRule(c *gin.Context) {
	user, host, ok := h.host(c, true)
	if !ok {
		return
	}
	if h.Rules == nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "ignore rule not found"})
		return
	}
	err := h.Rules.DeleteRule(c.Request.Context(), host.ID, c.Param("ruleId"))
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "host.change.ignore.delete", HostID: host.ID, Target: c.Param("ruleId"), Outcome: outcomeOf(err)})
	switch {
	case errors.Is(err, changetrack.ErrRuleNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "ignore rule not found"})
	case err != nil:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not delete the ignore rule"})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true})
	}
}
