package web

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/autoupdate"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var updateEngineUser = hosts.User{ID: "update-engine", Role: "admin"}

// startAutoUpdates builds the scheduled update engine and starts it. Without a
// database or the host channel its routes answer 503.
func (s *Server) startAutoUpdates() *v8api.AutoUpdateHandler {
	handler := &v8api.AutoUpdateHandler{Audit: s.services.Audit, Zone: func() string { return time.Now().Format("MST -07:00") }}
	exec, resolver, hub := s.services.HostExec, s.services.Hosts, s.services.AlertHub
	if s.services.Database == nil || exec == nil || resolver == nil {
		return handler
	}
	find := func(hostID string) (hosts.Host, bool) {
		host, err := resolver.AuthorizeHost(updateEngineUser, hostID)
		return host, err == nil
	}
	fire := func(signal alerthub.Signal) {
		if hub != nil {
			signal.Source, signal.NoAI = "security", true
			hub.Fire(context.Background(), signal)
		}
	}
	engine := &autoupdate.Engine{
		Store: autoupdate.NewStore(s.services.Database),
		Exec: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
			result, err := exec.RunRoot(ctx, updateEngineUser, hostID, script, timeout)
			return result.Output, err
		},
		Known: func(hostID string) bool {
			host, ok := find(hostID)
			return ok && host.Enabled
		},
		Began: func(hostID string, started bool) {
			if hub == nil {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if started {
				_, _ = hub.Maintain(ctx, hostID, alerthub.KindChange, "system updates", time.Now().Add(25*time.Minute), "panel")
				return
			}
			_ = hub.EndMaintenance(ctx, hostID, alerthub.KindChange, 2*time.Minute)
		},
		Started: func(run autoupdate.Run) {
			if !strings.HasPrefix(run.Slot, "manual-") {
				audit.RecordBestEffort(context.Background(), s.services.Audit, audit.Event{UserID: updateEngineUser.ID, Role: "system", Action: "software.host.auto_update.start", HostID: run.HostID, Target: "system updates", Outcome: "success"})
			}
		},
		Ended: func(run autoupdate.Run) {
			outcome := "success"
			if run.State != autoupdate.StateDone {
				outcome = "failure"
			}
			audit.RecordBestEffort(context.Background(), s.services.Audit, audit.Event{UserID: updateEngineUser.ID, Role: "system", Action: "software.host.auto_update.finish", HostID: run.HostID, Target: "system updates", Outcome: outcome, Message: strings.TrimSpace(fmt.Sprintf("%d packages; %s", len(run.Changes), run.Error))})
			if host, ok := find(run.HostID); ok {
				for _, signal := range updateSignals(run, host.Name) {
					fire(signal)
				}
			}
		},
		RebootDone: func(hostID string) {
			host, _ := find(hostID)
			fire(rebootSignal(hostID, host.Name, false))
		},
	}
	handler.Engine, handler.Hosts = engine, resolver
	go engine.Run(s.runtimeShutdown)
	return handler
}

func rebootSignal(hostID, name string, needed bool) alerthub.Signal {
	return alerthub.Signal{
		Key: "auto-update-reboot:" + hostID, HostID: hostID, Level: "info", Resolved: !needed,
		Title: fmt.Sprintf("主机 %s 更新后需要重启 / Host %s needs a restart after its updates", name, name),
		Text:  stamped("有更新要重启后才生效（例如内核）。面板不会自动重启主机，请找合适的时间重启。\nSome updates take effect after a restart (the kernel, for example). The panel never restarts a host by itself; pick a moment that suits."),
	}
}

// updateSignals are the alerts a finished run opens or closes.
func updateSignals(run autoupdate.Run, name string) []alerthub.Signal {
	signal := alerthub.Signal{Key: "auto-update:" + run.HostID, HostID: run.HostID, Level: "warning"}
	switch {
	case run.State == autoupdate.StateMissed:
		signal.Title = fmt.Sprintf("主机 %s 没能按时更新 / Host %s missed its scheduled updates", name, name)
		signal.Text = stamped("更新时段内没能在这台主机上开始更新：" + run.Error + "\nThe updates could not be started on this host within their window.")
	case run.State != autoupdate.StateDone:
		signal.Title = fmt.Sprintf("主机 %s 的系统更新失败 / System updates failed on %s", name, name)
		signal.Text = stamped(run.Error)
		if len(run.BrokenServices) > 0 {
			signal.Text += "\n更新后失败的服务 Services that failed: " + strings.Join(run.BrokenServices, ", ")
		}
	case len(run.BrokenServices) > 0:
		signal.Title = fmt.Sprintf("主机 %s 更新后有服务起不来 / Services failed after the updates on %s", name, name)
		signal.Text = stamped("更新后失败的服务 Services that failed: " + strings.Join(run.BrokenServices, ", ") + "\n可以在「软件 → 更新」里回滚刚升级的软件包。\nThe packages just upgraded can be rolled back under Software → Updates.")
	default:
		signal.Resolved = true
		signal.Title = fmt.Sprintf("主机 %s 的系统更新已恢复正常 / System updates on %s are fine again", name, name)
	}
	signals := []alerthub.Signal{signal}
	if run.State != autoupdate.StateMissed && (run.State == autoupdate.StateDone || run.RebootRequired) {
		signals = append(signals, rebootSignal(run.HostID, name, run.RebootRequired))
	}
	return signals
}
