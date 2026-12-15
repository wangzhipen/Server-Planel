package alerthub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

const policiesSettingKey = "alerthub.policies.v1"

// PolicyKV is the minimal key-value store interface for persisting alert policies.
type PolicyKV interface {
	Get(ctx context.Context, key string) (string, bool, error)
	SetMany(ctx context.Context, values map[string]string) error
}

// RouteRule routes alerts matching sources/levels/hosts/substring to specific channels.
type RouteRule struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	Sources     []string `json:"sources,omitempty"`
	Levels      []string `json:"levels,omitempty"`
	HostIDs     []string `json:"hostIds,omitempty"`
	Match       string   `json:"match,omitempty"`
	ChannelIDs  []string `json:"channelIds,omitempty"`
	StopOnMatch bool     `json:"stopOnMatch,omitempty"`
}

// InhibitRule suppresses target alerts when a matching active source alert is firing.
type InhibitRule struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Enabled       bool     `json:"enabled"`
	SourceLevel   string   `json:"sourceLevel,omitempty"`
	SourceSources []string `json:"sourceSources,omitempty"`
	TargetLevel   string   `json:"targetLevel,omitempty"`
	TargetSources []string `json:"targetSources,omitempty"`
	SameHost      bool     `json:"sameHost"`
	Match         string   `json:"match,omitempty"`
}

// FlapConfig controls real-time flapping detection and auto-suppression.
type FlapConfig struct {
	Enabled       bool `json:"enabled"`
	WindowMinutes int  `json:"windowMinutes"`
	Threshold     int  `json:"threshold"`
}

// OnCallSchedule defines a rotating on-call roster.
type OnCallSchedule struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Members      []string `json:"members"`
	RotationDays int      `json:"rotationDays"`
	StartDate    string   `json:"startDate"` // YYYY-MM-DD
	ChannelIDs   []string `json:"channelIds,omitempty"`
}

// CurrentMember returns who is currently on call at the given time.
func (s OnCallSchedule) CurrentMember(now time.Time) string {
	if !s.Enabled || len(s.Members) == 0 {
		return ""
	}
	days := s.RotationDays
	if days <= 0 {
		days = 7
	}
	start, err := time.Parse("2006-01-02", s.StartDate)
	if err != nil {
		return s.Members[0]
	}
	elapsed := int(now.UTC().Sub(start.UTC()).Hours() / 24)
	if elapsed < 0 {
		elapsed = 0
	}
	idx := (elapsed / days) % len(s.Members)
	return s.Members[idx]
}

// InboundConfig controls the external alert ingestion webhook (Alertmanager / Grafana / Generic).
type InboundConfig struct {
	Enabled bool   `json:"enabled"`
	Token   string `json:"token"`
}

// PolicySet holds all configurable P2 Alert Center policies.
type PolicySet struct {
	Routes    []RouteRule      `json:"routes"`
	Inhibits  []InhibitRule    `json:"inhibits"`
	Flap      FlapConfig       `json:"flap"`
	Schedules []OnCallSchedule `json:"schedules"`
	Inbound   InboundConfig    `json:"inbound"`
}

// DefaultPolicySet returns sensible defaults.
func DefaultPolicySet() PolicySet {
	return PolicySet{
		Routes:    []RouteRule{},
		Inhibits:  []InhibitRule{},
		Flap:      FlapConfig{Enabled: true, WindowMinutes: 15, Threshold: 4},
		Schedules: []OnCallSchedule{},
		Inbound:   InboundConfig{Enabled: false, Token: ""},
	}
}

// GenerateToken returns a 32-byte hex token for inbound webhooks.
func GenerateToken() string {
	buf := make([]byte, 24)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// GetPolicies loads the current PolicySet (or defaults if unset).
func (h *Hub) GetPolicies(ctx context.Context) PolicySet {
	def := DefaultPolicySet()
	if h == nil || h.PolicyStore == nil {
		return def
	}
	raw, ok, err := h.PolicyStore.Get(ctx, policiesSettingKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return def
	}
	var p PolicySet
	if json.Unmarshal([]byte(raw), &p) != nil {
		return def
	}
	if p.Routes == nil {
		p.Routes = []RouteRule{}
	}
	if p.Inhibits == nil {
		p.Inhibits = []InhibitRule{}
	}
	if p.Schedules == nil {
		p.Schedules = []OnCallSchedule{}
	}
	if p.Flap.WindowMinutes <= 0 {
		p.Flap.WindowMinutes = 15
	}
	if p.Flap.Threshold <= 0 {
		p.Flap.Threshold = 4
	}
	return p
}

// SavePolicies persists the PolicySet.
func (h *Hub) SavePolicies(ctx context.Context, p PolicySet) (PolicySet, error) {
	if h == nil || h.PolicyStore == nil {
		return p, nil
	}
	if p.Inbound.Enabled && strings.TrimSpace(p.Inbound.Token) == "" {
		p.Inbound.Token = GenerateToken()
	}
	if p.Flap.WindowMinutes <= 0 {
		p.Flap.WindowMinutes = 15
	}
	if p.Flap.Threshold <= 0 {
		p.Flap.Threshold = 4
	}
	data, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	if err := h.PolicyStore.SetMany(ctx, map[string]string{policiesSettingKey: string(data)}); err != nil {
		return p, err
	}
	return p, nil
}

// matchRoutes returns the channel IDs matched by routing rules (or nil to fall back to global channels).
func (h *Hub) matchRoutes(ctx context.Context, signal Signal) []string {
	p := h.GetPolicies(ctx)
	if len(p.Routes) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range p.Routes {
		if !r.Enabled || len(r.ChannelIDs) == 0 {
			continue
		}
		if len(r.Sources) > 0 && !containsString(r.Sources, signal.Source) {
			continue
		}
		if len(r.Levels) > 0 && !containsString(r.Levels, signal.Level) {
			continue
		}
		if len(r.HostIDs) > 0 && (signal.HostID == "" || !containsString(r.HostIDs, signal.HostID)) {
			continue
		}
		if m := strings.ToLower(strings.TrimSpace(r.Match)); m != "" {
			if !strings.Contains(strings.ToLower(signal.Title+" "+signal.Key+" "+signal.Text), m) {
				continue
			}
		}
		for _, ch := range r.ChannelIDs {
			if ch != "" && !seen[ch] {
				seen[ch] = true
				out = append(out, ch)
			}
		}
		if r.StopOnMatch {
			break
		}
	}
	return out
}

// matchInhibit checks whether any active firing alert inhibits this signal.
func (h *Hub) matchInhibit(ctx context.Context, signal Signal) string {
	p := h.GetPolicies(ctx)
	if len(p.Inhibits) == 0 || h.Store == nil {
		return ""
	}
	var active []Event
	loaded := false
	for _, rule := range p.Inhibits {
		if !rule.Enabled {
			continue
		}
		if rule.TargetLevel != "" && rule.TargetLevel != signal.Level {
			continue
		}
		if len(rule.TargetSources) > 0 && !containsString(rule.TargetSources, signal.Source) {
			continue
		}
		if m := strings.ToLower(strings.TrimSpace(rule.Match)); m != "" {
			if !strings.Contains(strings.ToLower(signal.Title+" "+signal.Key), m) {
				continue
			}
		}
		if !loaded {
			filter := Filter{State: Firing, Limit: 200}
			if rule.SameHost && signal.HostID != "" {
				filter.HostID = signal.HostID
			}
			active, _, _ = h.Store.ListEvents(ctx, filter)
			loaded = true
		}
		for _, ev := range active {
			if ev.Source == signal.Source && ev.Key == signal.Key {
				continue
			}
			if rule.SameHost && (signal.HostID == "" || ev.HostID != signal.HostID) {
				continue
			}
			if rule.SourceLevel != "" && ev.Level != rule.SourceLevel {
				continue
			}
			if len(rule.SourceSources) > 0 && !containsString(rule.SourceSources, ev.Source) {
				continue
			}
			return nonEmpty(rule.Name, rule.ID)
		}
	}
	return ""
}

// isFlapping records a transition for (source, key) and returns true when
// transitions within the configured window reach or exceed the threshold.
func (h *Hub) isFlapping(ctx context.Context, source, key string, now time.Time) bool {
	p := h.GetPolicies(ctx)
	if !p.Flap.Enabled {
		return false
	}
	window := time.Duration(p.Flap.WindowMinutes) * time.Minute
	k := source + "\x00" + key
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.flaps == nil {
		h.flaps = map[string][]time.Time{}
	}
	cutoff := now.Add(-window)
	prev := h.flaps[k]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	h.flaps[k] = kept
	return len(kept) >= p.Flap.Threshold
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
