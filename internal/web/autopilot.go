package web

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"log"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/autopilot"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// newAutopilot builds the daily brief, quiet hours and autonomy settings
// over the panel's own state.
func newAutopilot(services Services, hub *alerthub.Hub) *autopilot.Service {
	service := &autopilot.Service{Location: time.Local}
	if services.Settings != nil {
		service.Store = services.Settings
	}
	if channels := services.NotifyChannels; channels != nil {
		service.Notify = func(level, title, text string, chosen []string) int {
			return channels.Notify(notification.Message{Kind: notification.EventAI, Level: level, Title: title, Text: text, Channels: chosen})
		}
	}
	sources := autopilot.Sources{Hub: hub}
	if resolver := services.Hosts; resolver != nil {
		sources.HostName = func(hostID string) string {
			host, err := resolver.AuthorizeHost(alertHubUser, hostID)
			if err != nil {
				return ""
			}
			return host.Name
		}
	}
	if analyzer := services.Insight; analyzer != nil {
		sources.DiskForecasts = func() map[string]float64 {
			out := map[string]float64{}
			for _, item := range analyzer.Results(nil) {
				if item.Disk != nil && item.Disk.DaysLeft > 0 {
					out[item.HostID] = item.Disk.DaysLeft
				}
			}
			return out
		}
	}
	if certificates := services.SiteSSL; certificates != nil {
		sources.Certificates = func(ctx context.Context) []autopilot.Certificate {
			items, err := certificates.List(ctx, "")
			if err != nil {
				return nil
			}
			out := []autopilot.Certificate{}
			for _, item := range items {
				expires, _ := time.Parse(time.RFC3339, item.NotAfter)
				out = append(out, autopilot.Certificate{Domain: item.Domain, HostID: item.HostID, NotAfter: expires, Failed: item.State == "failed"})
			}
			return out
		}
	}
	if tasks := services.TaskCenter; tasks != nil {
		sources.FailedTasks = func(ctx context.Context, since time.Time) []autopilot.FailedTask {
			items, _, err := tasks.List(ctx, alertHubUser.ID, alertHubUser.Role, taskcenter.Filter{Status: taskcenter.Failed, Limit: 50})
			if err != nil {
				return nil
			}
			out := []autopilot.FailedTask{}
			for _, item := range items {
				if item.FinishedAt.After(since) {
					out = append(out, autopilot.FailedTask{ID: item.ID, Name: item.Name, Error: item.ErrorMessage, At: item.FinishedAt})
				}
			}
			return out
		}
	}
	if security := services.Security; security != nil {
		sources.OutdatedAgents = func(ctx context.Context) []string {
			rows, _, err := security.AgentVersions(ctx)
			if err != nil {
				return nil
			}
			names := []string{}
			for _, row := range rows {
				if row.Upgradable {
					names = append(names, row.Name)
				}
			}
			return names
		}
	}
	if core := services.AI; core != nil {
		sources.Inspection = func(ctx context.Context, since time.Time) string {
			reports, err := core.Reports(ctx, "inspection", 5)
			if err != nil {
				return ""
			}
			for _, report := range reports {
				if report.Status == "success" && report.CreatedAt.After(since) && report.Summary != "" {
					return report.Summary
				}
			}
			return ""
		}
	}
	if probes := services.Probe; probes != nil {
		sources.Budgets = func(ctx context.Context) []autopilot.Budget {
			checks, err := probes.List(ctx)
			if err != nil {
				return nil
			}
			out := []autopilot.Budget{}
			for _, check := range checks {
				if check.Enabled && check.Budget != nil {
					out = append(out, autopilot.Budget{Name: check.Name, Target: check.Budget.Target, Remaining: check.Budget.Remaining})
				}
			}
			return out
		}
	}
	if analyzer := services.Insight; analyzer != nil {
		sources.Capacity = func(ctx context.Context) (grow, spare []string) {
			for _, row := range analyzer.Capacity(ctx, nil) {
				switch row.Verdict {
				case "grow":
					grow = append(grow, row.Name)
				case "spare":
					spare = append(spare, row.Name)
				}
			}
			return grow, spare
		}
	}
	if knowledge := services.AIKnowledge; knowledge != nil {
		sources.PendingKnowledge = knowledge.Pending
	}
	if core := services.AI; core != nil {
		sources.AIUsage = func(ctx context.Context) (int64, int64) {
			return core.MonthTokens(ctx), core.Budget(ctx).MonthlyTokens
		}
	}
	if security := services.Security; security != nil {
		sources.Security = func(ctx context.Context) (autopilot.SecuritySummary, bool) {
			overview, err := security.Overview(ctx)
			if err != nil {
				return autopilot.SecuritySummary{}, false
			}
			return autopilot.SecuritySummary{Score: overview.Score, Open: overview.Open, Serious: overview.Severity["critical"] + overview.Severity["high"]}, true
		}
	}
	if backups := services.BackupCenter; backups != nil {
		sources.Backups = func(ctx context.Context) (autopilot.BackupSummary, bool) {
			items, err := backups.ProtectionForActor(ctx, alertHubUser)
			if err != nil {
				return autopilot.BackupSummary{}, false
			}
			summary := autopilot.BackupSummary{Behind: []string{}, Unverified: []string{}}
			for _, item := range items {
				if !item.Enabled {
					continue
				}
				summary.Policies++
				if item.State == "overdue" || item.State == "never" {
					summary.Behind = append(summary.Behind, item.Name)
				} else if item.LastArtifactID != "" && item.Verification != backupcenter.VerificationVerified {
					summary.Unverified = append(summary.Unverified, item.Name)
				}
			}
			return summary, true
		}
	}
	if probes := services.Probe; probes != nil {
		sources.Availability = func(ctx context.Context) (autopilot.Availability, bool) {
			checks, err := probes.List(ctx)
			if err != nil {
				return autopilot.Availability{}, false
			}
			out := autopilot.Availability{}
			var day, week float64
			for _, check := range checks {
				// A check with no answers yet reports a negative availability.
				// Pings test the line to a host, not a site.
				if !check.Enabled || check.Spec.Kind == probe.KindPing || check.Availability7d < 0 || check.Availability24h < 0 {
					continue
				}
				out.Checks++
				day += check.Availability24h
				week += check.Availability7d
			}
			if out.Checks > 0 {
				out.Percent24, out.Percent7d = day/float64(out.Checks), week/float64(out.Checks)
			}
			return out, true
		}
	}
	service.Sources = sources
	return service
}

// wireAutopilot connects quiet hours and automatic fixes to the alert hub
// and starts the daily brief.
func wireAutopilot(services *Services, hub *alerthub.Hub) {
	if services.Autopilot == nil {
		services.Autopilot = newAutopilot(*services, hub)
	}
	if services.Remedies == nil {
		services.Remedies = newRemedies(*services)
		remedies := services.Remedies
		go func() {
			// The track record starts from the fixes already on the alerts.
			if count, err := remedies.Backfill(context.Background()); err != nil {
				log.Printf("remedy: backfill: %v", err)
			} else if count > 0 {
				log.Printf("remedy: track record has %d fixes from the alerts", count)
			}
			remedies.Resume(context.Background())
		}()
	}
	if hub == nil {
		return
	}
	if services.Settings != nil {
		hub.Quiet = services.Autopilot.Quiet
		hub.Escalation = services.Autopilot.Escalation
		services.Remedies.Autonomy = services.Autopilot.Autonomy
		services.Remedies.SetMode = services.Autopilot.SetCategory
		hub.OnFiring = services.Remedies.Auto
		hub.Link = services.Autopilot.Link
	}
	if services.Database != nil {
		services.Autopilot.Start(context.Background())
	}
	wireAIConfirmations(services)
}

// wireAIConfirmations announces AI changes that wait for their user and
// records the ones that expire (plan A2). The message links to the panel
// and never carries a way to approve.
func wireAIConfirmations(services *Services) {
	if services.AI == nil {
		return
	}
	hooks := ai.ConfirmationHooks{}
	if channels := services.NotifyChannels; channels != nil {
		pilot := services.Autopilot
		hooks.Notify = func(userID, title, text, path string) {
			link := ""
			if pilot != nil {
				link = pilot.PanelLink(path)
			}
			if link != "" {
				text += "\n" + link
			} else {
				text += "\n面板 → 顶栏通知 → 待我确认 / Panel → bell → Waiting for me"
			}
			channels.Notify(notification.Message{Kind: notification.EventAI, Level: "warning", Title: title, Text: text, Link: link, Path: path})
		}
	}
	if recorder := services.Audit; recorder != nil {
		hooks.Record = func(ctx context.Context, userID, action, hostID, target, message string) {
			audit.RecordBestEffort(ctx, recorder, audit.Event{UserID: userID, Action: action, HostID: hostID, Target: target, Outcome: "cancelled", Message: message})
		}
	}
	services.AI.SetConfirmationHooks(hooks)
	if services.Database != nil {
		services.AI.StartConfirmationSweeper(context.Background())
	}
}
