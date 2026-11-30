// Package security is the panel's Security Center: one place for security
// events raised by the panel itself (logins) and by checks on managed hosts,
// with a whitelist that suppresses known-good sources.
package security

import (
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("security record not found")
	ErrInvalid  = errors.New("security request is invalid")
)

type Severity string

const (
	Critical Severity = "critical"
	High     Severity = "high"
	Medium   Severity = "medium"
	Low      Severity = "low"
	Info     Severity = "info"
)

func (s Severity) rank() int {
	switch s {
	case Critical:
		return 4
	case High:
		return 3
	case Medium:
		return 2
	case Low:
		return 1
	}
	return 0
}

func validSeverity(s Severity) bool { return s.rank() > 0 || s == Info }

type Status string

const (
	Open     Status = "open"
	Resolved Status = "resolved"
	Ignored  Status = "ignored"
)

// Categories group events on the page.
const (
	CategoryLogin         = "login"    // panel and host logins
	CategoryBaseline      = "baseline" // configuration hardening
	CategoryExposure      = "exposure" // services reachable from the network
	CategoryIntrusion     = "intrusion"
	CategoryMalware       = "malware"
	CategoryVulnerability = "vulnerability"
	CategorySystem        = "system"
)

// Event is one security finding. Repeated observations of the same thing
// (same Fingerprint while still open) update one event instead of adding rows.
type Event struct {
	ID          string            `json:"id"`
	Fingerprint string            `json:"fingerprint"`
	Category    string            `json:"category"`
	Rule        string            `json:"rule"`
	Severity    Severity          `json:"severity"`
	Title       string            `json:"title"`
	Detail      string            `json:"detail"`
	HostID      string            `json:"hostId"`
	SourceIP    string            `json:"sourceIp"`
	UserAgent   string            `json:"userAgent"`
	DeviceID    string            `json:"deviceId"`
	Username    string            `json:"username"`
	Evidence    map[string]string `json:"evidence,omitempty"`
	Count       int               `json:"count"`
	Status      Status            `json:"status"`
	FirstSeen   time.Time         `json:"firstSeen"`
	LastSeen    time.Time         `json:"lastSeen"`
	ResolvedAt  *time.Time        `json:"resolvedAt,omitempty"`
	ResolvedBy  string            `json:"resolvedBy,omitempty"`
	Note        string            `json:"note,omitempty"`
	// Tier is filled when open events are listed (tier.go).
	Tier string `json:"tier,omitempty"`
}

type Filter struct {
	HostID   string
	Category string
	Severity string
	Status   string
	Query    string
	Limit    int
	Offset   int
}

// Whitelist kinds.
const (
	WhitelistIP      = "ip"      // a single address or a CIDR range
	WhitelistDevice  = "device"  // a browser fingerprint
	WhitelistRule    = "rule"    // a rule id, optionally per host
	WhitelistPath    = "path"    // a file or directory prefix
	WhitelistHash    = "hash"    // a file SHA-256
	WhitelistProcess = "process" // a process name
	WhitelistUser    = "user"    // an account name
)

type WhitelistEntry struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Value     string    `json:"value"`
	HostID    string    `json:"hostId"`
	Note      string    `json:"note"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// KnownDevice remembers which browsers and addresses an account used, so a
// login from a new one can be flagged.
type KnownDevice struct {
	UserID    string
	DeviceID  string
	IP        string
	UserAgent string
	FirstSeen time.Time
	LastSeen  time.Time
}

// LoginObservation is what the login handler reports for every attempt.
type LoginObservation struct {
	Username  string
	UserID    string
	IP        string
	UserAgent string
	DeviceID  string
	Success   bool
	Reason    string // failed | locked | denied | mfa
	At        time.Time
}
