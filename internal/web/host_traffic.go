package web

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// hostTrafficWatcher alerts when a host is about to use up the traffic its
// plan includes, and closes the alert with the next period.
type hostTrafficWatcher struct {
	hub   *alerthub.Hub
	plans interface {
		Plan(string) (monitoring.HostPlan, *monitoring.HostTraffic)
	}
	hosts interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
	}
}

func (w *hostTrafficWatcher) run(stop <-chan struct{}) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		w.check(context.Background(), time.Now())
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}

func (w *hostTrafficWatcher) check(ctx context.Context, now time.Time) {
	items, err := w.hosts.AccessibleHosts(alertHubUser)
	if err != nil {
		log.Printf("host traffic: list hosts: %v", err)
		return
	}
	for _, host := range items {
		name := host.Name
		if name == "" {
			name = host.Address
		}
		plan, traffic := w.plans.Plan(host.ID)
		w.hub.Fire(ctx, trafficSignal(host.ID, name, plan, traffic, now))
	}
}

func trafficSignal(hostID, name string, plan monitoring.HostPlan, traffic *monitoring.HostTraffic, now time.Time) alerthub.Signal {
	signal := alerthub.Signal{Source: "expiry", Key: "host-traffic:" + hostID, Level: "warning", HostID: hostID, NoAI: true, Resolved: true,
		Title: fmt.Sprintf("主机 %s 的流量快用完了 / Host %s is running out of traffic", name, name)}
	if plan.TrafficLimitBytes <= 0 || traffic == nil {
		return signal
	}
	percent := float64(traffic.UsedBytes) / float64(plan.TrafficLimitBytes) * 100
	runsOut, early := monitoring.TrafficRunsOut(plan, traffic, now)
	switch {
	case percent >= 100:
		signal.Level = "critical"
		signal.Title = fmt.Sprintf("主机 %s 的流量已用完 / Host %s has used up its traffic", name, name)
	case percent >= 80, early:
	default:
		return signal
	}
	signal.Resolved = false
	text := fmt.Sprintf("本期已用 %.0f%%（%s / %s）", percent, gibText(traffic.UsedBytes), gibText(plan.TrafficLimitBytes))
	english := fmt.Sprintf("%.0f%% used this period", percent)
	if early && percent < 100 {
		text += "；按目前的速度将在 " + runsOut.Format("2006-01-02") + " 用完"
		english += "; at this rate it runs out on " + runsOut.Format("2006-01-02")
	}
	signal.Text = stamped(text + "\n" + english)
	return signal
}

func gibText(bytes int64) string { return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30)) }
