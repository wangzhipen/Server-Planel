package audit

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Hotspot is one kind of failure that keeps happening: the same action on the
// same kind of target for the same reason, however many hosts or IDs it hit.
type Hotspot struct {
	Action string    `json:"action"`
	Target string    `json:"target"`
	Reason string    `json:"reason"`
	Count  int       `json:"count"`
	Hosts  []string  `json:"hosts"`
	Users  []string  `json:"users"`
	First  time.Time `json:"first"`
	Last   time.Time `json:"last"`
	// Background is set when only the panel's own engines hit it (no person).
	Background bool `json:"background"`
}

// Hotspots is the failure summary of the last days.
type Hotspots struct {
	Days     int       `json:"days"`
	Failed   int       `json:"failed"`
	Kinds    int       `json:"kinds"`
	Partial  bool      `json:"partial"`
	Items    []Hotspot `json:"items"`
	Computed time.Time `json:"computed"`
}

const (
	hotspotPage  = 500
	hotspotPages = 20
	hotspotTop   = 25
)

var (
	hotspotIDs    = regexp.MustCompile(`(?i)host-[0-9a-f-]{36}|\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b|\bws_[0-9a-f]+|\buser:[A-Za-z0-9_-]+|\b[A-Za-z0-9_-]{32,}\b`)
	hotspotNumber = regexp.MustCompile(`\b\d{2,}\b`)
	hotspotStatus = regexp.MustCompile(`→ (\d{3})\s*(.*)$`)
	hotspotTiming = regexp.MustCompile(`\s*(duration|elapsed)=\S+`)
)

// hotspotShape removes what differs between two occurrences of one problem:
// IDs, long numbers and timings.
func hotspotShape(text string) string {
	text = hotspotIDs.ReplaceAllString(text, "…")
	text = hotspotTiming.ReplaceAllString(text, "")
	text = hotspotNumber.ReplaceAllString(text, "N")
	return strings.TrimSpace(text)
}

// hotspotReason is the part of a failure message that says why.
func hotspotReason(event Event) string {
	if match := hotspotStatus.FindStringSubmatch(event.Message); match != nil {
		rest := hotspotShape(strings.TrimSuffix(strings.TrimSpace(match[2]), "· via AI"))
		return Reason(strings.TrimSpace(match[1]+" "+rest), 160)
	}
	return Reason(hotspotShape(event.Message), 160)
}

// SummariseHotspots groups failed events into hotspots, most frequent first.
func SummariseHotspots(events []Event, days int, hostName func(string) string) Hotspots {
	type bucket struct {
		item   Hotspot
		hosts  map[string]bool
		users  map[string]bool
		people bool
	}
	buckets := map[string]*bucket{}
	failed := 0
	for _, event := range events {
		if event.Outcome != "failed" {
			continue
		}
		failed++
		target := hotspotShape(event.Target)
		reason := hotspotReason(event)
		key := event.Action + "\x00" + target + "\x00" + reason
		b := buckets[key]
		if b == nil {
			b = &bucket{item: Hotspot{Action: event.Action, Target: target, Reason: reason, First: event.CreatedAt, Last: event.CreatedAt}, hosts: map[string]bool{}, users: map[string]bool{}}
			buckets[key] = b
		}
		b.item.Count++
		if event.CreatedAt.Before(b.item.First) {
			b.item.First = event.CreatedAt
		}
		if event.CreatedAt.After(b.item.Last) {
			b.item.Last = event.CreatedAt
		}
		if event.HostID != "" {
			name := event.HostID
			if hostName != nil {
				if found := hostName(event.HostID); found != "" {
					name = found
				}
			}
			b.hosts[name] = true
		}
		if event.Username != "" {
			b.users[event.Username] = true
			b.people = true
		}
	}
	out := Hotspots{Days: days, Failed: failed, Kinds: len(buckets), Items: []Hotspot{}, Computed: time.Now().UTC()}
	for _, b := range buckets {
		item := b.item
		item.Hosts = sortedKeys(b.hosts)
		item.Users = sortedKeys(b.users)
		item.Background = !b.people
		out.Items = append(out.Items, item)
	}
	sort.Slice(out.Items, func(i, j int) bool {
		if out.Items[i].Count != out.Items[j].Count {
			return out.Items[i].Count > out.Items[j].Count
		}
		return out.Items[i].Last.After(out.Items[j].Last)
	})
	if len(out.Items) > hotspotTop {
		out.Items = out.Items[:hotspotTop]
	}
	return out
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Hotspots reads the failures of the last days, background engines included,
// and groups them. Reading stops after 10,000 failures (Partial is then set).
func (s *Service) Hotspots(ctx context.Context, days int, hostName func(string) string) (Hotspots, error) {
	if days <= 0 || days > 90 {
		days = 7
	}
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	events := []Event{}
	partial := false
	for page := 0; page < hotspotPages; page++ {
		batch, err := s.List(ctx, Filter{Outcome: "failed", Since: since, IncludeSystem: true, Limit: hotspotPage, Offset: page * hotspotPage})
		if err != nil {
			return Hotspots{}, err
		}
		events = append(events, batch...)
		if len(batch) < hotspotPage {
			break
		}
		if page == hotspotPages-1 {
			partial = true
		}
	}
	out := SummariseHotspots(events, days, hostName)
	out.Partial = partial
	return out, nil
}
