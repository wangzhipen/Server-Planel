// Package alerthub is the one path every alert takes before it reaches a
// person: host metric rules, probes, security events, Kubernetes, cron jobs,
// offsite backups and certificates all report a Signal here. The hub records
// it in one alert list, applies silences and maintenance windows, merges
// repeats of the same alert, holds back alerts from hosts that are offline
// (the offline alert says it all), turns a burst into one digest, and only
// then notifies the channels and starts the AI analysis.
package alerthub

import (
	"errors"
	"time"
)

var (
	ErrInvalid  = errors.New("invalid alert request")
	ErrNotFound = errors.New("alert not found")
)

// Levels, most severe first.
const (
	Critical = "critical"
	Warning  = "warning"
	Info     = "info"
)

// States of an alert in the list.
const (
	Firing   = "firing"
	Resolved = "resolved"
	Notice   = "info" // one-off notices, never "resolved"
)

// Signal is what a source reports.
type Signal struct {
	Source string // monitor | probe | security | k8s | cron | backup | site
	// Key identifies the alert within its source: the same key fires,
	// repeats and resolves one entry.
	Key      string
	Level    string
	Title    string
	Text     string
	HostID   string
	Resolved bool
	// Kind is the notification event kind (channel subscription); empty
	// picks alert.firing / alert.resolved.
	Kind string
	// Channels names the channels to use instead of the subscriptions.
	Channels []string
	// Done hears each delivery's outcome (probes record them).
	Done func(channel, name string, err error)
	// HostDown marks the alert that says a host is unreachable: it is never
	// held back by the host-offline rule itself.
	HostDown bool
	// NoAI skips the automatic AI analysis.
	NoAI bool
	// Repeat lets a still-firing alert notify again once the group window
	// has passed (sources that pace their own repeats, such as probes).
	// Otherwise a firing alert notifies once until it resolves or gets
	// worse; reminders are the host rules' job.
	Repeat bool
}

// Event is one alert in the list.
type Event struct {
	ID         string     `json:"id"`
	Source     string     `json:"source"`
	Key        string     `json:"key"`
	Level      string     `json:"level"`
	Title      string     `json:"title"`
	Text       string     `json:"text"`
	HostID     string     `json:"hostId,omitempty"`
	State      string     `json:"state"`
	Count      int        `json:"count"`
	FirstAt    time.Time  `json:"firstAt"`
	LastAt     time.Time  `json:"lastAt"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	NotifiedAt *time.Time `json:"notifiedAt,omitempty"`
	// Silenced names the silence that kept it quiet.
	Silenced string `json:"silenced,omitempty"`
	// Suppressed says why it was held back ("host_offline", "storm").
	Suppressed string     `json:"suppressed,omitempty"`
	AckBy      string     `json:"ackBy,omitempty"`
	AckAt      *time.Time `json:"ackAt,omitempty"`
}

// Window is a recurring period in the panel server's local time.
type Window struct {
	Days  []int  `json:"days,omitempty"` // 0 = Sunday … 6 = Saturday; empty = every day
	Start string `json:"start"`          // "HH:MM"
	End   string `json:"end"`            // "HH:MM"; at or before Start = ends the next day
}

// Silence keeps matching alerts quiet: once for a period (StartsAt-EndsAt)
// or every time a maintenance window is open. Silenced alerts are still
// recorded, just not sent or analysed.
type Silence struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Sources  []string   `json:"sources,omitempty"`
	HostIDs  []string   `json:"hostIds,omitempty"`
	Match    string     `json:"match,omitempty"` // text in the title or key
	StartsAt *time.Time `json:"startsAt,omitempty"`
	EndsAt   *time.Time `json:"endsAt,omitempty"`
	Windows  []Window   `json:"windows,omitempty"`
	Enabled  bool       `json:"enabled"`
	// Active is computed for the list.
	Active    bool      `json:"active"`
	CreatedBy string    `json:"createdBy,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Filter narrows the alert list.
type Filter struct {
	Source string
	State  string
	Level  string
	HostID string
	Query  string
	Limit  int
	Offset int
}

// Summary is the header of the alert center and the dashboard tile.
type Summary struct {
	Firing         int            `json:"firing"`
	Critical       int            `json:"critical"`
	Warning        int            `json:"warning"`
	Unacknowledged int            `json:"unacknowledged"`
	Silenced       int            `json:"silenced"`
	ActiveSilences int            `json:"activeSilences"`
	BySource       map[string]int `json:"bySource"`
}
