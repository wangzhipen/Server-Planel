package web

import (
	"context"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auditcase"
	"github.com/dapenginfo/server-panel-v4/internal/auditreport"
	"github.com/dapenginfo/server-panel-v4/internal/auditrules"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/docgen"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/gin-gonic/gin"
)

// wireAuditDetect builds the detection rules and investigations (log audit
// LA4) and hooks the rules to the host events, the access logs and the
// integrity check as they arrive.
func wireAuditDetect(services *Services) {
	if services.AuditRules != nil || services.Database == nil || services.LogAudit == nil {
		return
	}
	engine := &auditrules.Engine{DB: services.Database}
	name := func(id string) string { return serviceHostName(services, id) }
	if hub := services.AlertHub; hub != nil {
		engine.Alert = func(ctx context.Context, finding auditrules.Finding, resolved bool) {
			title, text := findingMessage(finding, name(finding.HostID))
			hub.Fire(ctx, alerthub.Signal{Source: "audit", Key: findingAlertKey(finding), Kind: notification.EventSecurity, Level: finding.Level, Title: title, Text: stamped(text), HostID: finding.HostID, Resolved: resolved})
		}
	}
	engine.Silent = func(ctx context.Context, quiet time.Duration) ([]auditrules.SilentHost, error) {
		return silentAgents(ctx, services, quiet)
	}
	if store := services.OpLogs; store != nil {
		engine.Surges = store.ErrorSurges
		store.Access = func(hostID string, records []oplog.AccessRecord) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			engine.OnAccess(ctx, hostID, records)
		}
	}
	logs := services.LogAudit
	logs.Stored = engine.OnHostEvents
	if checks := services.Security; checks != nil && checks.IntegrityChanged == nil {
		checks.IntegrityChanged = func(ctx context.Context, hostID string, changes []security.IntegrityChange, since time.Time) {
			events := integrityEvents(ctx, services, hostID, changes, since)
			if _, err := logs.RecordPanel(ctx, hostID, events); err != nil {
				log.Printf("integrity changes on %s: %v", hostID, err)
			}
		}
	}
	services.AuditRules = engine
	services.AuditCases = &auditcase.Store{DB: services.Database}
}

func serviceHostName(services *Services, id string) string {
	if services.Hosts == nil || id == "" {
		return id
	}
	host, err := services.Hosts.AuthorizeHost(alertHubUser, id)
	if err != nil || host.Name == "" {
		return id
	}
	return host.Name
}

// silentAgents are hosts that have shipped audit events before and whose
// Agent is up (a recent heartbeat, still registering the capability) but
// has sent nothing for longer than quiet. The shipper reports every few
// seconds even when the host is idle, so silence means it stopped.
func silentAgents(ctx context.Context, services *Services, quiet time.Duration) ([]auditrules.SilentHost, error) {
	if services.Agents == nil || services.LogAudit == nil || services.LogAudit.Store == nil {
		return nil, nil
	}
	sources, err := services.LogAudit.Store.Sources(ctx, "")
	if err != nil {
		return nil, err
	}
	latest := map[string]time.Time{}
	for _, source := range sources {
		if source.ReceivedAt.After(latest[source.HostID]) {
			latest[source.HostID] = source.ReceivedAt
		}
	}
	now := time.Now()
	out := []auditrules.SilentHost{}
	for hostID, at := range latest {
		if now.Sub(at) < quiet {
			continue
		}
		record, err := services.Agents.ByHost(ctx, hostID)
		if err != nil || record.Status != "online" || now.Sub(record.LastHeartbeat) > 3*time.Minute || !hasAgentCapability(record.Identity.Capabilities, logAuditCapability) {
			continue
		}
		out = append(out, auditrules.SilentHost{HostID: hostID, Since: at})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].HostID < out[j].HostID })
	return out, nil
}

// integrityEvents turns new integrity changes into host events. A change is
// "outside" when no panel operation on the host since the previous check
// named the item.
func integrityEvents(ctx context.Context, services *Services, hostID string, changes []security.IntegrityChange, since time.Time) []logaudit.Event {
	mentions := []string{}
	if services.Audit != nil {
		if events, err := services.Audit.List(ctx, audit.Filter{HostID: hostID, Since: since, Limit: 501, IncludeSystem: true}); err == nil {
			for _, event := range events {
				mentions = append(mentions, event.Target+"\n"+event.Message)
			}
		}
	}
	if store := services.LogAudit.Store; store != nil {
		if dispatches, err := store.DispatchesAround(ctx, hostID, since, time.Now()); err == nil {
			for _, dispatch := range dispatches {
				mentions = append(mentions, dispatch.Summary)
			}
		}
	}
	byPanel := func(item string) bool {
		for _, text := range mentions {
			if item != "" && strings.Contains(text, item) {
				return true
			}
		}
		return false
	}
	words := map[string]string{"added": "新增", "removed": "删除", "changed": "修改"}
	out := []logaudit.Event{}
	for _, change := range changes {
		severity, reason := security.IntegritySeverity(change)
		level := logaudit.SeverityInfo
		switch severity {
		case "critical", "high":
			level = logaudit.SeverityWarning
		case "medium":
			level = logaudit.SeverityNotice
		}
		outside := !byPanel(change.Item)
		message := fmt.Sprintf("完整性检查发现%s：%s（%s）。", firstNonEmptyString(words[change.Change], change.Change), change.Item, reason)
		english := fmt.Sprintf("The integrity check found %s %s.", change.Item, change.Change)
		if outside {
			message += "这段时间面板没有改过它。"
			english += " The panel did not change it in that time."
		}
		message += " " + english
		out = append(out, logaudit.Event{Kind: logaudit.KindIntegrity, Severity: level, Target: change.Item, Outcome: change.Change, Message: message, Fields: map[string]string{"change": change.Change, "category": change.Kind, "outside": fmt.Sprint(outside), "severity": severity}})
	}
	return out
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// findingAlertKey is the alert a finding belongs to. Attacking addresses are
// blocked by themselves and come by the dozen: they share one alert per host.
func findingAlertKey(finding auditrules.Finding) string {
	if finding.Rule == auditrules.RuleWebAttack {
		finding.Subject = ""
	}
	return finding.Key()
}

// findingMessage is an alert's title and text.
func findingMessage(finding auditrules.Finding, host string) (string, string) {
	rule := auditreport.RuleName(finding.Rule, docgen.Chinese)
	title := "审计：" + rule
	// Host names may carry their own brackets ("panel (hcss-ecs)"), so the
	// host follows a dot, as in the security center's titles.
	if host != "" {
		title += " · " + host
	}
	p := finding.Params
	lines := []string{}
	switch finding.Rule {
	case auditrules.RuleBruteForce:
		lines = append(lines, fmt.Sprintf("来源 %s 在 %s 分钟内登录失败 %s 次。", p["origin"], p["window"], p["count"]))
	case auditrules.RuleLogCleared:
		lines = append(lines, "日志 "+p["target"]+" 被清空，可能有人在掩盖痕迹。")
	case auditrules.RuleLogGap:
		lines = append(lines, fmt.Sprintf("来源 %s 缺了 %s 条事件。", p["source"], p["count"]))
	case auditrules.RuleAgentSilent:
		lines = append(lines, fmt.Sprintf("Agent 在线，但已超过 %s 分钟没有上报审计事件。", p["minutes"]))
	case auditrules.RuleLedger:
		lines = append(lines, "Agent 的命令台账与面板的下发记录对不上（"+p["reason"]+"）。")
	case auditrules.RuleErrorSurge:
		lines = append(lines, fmt.Sprintf("%s 在 %s 这一小时出现 %s 条错误，平时约 %s 条。", p["source"], p["hour"], p["errors"], p["baseline"]))
		if p["pattern"] != "" {
			lines = append(lines, "最多的是："+p["pattern"])
		}
	case auditrules.RuleWebAttack:
		lines = append(lines, fmt.Sprintf("客户端 %s：%s 分钟内 %s 次 404，一小时内 %s 次攻击特征。", p["client"], p["window"], p["notFound"], p["hits"]))
		if p["paths"] != "" {
			lines = append(lines, "例如："+strings.ReplaceAll(p["paths"], "\n", "；"))
		}
	}
	if finding.Count > 1 {
		lines = append(lines, fmt.Sprintf("已重复 %d 次。", finding.Count))
	}
	lines = append(lines, "到 审计 → 检测与调查 查看。")
	return title, strings.Join(lines, "\n")
}

// ruleKinds maps the rules routed to the duty card to their item kinds.
var ruleKinds = map[string]string{
	auditrules.RuleFailThenSuccess: duty.KindAuditFailSuccess,
	auditrules.RuleOutsideAccount:  duty.KindAuditOutsideAccount,
	auditrules.RuleIntegrity:       duty.KindAuditIntegrity,
	auditrules.RuleK8sOutside:      duty.KindAuditK8sOutside,
	auditrules.RuleBulkDelete:      duty.KindAuditBulkDelete,
	auditrules.RuleDBDelete:        duty.KindAuditDBDelete,
	auditrules.RuleNewOrigin:       duty.KindAuditNewOrigin,
	auditrules.RuleRootLogin:       duty.KindAuditRootLogin,
	auditrules.RuleClockJump:       duty.KindAuditClock,
	auditrules.RuleContainerExec:   duty.KindAuditContainerExec,
}

// auditFindingItems are the duty card's detection findings: those that
// need a decision for a week, those to watch for a day.
func auditFindingItems(ctx context.Context, engine *auditrules.Engine, name func(string) string, now time.Time) ([]duty.Item, error) {
	findings, err := engine.Findings(ctx, auditrules.Filter{Since: now.Add(-7 * 24 * time.Hour), Open: true, Limit: 500})
	if err != nil {
		return nil, err
	}
	out := []duty.Item{}
	for _, finding := range findings {
		kind, ok := ruleKinds[finding.Rule]
		if !ok || finding.Route == auditrules.RouteAlert {
			continue
		}
		group := duty.GroupDecide
		if finding.Route == auditrules.RouteWatch {
			if now.Sub(finding.LastAt) > 24*time.Hour {
				continue
			}
			group = duty.GroupWatching
		}
		params := map[string]string{"host": name(finding.HostID), "count": fmt.Sprint(finding.Count)}
		for key, value := range finding.Params {
			params[key] = value
		}
		if params["origin"] == "" {
			params["origin"] = "—"
		}
		item := duty.New(group, kind, "audit:"+finding.ID+":"+fmt.Sprint(finding.Count), params)
		item.Level, item.At = finding.Level, finding.LastAt
		item.Ref = duty.Ref{Type: "audit_finding", ID: finding.ID, HostID: finding.HostID, Path: "/audit?view=detect&finding=" + finding.ID}
		item.AdminOnly = finding.HostID == ""
		out = append(out, item)
	}
	return out, nil
}

// auditDeps is what the audit documents read.
func auditDeps(services *Services) auditreport.Deps {
	deps := auditreport.Deps{Audit: services.Audit, LogAudit: services.LogAudit, Rules: services.AuditRules, OpLogs: services.OpLogs, TermRec: services.TermRec,
		HostName: func(_ context.Context, id string) string { return serviceHostName(services, id) },
		Key:      audit.ChainKey(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))}
	if accounts := services.Auth; accounts != nil {
		deps.Users = func(ctx context.Context) ([]auth.ManagedUser, error) { return accounts.ListUsers(ctx) }
	}
	if settings := services.Settings; settings != nil {
		deps.PanelRetention = func(ctx context.Context) int {
			panel, err := settings.Panel(ctx)
			if err != nil {
				return 0
			}
			return panel.AuditHistoryRetentionDays
		}
	}
	return deps
}

// sendAuditReport sends last week's audit report through the alert hub's
// security channels.
func sendAuditReport(ctx context.Context, services *Services) error {
	if services.AlertHub == nil {
		return fmt.Errorf("notifications are unavailable")
	}
	report, err := auditreport.BuildWeekly(ctx, auditDeps(services), 7)
	if err != nil {
		return err
	}
	year, week := time.Now().ISOWeek()
	key := fmt.Sprintf("weekly-report:%d-W%02d:%d", year, week, time.Now().Unix())
	services.AlertHub.Fire(ctx, alerthub.Signal{Source: "audit", Key: key, Kind: notification.EventSecurity, Level: "info", Title: "审计周报 / Weekly audit report", Text: auditreport.WeeklyText(report) + "\n完整报告：审计 → 检测与调查 → 审计周报"})
	return nil
}

func (s *Server) startAuditDetect() {
	engine := s.services.AuditRules
	if engine == nil {
		return
	}
	go engine.Run(context.Background())
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			local := time.Now()
			if local.Weekday() != time.Monday || local.Hour() != 9 {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			config, err := engine.Config(ctx)
			if err == nil && config.WeeklyReport {
				year, week := local.ISOWeek()
				if claimed, err := engine.ClaimWeek(ctx, fmt.Sprintf("%d-W%02d", year, week)); err == nil && claimed {
					if err := sendAuditReport(ctx, &s.services); err != nil {
						log.Printf("weekly audit report: %v", err)
					}
				}
			}
			cancel()
		}
	}()
}

func (s *Server) auditDetectHandler(logAudit *v8api.LogAuditHandler) *v8api.AuditDetectHandler {
	return &v8api.AuditDetectHandler{
		Rules:        s.services.AuditRules,
		Cases:        s.services.AuditCases,
		Audit:        s.services.Audit,
		Deps:         auditDeps(&s.services),
		VisibleHosts: logAudit.VisibleHosts,
		SendReport:   func(c *gin.Context) error { return sendAuditReport(c.Request.Context(), &s.services) },
		Changed: func() {
			if holds := s.services.AuditHolds; holds != nil {
				holds.Forget()
			}
		},
	}
}
