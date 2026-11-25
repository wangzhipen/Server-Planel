package web

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/hostprofile"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// hostExpiryWatcher alerts a month before a host's rental or licence runs
// out (critical in the last week and after), and closes the alert once the
// date is moved or cleared.
type hostExpiryWatcher struct {
	hub   *alerthub.Hub
	store *hostprofile.Store
	hosts interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
	}
	mu sync.Mutex
}

func (w *hostExpiryWatcher) run(stop <-chan struct{}) {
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

// check fires or resolves every host's expiry alert; safe to call at any time.
func (w *hostExpiryWatcher) check(ctx context.Context, now time.Time) {
	if w == nil || w.hub == nil || w.store == nil || w.hosts == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	items, err := w.hosts.AccessibleHosts(alertHubUser)
	if err != nil {
		log.Printf("host expiry: list hosts: %v", err)
		return
	}
	names := make(map[string]string, len(items))
	for _, host := range items {
		name := host.Name
		if name == "" {
			name = host.Address
		}
		names[host.ID] = name
	}
	profiles, err := w.store.List(ctx)
	if err != nil {
		log.Printf("host expiry: list profiles: %v", err)
		return
	}
	for _, signal := range expirySignals(profiles, names, now, time.Local) {
		w.hub.Fire(ctx, signal)
	}
	// Profiles of deleted hosts go once the host list is known; so does their alert.
	if len(items) == 0 {
		return
	}
	keep := make(map[string]bool, len(names))
	for id := range names {
		keep[id] = true
	}
	for _, profile := range profiles {
		if !keep[profile.HostID] {
			w.hub.Fire(ctx, alerthub.Signal{Source: "expiry", Key: "host-expiry:" + profile.HostID, Level: "warning", Resolved: true, NoAI: true, HostID: profile.HostID})
		}
	}
	if err := w.store.Forget(ctx, keep); err != nil {
		log.Printf("host expiry: forget deleted hosts: %v", err)
	}
}

func expirySignals(profiles []hostprofile.Profile, names map[string]string, now time.Time, loc *time.Location) []alerthub.Signal {
	byHost := map[string]hostprofile.Profile{}
	for _, profile := range profiles {
		byHost[profile.HostID] = profile
	}
	signals := []alerthub.Signal{}
	for _, reminder := range hostprofile.Reminders(profiles, now, loc) {
		name, known := names[reminder.HostID]
		if !known {
			continue
		}
		profile := byHost[reminder.HostID]
		signal := alerthub.Signal{Source: "expiry", Key: reminder.Key, Level: reminder.Level, HostID: reminder.HostID, Resolved: reminder.Resolved, NoAI: true}
		signal.Title = fmt.Sprintf("主机 %s 即将到期 / Host %s expires soon", name, name)
		if reminder.Resolved {
			signal.Level = "warning"
			signals = append(signals, signal)
			continue
		}
		var zh, en string
		switch {
		case reminder.Days < 0:
			signal.Title = fmt.Sprintf("主机 %s 已到期 / Host %s has expired", name, name)
			zh, en = fmt.Sprintf("已于 %s 到期（%d 天前）", profile.ExpiresOn, -reminder.Days), fmt.Sprintf("expired on %s (%d days ago)", profile.ExpiresOn, -reminder.Days)
		case reminder.Days == 0:
			zh, en = fmt.Sprintf("今天（%s）到期", profile.ExpiresOn), fmt.Sprintf("expires today (%s)", profile.ExpiresOn)
		default:
			zh, en = fmt.Sprintf("将于 %s 到期，还剩 %d 天", profile.ExpiresOn, reminder.Days), fmt.Sprintf("expires on %s, in %d days", profile.ExpiresOn, reminder.Days)
		}
		text := zh
		if profile.Provider != "" {
			text += "；服务商：" + profile.Provider
		}
		if profile.RenewURL != "" {
			text += "；续费：" + profile.RenewURL
		}
		signal.Text = stamped(text + "\n" + en)
		signals = append(signals, signal)
	}
	return signals
}
