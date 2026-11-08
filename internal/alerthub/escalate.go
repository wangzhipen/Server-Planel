package alerthub

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// Escalation says where an alert goes when nobody acknowledges it in time.
type Escalation struct {
	After    time.Duration
	Channels []string
	// Warnings escalates warnings too; otherwise only critical alerts.
	Warnings bool
}

// escalate sends, once, the firing alerts left unacknowledged past the
// escalation time to the escalation channels.
func (h *Hub) escalate(ctx context.Context, now time.Time) int {
	if h == nil || h.Store == nil || h.Escalation == nil {
		return 0
	}
	rule := h.Escalation(ctx)
	if rule.After <= 0 || len(rule.Channels) == 0 {
		return 0
	}
	events, _, err := h.Store.ListEvents(ctx, Filter{State: Firing, TopLevel: true, Limit: 500})
	if err != nil {
		return 0
	}
	sent := 0
	for _, event := range events {
		if event.AckAt != nil || event.EscalatedAt != nil || event.NotifiedAt == nil || event.Silenced != "" || event.Suppressed != "" {
			continue
		}
		if event.Level != "critical" && !(rule.Warnings && event.Level == "warning") {
			continue
		}
		if now.Sub(*event.NotifiedAt) < rule.After {
			continue
		}
		if event.Level != "critical" && h.Quiet != nil && h.Quiet(event.Level, now) {
			continue
		}
		minutes := int(now.Sub(event.FirstAt).Minutes())
		signal := Signal{
			Source: event.Source, Key: event.Key, Level: event.Level, HostID: event.HostID,
			Title:    "【升级 / Escalated】" + event.Title,
			Text:     fmt.Sprintf("已触发 %d 分钟仍无人确认。\nUnacknowledged for %d minutes.\n\n%s", minutes, minutes, event.Text),
			Kind:     "alert.escalated",
			Channels: rule.Channels,
			Link:     h.link(event.ID),
		}
		if h.Send != nil && h.Send(messageOf(signal)) > 0 {
			sent++
		}
		at := now
		event.EscalatedAt = &at
		h.save(ctx, event)
	}
	return sent
}

// Stats is how the alerts of a period went: how quickly they were noticed
// and fixed, and which ones keep coming back.
type Stats struct {
	Since    time.Time `json:"since"`
	Total    int       `json:"total"`
	Critical int       `json:"critical"`
	Warning  int       `json:"warning"`
	// MTTA and MTTR are mean seconds to acknowledge and to resolve.
	MTTA         int64       `json:"mtta"`
	MTTR         int64       `json:"mttr"`
	Acknowledged int         `json:"acknowledged"`
	Resolved     int         `json:"resolved"`
	Escalated    int         `json:"escalated"`
	Daily        []StatDay   `json:"daily"`
	Noisiest     []StatAlert `json:"noisiest"`
	Hosts        []StatHost  `json:"hosts"`
	// Truncated: more alerts than are read; the numbers cover the newest.
	Truncated bool `json:"truncated,omitempty"`
}

type StatDay struct {
	Day      string `json:"day"`
	Critical int    `json:"critical"`
	Warning  int    `json:"warning"`
	Other    int    `json:"other"`
}

type StatAlert struct {
	Source string `json:"source"`
	Title  string `json:"title"`
	HostID string `json:"hostId,omitempty"`
	Events int    `json:"events"`
	Repeats int   `json:"repeats"`
	// MTTR is the mean seconds its occurrences took to resolve.
	MTTR int64 `json:"mttr"`
}

type StatHost struct {
	HostID string `json:"hostId"`
	Events int    `json:"events"`
}

const statsLimit = 2000

// Stats reads the alerts that started since a time; visible limits the
// hosts (nil: all; alerts without a host are always counted).
func (h *Hub) Stats(ctx context.Context, since time.Time, visible map[string]bool, location *time.Location) Stats {
	stats := Stats{Since: since, Daily: []StatDay{}, Noisiest: []StatAlert{}, Hosts: []StatHost{}}
	if h == nil || h.Store == nil {
		return stats
	}
	if location == nil {
		location = time.Local
	}
	days := map[string]*StatDay{}
	for day := since.In(location); !day.After(h.now().In(location)); day = day.AddDate(0, 0, 1) {
		key := day.Format("2006-01-02")
		days[key] = &StatDay{Day: key}
	}
	type group struct {
		alert    StatAlert
		repairs  time.Duration
		repaired int
	}
	groups := map[string]*group{}
	byHost := map[string]int{}
	var ackTotal, fixTotal time.Duration
	for offset := 0; offset < statsLimit; offset += 500 {
		events, _, err := h.Store.ListEvents(ctx, Filter{TopLevel: true, Limit: 500, Offset: offset})
		if err != nil {
			break
		}
		older := false
		for _, event := range events {
			if event.LastAt.Before(since) {
				older = true
				continue
			}
			if event.FirstAt.Before(since) || event.State == Notice {
				continue
			}
			if event.HostID != "" && visible != nil && !visible[event.HostID] {
				continue
			}
			stats.Total++
			day := days[event.FirstAt.In(location).Format("2006-01-02")]
			switch event.Level {
			case "critical":
				stats.Critical++
				if day != nil {
					day.Critical++
				}
			case "warning":
				stats.Warning++
				if day != nil {
					day.Warning++
				}
			default:
				if day != nil {
					day.Other++
				}
			}
			if event.AckAt != nil && event.AckAt.After(event.FirstAt) {
				stats.Acknowledged++
				ackTotal += event.AckAt.Sub(event.FirstAt)
			}
			if event.EscalatedAt != nil {
				stats.Escalated++
			}
			key := event.Source + "|" + event.HostID + "|" + event.Title
			entry := groups[key]
			if entry == nil {
				entry = &group{alert: StatAlert{Source: event.Source, Title: event.Title, HostID: event.HostID}}
				groups[key] = entry
			}
			entry.alert.Events++
			entry.alert.Repeats += max(event.Count, 1)
			if event.ResolvedAt != nil && event.ResolvedAt.After(event.FirstAt) {
				stats.Resolved++
				fixTotal += event.ResolvedAt.Sub(event.FirstAt)
				entry.repairs += event.ResolvedAt.Sub(event.FirstAt)
				entry.repaired++
			}
			if event.HostID != "" {
				byHost[event.HostID]++
			}
		}
		if older || len(events) < 500 {
			break
		}
		if offset+500 >= statsLimit {
			stats.Truncated = true
		}
	}
	if stats.Acknowledged > 0 {
		stats.MTTA = int64(ackTotal.Seconds()) / int64(stats.Acknowledged)
	}
	if stats.Resolved > 0 {
		stats.MTTR = int64(fixTotal.Seconds()) / int64(stats.Resolved)
	}
	for _, day := range days {
		stats.Daily = append(stats.Daily, *day)
	}
	sort.Slice(stats.Daily, func(i, j int) bool { return stats.Daily[i].Day < stats.Daily[j].Day })
	for _, entry := range groups {
		if entry.repaired > 0 {
			entry.alert.MTTR = int64(entry.repairs.Seconds()) / int64(entry.repaired)
		}
		stats.Noisiest = append(stats.Noisiest, entry.alert)
	}
	sort.Slice(stats.Noisiest, func(i, j int) bool {
		a, b := stats.Noisiest[i], stats.Noisiest[j]
		if a.Events != b.Events {
			return a.Events > b.Events
		}
		if a.Repeats != b.Repeats {
			return a.Repeats > b.Repeats
		}
		return a.Title < b.Title
	})
	if len(stats.Noisiest) > 10 {
		stats.Noisiest = stats.Noisiest[:10]
	}
	for hostID, count := range byHost {
		stats.Hosts = append(stats.Hosts, StatHost{HostID: hostID, Events: count})
	}
	sort.Slice(stats.Hosts, func(i, j int) bool {
		if stats.Hosts[i].Events != stats.Hosts[j].Events {
			return stats.Hosts[i].Events > stats.Hosts[j].Events
		}
		return stats.Hosts[i].HostID < stats.Hosts[j].HostID
	})
	if len(stats.Hosts) > 10 {
		stats.Hosts = stats.Hosts[:10]
	}
	return stats
}
