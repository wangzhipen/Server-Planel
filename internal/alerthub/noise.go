package alerthub

import (
	"context"
	"sort"
	"time"
)

// Noise is an alert that fired often lately and mostly cleared by itself:
// a rule that is too tight, or a check that flaps.
type Noise struct {
	Source string `json:"source"`
	Key    string `json:"key"`
	Title  string `json:"title"`
	HostID string `json:"hostId,omitempty"`
	// Count is how often it fired in the window; Brief how many of those
	// cleared within five minutes; Notified how many reached someone.
	Count    int `json:"count"`
	Brief    int `json:"brief"`
	Notified int `json:"notified"`
	// Kind: flapping (mostly cleared within minutes) or frequent.
	Kind string    `json:"kind"`
	Last time.Time `json:"last"`
}

// Noise finds the alerts of the last 30 days worth tuning: five or more
// firings of one alert where most cleared within five minutes, or ten or
// more in all. The noisiest come first.
func (h *Hub) Noise(ctx context.Context) []Noise {
	out := []Noise{}
	if h == nil || h.Store == nil {
		return out
	}
	items, _, err := h.Store.ListEvents(ctx, Filter{Limit: 500})
	if err != nil {
		return out
	}
	since := h.now().AddDate(0, 0, -30)
	groups := map[string]*Noise{}
	order := []string{}
	for _, event := range items {
		if event.LastAt.Before(since) || event.Source == SourceIncident || event.State == Notice || event.Silenced != "" {
			continue
		}
		key := event.Source + "\x00" + event.Key
		group := groups[key]
		if group == nil {
			group = &Noise{Source: event.Source, Key: event.Key, Title: event.Title, HostID: event.HostID}
			groups[key] = group
			order = append(order, key)
		}
		group.Count++
		if event.ResolvedAt != nil && event.ResolvedAt.Sub(event.FirstAt) < 5*time.Minute {
			group.Brief++
		}
		if event.NotifiedAt != nil {
			group.Notified++
		}
		if event.LastAt.After(group.Last) {
			group.Last = event.LastAt
		}
	}
	for _, key := range order {
		group := groups[key]
		switch {
		case group.Count >= 5 && group.Brief*10 >= group.Count*6:
			group.Kind = "flapping"
		case group.Count >= 10:
			group.Kind = "frequent"
		default:
			continue
		}
		out = append(out, *group)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}
