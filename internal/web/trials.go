package web

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hostsoft"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
)

// wireTrials builds the trial service (design F2). Kinds of change register
// themselves on services.Trials.Registry as they gain a trial option.
func wireTrials(services *Services) {
	if services.Trials != nil || services.Database == nil {
		return
	}
	service := &trial.Service{Store: trial.NewSQLStore(services.Database), Registry: &trial.Registry{}}
	if soft := newHostSoft(services.HostExec); soft != nil {
		kinds := hostsoft.TrialKinds{Service: soft, User: trialUser, Extra: trialWebSignals(services.SiteSSL, services.Probe)}
		for _, kind := range kinds.All() {
			service.Registry.Register(kind)
		}
		service.Reader = trialReader{kinds: kinds, exec: services.HostExec, probe: services.Probe}
	}
	if agents := services.Agents; agents != nil {
		service.Online = func(ctx context.Context, hostID string) bool {
			record, err := agents.ByHost(ctx, hostID)
			return err == nil && strings.EqualFold(record.Status, "online")
		}
	}
	service.Changed = func(ctx context.Context, item trial.Trial) {
		if feed := services.Duty; feed != nil {
			feed.Invalidate()
		}
		// Decisions a person made are audited by the API; the panel's own
		// are recorded here.
		if item.DecidedBy == "system" && item.State != trial.Watching {
			audit.RecordBestEffort(ctx, services.Audit, audit.Event{UserID: "system", Role: "system", Action: "trial." + string(item.State), HostID: item.HostID, Target: item.Kind + ":" + item.Object, Outcome: "success", Message: item.VerdictReason})
		}
	}
	if security := services.Security; security != nil && security.HostTimed == nil {
		security.HostTimed = func(ctx context.Context, hostID, object string, kept bool, reason, reasonEN string) {
			_, _ = service.Record(ctx, hostID, object, kept, reason, reasonEN)
		}
	}
	services.Trials = service
}

// startTrials resumes the watch: trials left watching by a restart are
// judged on the first tick.
func (s *Server) startTrials() {
	if service := s.services.Trials; service != nil {
		go service.Run(context.Background(), 30*time.Second)
	}
}

// trialItems puts trials on the duty card: watching ones under watching,
// reverted, undecided and failed ones for a decision, kept ones as handled.
func trialItems(ctx context.Context, service *trial.Service, hostName func(string) string, now time.Time) ([]duty.Item, error) {
	list, err := service.List(ctx, trial.Filter{Since: now.Add(-72 * time.Hour), Limit: 200})
	if err != nil {
		return nil, err
	}
	out := []duty.Item{}
	for _, item := range list {
		label := item.Label
		if label == "" {
			label = item.Object
		}
		params := map[string]string{"object": label, "host": hostName(item.HostID), "reason": item.VerdictReason}
		ref := duty.Ref{Type: "trial", ID: item.ID, HostID: item.HostID, Path: "/"}
		revert := &duty.Undo{Method: "POST", Path: "/api/v8/trials/" + item.ID + "/revert"}
		decidedAt := item.StartedAt
		if item.DecidedAt != nil {
			decidedAt = *item.DecidedAt
		}
		if item.Kind == trial.KindHostTimed {
			// The host timed it; the firewall page has its own undo.
			revert = nil
		}
		var entry duty.Item
		switch item.State {
		case trial.Watching:
			params["minutes"] = strconv.Itoa(max(int(item.EndsAt.Sub(now).Minutes()+0.5), 0))
			entry = duty.New(duty.GroupWatching, duty.KindTrialWatching, "trial:"+item.ID, params)
			entry.At, entry.Undo = item.StartedAt, revert
		case trial.Reverted:
			if item.DecidedBy != "system" {
				continue
			}
			entry = duty.New(duty.GroupDecide, duty.KindTrialReverted, "trial-reverted:"+item.ID, params)
			entry.Level, entry.At = "warning", decidedAt
		case trial.Undecided:
			entry = duty.New(duty.GroupDecide, duty.KindTrialUndecided, "trial-undecided:"+item.ID, params)
			entry.Level, entry.At, entry.Undo = "warning", decidedAt, revert
		case trial.RevertFailed:
			entry = duty.New(duty.GroupDecide, duty.KindTrialRevertFailed, "trial-failed:"+item.ID, params)
			entry.Level, entry.At = "critical", decidedAt
		case trial.Kept:
			if now.Sub(decidedAt) > 24*time.Hour {
				continue
			}
			entry = duty.New(duty.GroupHandled, duty.KindTrialKept, "trial-kept:"+item.ID, params)
			entry.At, entry.Undo = decidedAt, revert
		default:
			continue
		}
		entry.Ref = ref
		if entry.Undo != nil {
			entry.Actions = []string{duty.ActionUndo}
		}
		switch {
		case item.DecidedBy == "system" && item.State != trial.Watching:
			entry.Actor = duty.ActorSystem
		case item.ActorKind == trial.ActorAI:
			entry.Actor = duty.ActorAI
		case item.ActorKind == trial.ActorPolicy:
			entry.Actor = duty.ActorPolicy
		default:
			entry.Actor = duty.ActorPerson
		}
		out = append(out, entry)
	}
	return out, nil
}

// Trials is the trial service, for the AI tools (nil without a database).
func (s *Server) Trials() *trial.Service { return s.services.Trials }
