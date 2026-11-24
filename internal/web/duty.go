package web

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hostcompare"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// newDuty builds the duty card (design D) over the panel's own records.
// Each source is optional; one that cannot be read is named on the card.
func newDuty(services *Services) *duty.Service {
	service := &duty.Service{Location: time.Local}
	if services.Database != nil {
		service.State = duty.NewSQLStateStore(services.Database)
	}
	if pilot := services.Autopilot; pilot != nil {
		service.Profile = func(ctx context.Context) string { return pilot.Settings(ctx).Profile }
	}
	add := func(name string, read func(ctx context.Context, now time.Time) ([]duty.Item, error)) {
		service.Sources = append(service.Sources, duty.Source{Name: name, Read: read})
	}
	hostName := func(id string) string {
		if services.Hosts == nil || id == "" {
			return id
		}
		host, err := services.Hosts.AuthorizeHost(alertHubUser, id)
		if err != nil || host.Name == "" {
			return id
		}
		return host.Name
	}
	alertPath := func(id string) string { return "/alerts?event=" + id }
	if services.GroupChecks == nil && services.Database != nil {
		services.GroupChecks = hostcompare.NewSQLStore(services.Database)
	}
	if checks := services.GroupChecks; checks != nil {
		add("groups", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return groupDriftItems(ctx, checks, func(ctx context.Context, id string) string {
				if services.HostMeta != nil {
					if groups, err := services.HostMeta.Groups(ctx); err == nil {
						for _, group := range groups {
							if group.ID == id {
								return group.Name
							}
						}
						return ""
					}
				}
				return id
			})
		})
	}
	if engine := services.AuditRules; engine != nil {
		add("audit", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return auditFindingItems(ctx, engine, hostName, now)
		})
	}
	if hub := services.AlertHub; hub != nil {
		add("alerts", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return alertItems(ctx, hub, now, alertPath)
		})
	}
	if remedies := services.Remedies; remedies != nil && remedies.Record != nil {
		add("fixes", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return fixItems(ctx, remedies, now, alertPath)
		})
	}
	if certificates := services.SiteSSL; certificates != nil {
		add("certificates", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			items, err := certificates.List(ctx, "")
			if err != nil {
				return nil, err
			}
			out := []duty.Item{}
			for _, cert := range items {
				ref := duty.Ref{Type: "cert", ID: cert.ID, HostID: cert.HostID, Path: "/websites"}
				expires, _ := time.Parse(time.RFC3339, cert.NotAfter)
				renewed, _ := time.Parse(time.RFC3339, cert.RenewedAt)
				days := int(expires.Sub(now).Hours() / 24)
				switch {
				case cert.State == "failed" && cert.NotAfter == "":
					item := duty.New(duty.GroupDecide, duty.KindCertFailed, "cert-failed:"+cert.ID, map[string]string{"domain": cert.Domain, "error": cert.LastError})
					item.Level, item.Ref, item.At = "critical", ref, now
					out = append(out, item)
				case !expires.IsZero() && expires.Before(now):
					item := duty.New(duty.GroupDecide, duty.KindCertExpired, "cert-expired:"+cert.ID+":"+cert.NotAfter, map[string]string{"domain": cert.Domain})
					item.Level, item.Ref, item.At = "critical", ref, expires
					out = append(out, item)
				case !expires.IsZero() && days <= 14 && (!cert.AutoRenew || cert.LastError != ""):
					// Auto renewal starts well before this; one that has not
					// worked by now needs a person.
					item := duty.New(duty.GroupDecide, duty.KindCertExpiring, "cert-expiring:"+cert.ID+":"+cert.NotAfter, map[string]string{"domain": cert.Domain, "days": strconv.Itoa(days), "error": cert.LastError})
					item.Level, item.Ref, item.At = "warning", ref, expires
					out = append(out, item)
				case cert.LastError != "" && cert.State != "issuing":
					item := duty.New(duty.GroupWatching, duty.KindCertExpiring, "cert-error:"+cert.ID+":"+cert.NotAfter, map[string]string{"domain": cert.Domain, "days": strconv.Itoa(days), "error": cert.LastError})
					item.Ref, item.At = ref, now
					out = append(out, item)
				}
				if !renewed.IsZero() && now.Sub(renewed) < 24*time.Hour {
					item := duty.New(duty.GroupHandled, duty.KindCertRenewed, "cert-renewed:"+cert.ID+":"+cert.RenewedAt, map[string]string{"domain": cert.Domain})
					item.Ref, item.At, item.Actor = ref, renewed, duty.ActorSystem
					out = append(out, item)
				}
			}
			return out, nil
		})
	}
	if backups := services.BackupCenter; backups != nil {
		add("backups", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			items, err := backups.ProtectionForActor(ctx, alertHubUser)
			if err != nil {
				return nil, err
			}
			out := []duty.Item{}
			for _, item := range items {
				if !item.Enabled {
					continue
				}
				ref := duty.Ref{Type: "backup-policy", ID: item.PolicyID, HostID: item.Source.HostID, Path: "/backups"}
				switch {
				case item.LastFailed:
					row := duty.New(duty.GroupDecide, duty.KindBackupFailed, "backup-failed:"+item.PolicyID+":"+item.LastArtifactID, map[string]string{"name": item.Name})
					row.Level, row.Ref, row.At = "critical", ref, now
					out = append(out, row)
				case item.State == "overdue":
					row := duty.New(duty.GroupDecide, duty.KindBackupOverdue, "backup-overdue:"+item.PolicyID+":"+item.LastArtifactID, map[string]string{"name": item.Name, "days": strconv.FormatInt(item.AgeSeconds/86400, 10)})
					row.Level, row.Ref, row.At = "warning", ref, now
					out = append(out, row)
				}
			}
			return out, nil
		})
	}
	if plans := services.HostPlans; plans != nil && services.Hosts != nil {
		resolver := services.Hosts
		add("hosts", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			list, err := resolver.AccessibleHosts(alertHubUser)
			if err != nil {
				return nil, err
			}
			out := []duty.Item{}
			for _, host := range list {
				plan, traffic := plans.Plan(host.ID)
				ref := duty.Ref{Type: "host", ID: host.ID, HostID: host.ID, Path: "/"}
				if plan.ExpiresAt != "" {
					if expires, err := time.ParseInLocation("2006-01-02", plan.ExpiresAt, time.Local); err == nil {
						days := int(expires.Sub(now).Hours() / 24)
						if days <= 7 {
							item := duty.New(duty.GroupDecide, duty.KindHostExpiring, "host-expiring:"+host.ID+":"+plan.ExpiresAt, map[string]string{"name": host.Name, "days": strconv.Itoa(max(days, 0)), "date": plan.ExpiresAt})
							item.Level, item.Ref, item.At = "warning", ref, expires
							if days < 0 {
								item = duty.New(duty.GroupDecide, duty.KindHostExpired, "host-expiring:"+host.ID+":"+plan.ExpiresAt, map[string]string{"name": host.Name, "date": plan.ExpiresAt})
								item.Level, item.Ref, item.At = "critical", ref, expires
							}
							out = append(out, item)
						}
					}
				}
				if plan.TrafficLimitBytes > 0 && traffic != nil {
					percent := traffic.UsedBytes * 100 / plan.TrafficLimitBytes
					if percent >= 90 {
						item := duty.New(duty.GroupDecide, duty.KindTrafficHigh, "traffic:"+host.ID+":"+traffic.PeriodStart, map[string]string{"name": host.Name, "percent": strconv.FormatInt(percent, 10)})
						item.Level, item.Ref, item.At = "warning", ref, now
						out = append(out, item)
					}
				}
			}
			return out, nil
		})
	}
	if channels := services.NotifyChannels; channels != nil {
		add("channels", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return channelItems(ctx, channels, now)
		})
	}
	if probes := services.Probe; probes != nil {
		add("probes", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			checks, err := probes.List(ctx)
			if err != nil {
				return nil, err
			}
			out := []duty.Item{}
			for _, check := range checks {
				if !check.Enabled || check.InMaintenance || check.Line != "" || check.State != "down" && check.State != "slow" {
					continue
				}
				since := now
				if check.StateSince != nil {
					since = *check.StateSince
				}
				if check.State == "slow" {
					item := duty.New(duty.GroupWatching, duty.KindProbeSlow, "probe-slow:"+check.ID+":"+since.Format(time.RFC3339), map[string]string{"name": check.Name, "target": check.Spec.Target})
					item.Ref, item.At = duty.Ref{Type: "probe", ID: check.ID, Path: "/probe"}, since
					out = append(out, item)
					continue
				}
				item := duty.New(duty.GroupDecide, duty.KindProbeDown, "probe-down:"+check.ID+":"+since.Format(time.RFC3339), map[string]string{"name": check.Name, "target": check.Spec.Target})
				item.Level, item.Ref, item.At = "critical", duty.Ref{Type: "probe", ID: check.ID, Path: "/probe"}, since
				out = append(out, item)
			}
			return out, nil
		})
	}
	if security := services.Security; security != nil {
		add("security", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			overview, err := security.Overview(ctx)
			if err != nil {
				return nil, err
			}
			serious := overview.Severity["critical"] + overview.Severity["high"]
			if serious == 0 {
				return []duty.Item{}, nil
			}
			item := duty.New(duty.GroupDecide, duty.KindSecurityHigh, "security-high:"+now.In(time.Local).Format("2006-01-02"), map[string]string{"count": strconv.Itoa(serious), "open": strconv.Itoa(overview.Open)})
			item.Level, item.Ref, item.At, item.AdminOnly = "critical", duty.Ref{Type: "security", Path: "/security"}, now, true
			return []duty.Item{item}, nil
		})
	}
	if tasks := services.TaskCenter; tasks != nil {
		add("tasks", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			out := []duty.Item{}
			for _, status := range []taskcenter.Status{taskcenter.Running, taskcenter.Queued} {
				items, _, err := tasks.List(ctx, alertHubUser.ID, alertHubUser.Role, taskcenter.Filter{Status: status, Limit: 50})
				if err != nil {
					return nil, err
				}
				for _, task := range items {
					item := duty.New(duty.GroupWatching, duty.KindTaskRunning, "task:"+task.ID, map[string]string{"name": task.Name})
					item.Ref, item.At = duty.Ref{Type: "task", ID: task.ID, HostID: task.HostID, Path: "/tasks?task=" + task.ID}, task.CreatedAt
					out = append(out, item)
				}
			}
			return out, nil
		})
	}
	if analyzer := services.Insight; analyzer != nil {
		add("forecasts", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			out := []duty.Item{}
			for _, result := range analyzer.Results(nil) {
				if result.Disk == nil || result.Disk.DaysLeft <= 0 || result.Disk.DaysLeft > 14 {
					continue
				}
				days := int(result.Disk.DaysLeft + 0.5)
				item := duty.New(duty.GroupWatching, duty.KindDiskForecast, "disk-forecast:"+result.HostID, map[string]string{"name": hostName(result.HostID), "days": strconv.Itoa(max(days, 1))})
				item.Ref, item.At = duty.Ref{Type: "host", ID: result.HostID, HostID: result.HostID, Path: "/alerts?tab=insights"}, result.CheckedAt
				out = append(out, item)
			}
			return out, nil
		})
	}
	if runner := services.Blueprints; runner != nil {
		add("blueprints", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return blueprintItems(ctx, runner, hostName, now)
		})
	}
	if center := services.BackupCenter; center != nil && services.Drills != nil {
		add("drills", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return drillItems(ctx, center, now)
		})
	}
	if store := services.Inventory; store != nil {
		add("changes", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			changes := store.ChangeLog()
			if changes == nil {
				return nil, nil
			}
			return changeItems(ctx, changes, hostName, now)
		})
	}
	if trials := services.Trials; trials != nil {
		add("trials", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return trialItems(ctx, trials, hostName, now)
		})
	}
	if clusters := services.K8s; clusters != nil {
		add("k8s", func(ctx context.Context, now time.Time) ([]duty.Item, error) {
			return k8sItems(ctx, clusters, now)
		})
	}
	if core := services.AI; core != nil {
		service.ViewerSources = append(service.ViewerSources, duty.ViewerSource{Name: "ai", Read: func(ctx context.Context, viewer duty.Viewer, now time.Time) ([]duty.Item, error) {
			return aiItems(ctx, core, viewer, now)
		}})
	}
	return service
}

func alertItems(ctx context.Context, hub *alerthub.Hub, now time.Time, path func(string) string) ([]duty.Item, error) {
	out := []duty.Item{}
	firing, _, err := hub.List(ctx, alerthub.Filter{State: alerthub.Firing, TopLevel: true, Limit: 200})
	if err != nil {
		return nil, err
	}
	for _, event := range firing {
		ref := duty.Ref{Type: "alert", ID: event.ID, HostID: event.HostID, Path: path(event.ID)}
		if event.Level == "critical" && event.AckBy == "" && event.Silenced == "" {
			item := duty.New(duty.GroupDecide, duty.KindAlertCritical, "alert:"+event.ID, map[string]string{"title": event.Title})
			item.Level, item.Ref, item.At = "critical", ref, event.FirstAt
			out = append(out, item)
		} else if event.EscalatedAt != nil && event.AckBy == "" {
			item := duty.New(duty.GroupWatching, duty.KindAlertEscalated, "alert-escalated:"+event.ID, map[string]string{"title": event.Title})
			item.Ref, item.At = ref, *event.EscalatedAt
			out = append(out, item)
		}
		if remediation := event.Remediation; remediation != nil && (remediation.Status == "running" || remediation.Status == "verifying") {
			item := duty.New(duty.GroupWatching, duty.KindFixVerifying, "fix-watch:"+event.ID, map[string]string{"title": event.Title, "runbook": remediation.RunbookName})
			item.Ref, item.At = ref, remediation.StartedAt
			if remediation.Auto {
				item.Actor = duty.ActorPolicy
			}
			out = append(out, item)
		}
	}
	resolved, _, err := hub.List(ctx, alerthub.Filter{State: alerthub.Resolved, TopLevel: true, Limit: 200})
	if err != nil {
		return nil, err
	}
	for _, event := range resolved {
		if event.ResolvedAt == nil || now.Sub(*event.ResolvedAt) > 24*time.Hour || event.AckBy != "" || event.Source == "remedy" {
			continue
		}
		if event.Remediation != nil && event.Remediation.Status == "verified" {
			continue // shown as the fix that cleared it
		}
		item := duty.New(duty.GroupHandled, duty.KindAlertRecovered, "alert-recovered:"+event.ID, map[string]string{"title": event.Title})
		item.Ref, item.At = duty.Ref{Type: "alert", ID: event.ID, HostID: event.HostID, Path: path(event.ID)}, *event.ResolvedAt
		out = append(out, item)
	}
	return out, nil
}

func fixItems(ctx context.Context, remedies *remedy.Service, now time.Time, path func(string) string) ([]duty.Item, error) {
	out := []duty.Item{}
	runs, err := remedies.Record.Runs(ctx, now.Add(-7*24*time.Hour), "", "")
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		ref := duty.Ref{Type: "alert", ID: run.EventID, HostID: run.HostID, Path: path(run.EventID)}
		params := map[string]string{"title": run.RunbookID, "runbook": runbookName(run.RunbookID), "outcome": run.Outcome, "category": categoryName(run.Category)}
		finished := run.StartedAt
		if run.FinishedAt != nil {
			finished = *run.FinishedAt
		}
		switch {
		case run.Mode == remedy.RunAuto && (run.Outcome == remedy.OutcomeFailed || run.Outcome == remedy.OutcomeUnresolved):
			item := duty.New(duty.GroupDecide, duty.KindAutoFixProblem, "fix-problem:"+run.ID, params)
			item.Level, item.Ref, item.At, item.Actor = "warning", ref, finished, duty.ActorPolicy
			out = append(out, item)
		case run.Mode == remedy.RunAuto && run.Outcome == remedy.OutcomeVerified && now.Sub(finished) < 24*time.Hour:
			item := duty.New(duty.GroupHandled, duty.KindAutoFixVerified, "fix-verified:"+run.ID, params)
			item.Ref, item.At, item.Actor = ref, finished, duty.ActorPolicy
			out = append(out, item)
		case run.Mode == remedy.RunDryRun && now.Sub(run.StartedAt) < 24*time.Hour:
			item := duty.New(duty.GroupWatching, duty.KindDryRun, "dry-run:"+run.ID, params)
			item.Ref, item.At, item.Actor = ref, run.StartedAt, duty.ActorPolicy
			out = append(out, item)
		}
	}
	ladder, err := remedies.Record.Ladder(ctx, "", 50)
	if err != nil {
		return nil, err
	}
	latest := map[string]bool{}
	for _, entry := range ladder {
		if latest[entry.Category] {
			continue
		}
		latest[entry.Category] = true
		if entry.By == remedy.PolicyActor && now.Sub(entry.At) < 7*24*time.Hour {
			item := duty.New(duty.GroupDecide, duty.KindLadderDemoted, "ladder-demoted:"+entry.ID, map[string]string{"category": categoryName(entry.Category), "reason": entry.Reason})
			item.Level, item.At, item.Actor, item.AdminOnly = "warning", entry.At, duty.ActorPolicy, true
			item.Ref = duty.Ref{Type: "ladder", ID: entry.Category, Path: "/alerts?tab=autopilot"}
			out = append(out, item)
		}
	}
	if view, err := remedies.Track(ctx, "", true); err == nil {
		for _, track := range view.Categories {
			if track.Suggestion == nil {
				continue
			}
			item := duty.New(duty.GroupDecide, duty.KindLadderSuggest, "ladder-suggest:"+track.Category+":"+track.Suggestion.To+":"+strings.Join(track.Suggestion.Hosts, ","), map[string]string{"category": categoryName(track.Category), "to": track.Suggestion.To})
			item.Level, item.At, item.NoStreak, item.AdminOnly = "info", now, true, true
			item.Ref = duty.Ref{Type: "ladder", ID: track.Category, Path: "/alerts?tab=autopilot"}
			out = append(out, item)
		}
	}
	return out, nil
}

func runbookName(id string) string {
	for _, item := range remedy.Templates() {
		if item.ID == id {
			return item.Name
		}
	}
	return id
}

// channelItems: an enabled channel whose deliveries failed several times in
// a row (one failure is a blip).
func channelItems(ctx context.Context, channels *notification.Channels, now time.Time) ([]duty.Item, error) {
	list, err := channels.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []duty.Item{}
	for _, channel := range list {
		if !channel.Enabled || channel.LastStatus != "failed" || channel.FailStreak < 3 {
			continue
		}
		name := channel.Name
		if name == "" {
			name = channel.Type
		}
		at, _ := time.Parse(time.RFC3339, channel.LastAt)
		if at.IsZero() {
			at = now
		}
		item := duty.New(duty.GroupDecide, duty.KindChannelFailing, "channel:"+channel.ID+":"+strconv.Itoa(channel.FailStreak/10), map[string]string{"name": name, "count": strconv.Itoa(channel.FailStreak), "error": channel.LastError})
		item.Level, item.At, item.AdminOnly = "warning", at, true
		item.Ref = duty.Ref{Type: "channel", ID: channel.ID, Path: "/settings?tab=notifications"}
		out = append(out, item)
	}
	return out, nil
}

// aiItems are the viewer's own: changes waiting for them, and changes the
// AI made for them in the last day (with undo where the change has one).
func aiItems(ctx context.Context, core *ai.Service, viewer duty.Viewer, now time.Time) ([]duty.Item, error) {
	out := []duty.Item{}
	waiting, err := core.Waiting(ctx, viewer.UserID)
	if err != nil {
		return nil, err
	}
	for _, action := range waiting {
		summary := firstLine(action.Summary)
		item := duty.New(duty.GroupDecide, duty.KindAIWaiting, "ai-waiting:"+action.ID, map[string]string{"summary": summary, "risk": action.Risk})
		item.Level, item.At, item.Actor = "warning", action.CreatedAt, duty.ActorAI
		item.Ref = duty.Ref{Type: "ai-waiting", ID: action.ID, HostID: action.HostID, Path: "/ai?waiting=" + action.ID}
		out = append(out, item)
	}
	changes, err := core.Changes(ctx, viewer.UserID, "", 50)
	if err != nil {
		return nil, err
	}
	for _, change := range changes {
		if now.Sub(change.CreatedAt) > 24*time.Hour || change.Status == "undone" || change.Status == "failed" {
			continue
		}
		item := duty.New(duty.GroupHandled, duty.KindAIChange, "ai-change:"+change.ID, map[string]string{"summary": firstLine(change.Summary)})
		item.At, item.Actor = change.CreatedAt, duty.ActorAI
		item.Ref = duty.Ref{Type: "ai-change", ID: change.ID, HostID: change.HostID, Path: "/ai"}
		if change.UndoAvailable {
			item.Actions = []string{duty.ActionUndo}
			item.Undo = &duty.Undo{Method: "POST", Path: "/api/v8/ai/changes/" + change.ID + "/undo"}
		}
		out = append(out, item)
	}
	return out, nil
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	runes := []rune(strings.TrimSpace(line))
	if len(runes) > 120 {
		return string(runes[:120]) + "…"
	}
	return string(runes)
}

// dutyHooks connect the handover to the reports, the brief's channels, the
// model and the audit log.
func dutyHooks(services *Services) duty.HandoverHooks {
	hooks := duty.HandoverHooks{}
	pilot := services.Autopilot
	if pilot != nil {
		hooks.Config = func(ctx context.Context) duty.HandoverConfig {
			settings := pilot.Settings(ctx)
			return duty.HandoverConfig{Enabled: settings.Handover.Enabled, Hour: settings.Brief.Hour, SendEmpty: settings.Handover.SendEmpty}
		}
		if channels := services.NotifyChannels; channels != nil {
			hooks.Push = func(title, text string) int {
				settings := pilot.Settings(context.Background())
				return channels.Notify(notification.Message{Kind: notification.EventAI, Level: "info", Title: title, Text: text, Channels: settings.Brief.Channels})
			}
		}
	}
	if core := services.AI; core != nil {
		hooks.Save = func(ctx context.Context, handover duty.Handover) (string, error) {
			report, err := core.SaveReport(ctx, ai.Report{Kind: "handover", Title: duty.HandoverTitle(handover.To, time.Local), Status: "success", Summary: handover.Summary, Content: handover.Text, CreatedAt: handover.To})
			return report.ID, err
		}
		hooks.Latest = func(ctx context.Context) ([]time.Time, error) {
			reports, err := core.Reports(ctx, "handover", 3)
			if err != nil {
				return nil, err
			}
			out := []time.Time{}
			for _, report := range reports {
				out = append(out, report.CreatedAt)
			}
			return out, nil
		}
		if automation := services.AIAutomation; automation != nil {
			hooks.Narrate = func(ctx context.Context, facts string) (string, error) {
				settings := automation.Settings(ctx)
				if settings.RunAs == "" {
					return "", nil
				}
				runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()
				result, err := core.RunTask(runCtx, ai.TaskRequest{UserID: settings.RunAs, Role: "admin", ProviderID: settings.ProviderID, Model: settings.Model, Mode: ai.ModeStandard, ContextType: "duty.handover", Prompt: handoverPrompt + facts + ai.ReportLanguageRule(settings.Language), MaxTokens: 20000})
				return result.Content, err
			}
		}
	}
	if recorder := services.Audit; recorder != nil {
		hooks.AuditDigest = func(ctx context.Context, since time.Time) string {
			return auditDigest(ctx, recorder, since)
		}
	}
	return hooks
}

const handoverPrompt = "Write a three-to-five sentence opening for today's handover from the list below. Use only the facts in the list: do not call tools, do not add hosts, numbers or events that are not in it, do not give advice beyond what the list says needs a decision. Plain text, no headings.\n\n"

// auditDigest counts the audit records of the period by action and outcome.
func auditDigest(ctx context.Context, recorder *audit.Service, since time.Time) string {
	events, err := recorder.List(ctx, audit.Filter{Since: since, Limit: 1000})
	if err != nil {
		return ""
	}
	counts := map[string]int{}
	failed := 0
	people := map[string]bool{}
	for _, event := range events {
		counts[event.Action]++
		if event.Outcome == "failed" || event.Outcome == "denied" {
			failed++
		}
		if event.UserID != "" {
			people[event.UserID] = true
		}
	}
	type row struct {
		action string
		count  int
	}
	rows := []row{}
	for action, count := range counts {
		rows = append(rows, row{action, count})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].count != rows[j].count {
			return rows[i].count > rows[j].count
		}
		return rows[i].action < rows[j].action
	})
	lines := []string{fmt.Sprintf("%d 条记录，%d 人，%d 条失败或被拒 / %d records, %d people, %d failed or denied", len(events), len(people), failed, len(events), len(people), failed)}
	for index, item := range rows {
		if index == 8 {
			break
		}
		lines = append(lines, fmt.Sprintf("%s × %d", item.action, item.count))
	}
	return strings.Join(lines, "\n")
}

// dutyCanHost: a member sees the items of the hosts they may reach.
func (s *Server) dutyCanHost(user hosts.User, hostID string) bool {
	if s.services.Hosts == nil {
		return true
	}
	_, err := s.services.Hosts.AuthorizeHost(user, hostID)
	return err == nil
}

// DutySummary is the duty card for one user in short, for the AI's
// panel_overview: counts per group, the streak and what needs a decision.
func (s *Server) DutySummary(ctx context.Context, userID, role string) (map[string]any, error) {
	if s == nil || s.services.Duty == nil {
		return nil, errors.New("duty feed unavailable")
	}
	viewer := duty.Viewer{UserID: userID, Role: role, ReadOnly: role == "readonly"}
	if role != "admin" {
		user := hosts.User{ID: userID, Role: role}
		viewer.CanHost = func(hostID string) bool { return s.dutyCanHost(user, hostID) }
	}
	feed, err := s.services.Duty.Feed(ctx, viewer)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	decide := []string{}
	for _, group := range feed.Groups {
		counts[group.Group] = group.Total
		if group.Group != duty.GroupDecide {
			continue
		}
		for index, item := range group.Items {
			if index == 10 {
				break
			}
			decide = append(decide, item.Title)
		}
	}
	return map[string]any{"counts": counts, "daysWithoutYou": feed.Streak, "needsDecision": decide, "unreadSources": feed.Unread}, nil
}

// categoryName is the name of a fix category's built-in runbook.
func categoryName(category string) string {
	for _, item := range remedy.Templates() {
		if item.Category == category {
			return item.Name
		}
	}
	return category
}

// dutyHandovers reads the saved handovers for the handover API.
func dutyHandovers(services *Services) func(ctx context.Context, limit int) ([]ai.Report, error) {
	if services.AI == nil {
		return nil
	}
	return func(ctx context.Context, limit int) ([]ai.Report, error) {
		return services.AI.Reports(ctx, "handover", limit)
	}
}
