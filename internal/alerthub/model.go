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

// SourceIncident is the source of an incident: several alerts of one Group
// that fired together, notified and analysed once as one problem.
const SourceIncident = "incident"

// GroupHostDown groups hosts that go offline together (a network or
// upstream outage more often than several separate failures).
const GroupHostDown = "host_down"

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
	// Link is filled by the hub: where the alert opens in the panel.
	Link string
	// EventID is filled by the hub: the event the signal was recorded as.
	EventID string `json:"-"`
	// Group is a correlation class (GroupHostDown): a new alert of a group
	// waits a moment (Hub.GroupHold) for others of its group, and two or
	// more that fire together become one incident.
	Group string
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
	// IncidentID is the incident this alert is part of; the incident is
	// notified, acknowledged and resolved for it.
	IncidentID string `json:"incidentId,omitempty"`
	// Members is filled on an incident read for the list: its alerts.
	Members []Event `json:"members,omitempty"`
	// Remediation is the fix run for this alert from the alert center.
	Remediation *Remediation `json:"remediation,omitempty"`
	// EscalatedAt is when it went to the escalation channels for being
	// left unacknowledged.
	EscalatedAt *time.Time `json:"escalatedAt,omitempty"`
	// EscalationLevel is how many escalation levels it has gone through.
	EscalationLevel int `json:"escalationLevel,omitempty"`
}

// Remediation is a runbook run against an alert and what came of it.
type Remediation struct {
	TaskID      string `json:"taskId"`
	RunbookID   string `json:"runbookId"`
	RunbookName string `json:"runbookName"`
	HostID      string `json:"hostId"`
	By          string `json:"by"`
	// Status: dryrun or skipped (automatic fixes that did not run), running (the runbook), verifying (waiting for the alert to
	// clear), verified (it cleared), unresolved (it did not), failed or
	// cancelled (the runbook did not finish; its steps were rolled back).
	Status    string     `json:"status"`
	StartedAt time.Time  `json:"startedAt"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	// Learned: the fix went into the knowledge base.
	Learned bool `json:"learned,omitempty"`
	// Auto: the panel ran it by itself (autonomy settings).
	Auto bool `json:"auto,omitempty"`
	// Note says what a dry run would have done ("dryrun") or why the panel
	// did not fix it by itself ("skipped").
	Note string `json:"note,omitempty"`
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
	// Kind marks a silence the panel manages: "maintenance" (a host put
	// into maintenance) or "change" (an operation that restarts things on
	// the host, such as an Agent upgrade). Empty: one a person made.
	Kind string `json:"kind,omitempty"`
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
	// IncidentID lists one incident's alerts; TopLevel leaves out alerts
	// that are part of an incident (the incident stands for them).
	IncidentID string
	TopLevel   bool
	Limit      int
	Offset     int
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
