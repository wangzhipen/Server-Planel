// Package changetrack is change tracking (design C): who made each change
// found on a host (the panel, the system itself, or someone outside the
// panel), which outside changes need someone to say whose they were, the
// rules that stop asking, and a host's state at any time in the history.
package changetrack

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/google/uuid"
)

// Sources.
const (
	SourcePanel   = "panel"
	SourceSystem  = "system"
	SourceOutside = "outside"
)

// Actor kinds.
const (
	ActorPerson = "person"
	ActorAI     = "ai"
	ActorPolicy = "policy"
)

// Answers to "whose change was this".
const (
	AckMine    = "mine"
	AckNotMine = "not_mine"
	AckIgnored = "ignored"
)

// Window is how far around a fingerprint a panel operation may be and still
// explain a change: the fingerprint is read every ten minutes, plus a minute
// either side.
const (
	WindowBefore = 11 * time.Minute
	WindowAfter  = time.Minute
)

// operationPaths: which panel API areas can make a change of each category.
var operationPaths = map[string][]string{
	"config":    {"/files", "/websites", "/sites", "/config", "/compose", "/projects", "/apps", "/database", "/nginx", "/ssh", "/software"},
	"unit":      {"/services", "/software", "/apps", "/compose", "/docker", "/projects", "/websites", "/database"},
	"listen":    {"/services", "/software", "/apps", "/compose", "/docker", "/projects", "/websites", "/database"},
	"firewall":  {"/firewall", "/security", "/ports", "/network"},
	"container": {"/docker", "/compose", "/apps", "/projects"},
	"account":   {"/users", "/ssh", "/accounts", "/keys"},
	"cron":      {"/cron", "/backups"},
	"software":  {"/software", "/packages", "/apps", "/updates"},
	"package":   {"/software", "/packages", "/updates"},
	"network":   {"/network", "/firewall"},
	"disk":      {"/storage", "/disks"},
	"docker":    {"/docker", "/software"},
	"system":    {"/system", "/updates", "/software"},
}

// anyChange: audited operations that can change anything on the host.
var anyChange = []string{"ai.host_exec", "ai.config_edit", "ai.config_restore", "ai.file_", "ai.project_deploy", "ai.host_job_start", "terminal.", "runbook.", "remedy."}

// Event is an audit record seen as a possible cause.
type Event = audit.Event

// Match finds the panel operation that explains a change, if any: an
// operation on that host, in the window, that can make that kind of change.
// An operation that names the changed object (a path, a service, a
// container) wins over one that only could have made it.
func Match(change inventory.Change, events []Event, at time.Time) (Event, bool) {
	var best Event
	bestScore := 0
	for _, event := range events {
		// Only an operation that ran (or is running) explains a change.
		if event.Outcome != "" && event.Outcome != "success" && event.Outcome != "started" {
			continue
		}
		if event.CreatedAt.Before(at.Add(-WindowBefore)) || event.CreatedAt.After(at.Add(WindowAfter)) {
			continue
		}
		score := relevance(change, event)
		if score > bestScore || score == bestScore && score > 0 && event.CreatedAt.After(best.CreatedAt) {
			best, bestScore = event, score
		}
	}
	return best, bestScore > 0
}

func relevance(change inventory.Change, event Event) int {
	action := strings.ToLower(event.Action)
	text := strings.ToLower(event.Target + " " + event.Message)
	if action == "api.v8.request" && (strings.HasPrefix(event.Message, "GET ") || strings.HasPrefix(event.Message, "HEAD ")) {
		return 0
	}
	object := strings.ToLower(changeObject(change))
	names := object != "" && strings.Contains(text, object)
	for _, prefix := range anyChange {
		if strings.HasPrefix(action, prefix) {
			if names {
				return 3
			}
			// An AI command or file edit says what it touched; one that
			// does not name the object did not make the change.
			if strings.HasPrefix(action, "ai.") {
				return 0
			}
			return 1
		}
	}
	target := strings.ToLower(event.Target)
	if action != "api.v8.request" {
		target = action + " " + target
	}
	for _, area := range operationPaths[change.Category] {
		if strings.Contains(target, area) || action != "api.v8.request" && strings.Contains(action, strings.Trim(area, "/")) {
			if names {
				return 3
			}
			return 2
		}
	}
	return 0
}

// changeObject is the name an operation would mention: a file path, a
// service, a container, a user.
func changeObject(change inventory.Change) string {
	switch change.Category {
	case "unit":
		return strings.TrimSuffix(strings.TrimSuffix(change.Key, ".service"), ".timer")
	case "account":
		parts := strings.SplitN(change.Key, ":", 3)
		if len(parts) >= 2 {
			return parts[1]
		}
	case "listen":
		if index := strings.LastIndex(change.Key, ":"); index >= 0 {
			return ":" + change.Key[index+1:]
		}
	}
	return change.Key
}

// ActorOf says who an operation was by.
func ActorOf(event Event) (kind, id string) {
	switch {
	case strings.HasPrefix(event.Action, "ai.") || strings.Contains(event.Message, "via AI"):
		return ActorAI, event.UserID
	case event.Role == "agent" || event.UserID == "alert-hub" || event.UserID == "policy" || event.UserID == "system" || strings.HasPrefix(event.Action, "remedy."):
		return ActorPolicy, event.UserID
	}
	return ActorPerson, event.UserID
}

// Profiles (see autopilot.Settings.Profile).
const (
	ProfilePersonal = "personal"
	ProfileStudio   = "studio"
	ProfileBusiness = "business"
)

// Sensitive reports whether an outside change needs someone to say whose
// it was. A person's panel asks about accounts, keys, SSH and the firewall;
// a studio's or a company's also about sudo, new open ports, newly enabled
// services and scheduled jobs.
func Sensitive(change inventory.Change, profile string) bool {
	key := change.Key
	switch change.Category {
	case "account":
		if strings.HasPrefix(key, "user:") || strings.HasPrefix(key, "key:") {
			return true
		}
		return profile != ProfilePersonal && profile != "" && strings.HasPrefix(key, "sudo:")
	case "firewall":
		return true
	case "config":
		if strings.HasPrefix(key, "/etc/ssh/sshd_config") {
			return true
		}
		return profile != ProfilePersonal && profile != "" && strings.HasPrefix(key, "/etc/sudoers")
	}
	if profile == ProfilePersonal || profile == "" {
		return false
	}
	switch change.Category {
	case "listen":
		return change.Kind == "added" && !loopback(key)
	case "unit":
		return change.Kind == "added" && strings.Contains(change.After, "enabled") || change.Kind == "changed" && strings.Contains(change.After, "enabled") && !strings.Contains(change.Before, "enabled")
	case "cron":
		return true
	}
	return false
}

func loopback(key string) bool {
	return strings.Contains(key, ":127.") || strings.Contains(key, ":[00000000000000000000000001000000]") || strings.Contains(key, ":[::1]")
}

// autoUpdating: the host updates packages on its own.
func autoUpdating(items []inventory.Item) bool {
	units, _ := inventory.StateEntries(items, "unit")
	for name := range units {
		if strings.Contains(name, "unattended-upgrades") || strings.Contains(name, "dnf-automatic") || strings.Contains(name, "apt-daily-upgrade") {
			return true
		}
	}
	return false
}

// systemPaths are written by the system itself (certificate renewal).
var systemPaths = []string{"/etc/letsencrypt/", "/etc/ssl/certs/"}

// Sessions is who was logged in when the fingerprint was read.
func Sessions(items []inventory.Item) []string {
	for _, item := range items {
		if item.Category == inventory.StateCategory && item.Key == "sessions" {
			list := []string{}
			_ = json.Unmarshal([]byte(item.Value), &list)
			return list
		}
	}
	return nil
}

// Attribute decides the source of each change. events are the host's audit
// records around at; rules stop asking about matching changes.
func Attribute(changes []inventory.Change, items []inventory.Item, events []Event, rules []IgnoreRule, profile string, at time.Time) []inventory.Change {
	auto := autoUpdating(items)
	hint := strings.Join(Sessions(items), ", ")
	out := make([]inventory.Change, 0, len(changes))
	for _, change := range changes {
		if event, ok := Match(change, events, at); ok {
			change.Source = SourcePanel
			change.ActorKind, change.ActorID = ActorOf(event)
			change.AuditID = event.ID
			out = append(out, change)
			continue
		}
		system := auto && (change.Category == "software" || change.Category == "package" || change.Category == "system" && change.Key == "kernel")
		for _, prefix := range systemPaths {
			system = system || change.Category == "config" && strings.HasPrefix(change.Key, prefix)
		}
		if system {
			change.Source = SourceSystem
			out = append(out, change)
			continue
		}
		change.Source = SourceOutside
		change.Hint = hint
		change.Sensitive = Sensitive(change, profile)
		if Ignored(change, rules) {
			change.AckState = AckIgnored
		}
		out = append(out, change)
	}
	return out
}

// IgnoreRule stops asking about outside changes of a category (and a key
// pattern) on a host.
type IgnoreRule struct {
	ID        string    `json:"id"`
	HostID    string    `json:"hostId"`
	Category  string    `json:"category"`
	Pattern   string    `json:"pattern,omitempty"` // a shell-style pattern on the key; empty is any
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// Ignored reports whether a rule covers the change.
func Ignored(change inventory.Change, rules []IgnoreRule) bool {
	for _, rule := range rules {
		if rule.Category != change.Category || rule.HostID != "" && rule.HostID != change.HostID && change.HostID != "" {
			continue
		}
		if rule.Pattern == "" {
			return true
		}
		if matched, err := path.Match(rule.Pattern, change.Key); err == nil && matched {
			return true
		}
	}
	return false
}

// ErrInvalidRule: a rule needs a known category and a valid pattern.
var ErrInvalidRule = errors.New("invalid ignore rule")

// Categories that can be tracked and ignored.
var Categories = []string{"config", "listen", "unit", "firewall", "container", "account", "cron", "software", "package", "network", "disk", "system", "cpu", "memory", "docker"}

func validCategory(category string) bool {
	for _, item := range Categories {
		if item == category {
			return true
		}
	}
	return false
}

// RuleStore keeps ignore rules.
type RuleStore interface {
	Rules(ctx context.Context, hostID string) ([]IgnoreRule, error)
	AddRule(ctx context.Context, rule IgnoreRule) (IgnoreRule, error)
	DeleteRule(ctx context.Context, hostID, id string) error
}

// ErrRuleNotFound: no such rule on that host.
var ErrRuleNotFound = errors.New("ignore rule not found")

func checkRule(rule IgnoreRule) (IgnoreRule, error) {
	rule.Category, rule.Pattern = strings.TrimSpace(rule.Category), strings.TrimSpace(rule.Pattern)
	if rule.HostID == "" || !validCategory(rule.Category) || len(rule.Pattern) > 256 {
		return rule, ErrInvalidRule
	}
	if _, err := path.Match(rule.Pattern, ""); err != nil {
		return rule, ErrInvalidRule
	}
	rule.ID = uuid.NewString()
	if rule.CreatedAt.IsZero() {
		rule.CreatedAt = time.Now().UTC()
	}
	return rule, nil
}

func stamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000000Z") }

// SQLRuleStore keeps the rules in the panel database (table also in
// internal/migration/postgres_schema.sql).
type SQLRuleStore struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLRuleStore(db *sql.DB) *SQLRuleStore { return &SQLRuleStore{db: db} }

func (s *SQLRuleStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS change_ignore_rules (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, category TEXT NOT NULL, pattern TEXT NOT NULL DEFAULT '', created_by TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS change_ignore_rules_host ON change_ignore_rules(host_id)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func (s *SQLRuleStore) Rules(ctx context.Context, hostID string) ([]IgnoreRule, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, host_id, category, pattern, created_by, created_at FROM change_ignore_rules WHERE host_id=? ORDER BY created_at`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IgnoreRule{}
	for rows.Next() {
		var rule IgnoreRule
		var created string
		if err := rows.Scan(&rule.ID, &rule.HostID, &rule.Category, &rule.Pattern, &rule.CreatedBy, &created); err != nil {
			return nil, err
		}
		rule.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		out = append(out, rule)
	}
	return out, rows.Err()
}

func (s *SQLRuleStore) AddRule(ctx context.Context, rule IgnoreRule) (IgnoreRule, error) {
	rule, err := checkRule(rule)
	if err != nil {
		return rule, err
	}
	if err := s.ensure(ctx); err != nil {
		return rule, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO change_ignore_rules (id, host_id, category, pattern, created_by, created_at) VALUES (?,?,?,?,?,?)`, rule.ID, rule.HostID, rule.Category, rule.Pattern, rule.CreatedBy, stamp(rule.CreatedAt))
	return rule, err
}

func (s *SQLRuleStore) DeleteRule(ctx context.Context, hostID, id string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM change_ignore_rules WHERE host_id=? AND id=?`, hostID, id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrRuleNotFound
	}
	return nil
}

// MemoryRuleStore is for tests.
type MemoryRuleStore struct {
	mu    sync.Mutex
	rules []IgnoreRule
}

func (s *MemoryRuleStore) Rules(_ context.Context, hostID string) ([]IgnoreRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []IgnoreRule{}
	for _, rule := range s.rules {
		if rule.HostID == hostID {
			out = append(out, rule)
		}
	}
	return out, nil
}

func (s *MemoryRuleStore) AddRule(_ context.Context, rule IgnoreRule) (IgnoreRule, error) {
	rule, err := checkRule(rule)
	if err != nil {
		return rule, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules = append(s.rules, rule)
	return rule, nil
}

func (s *MemoryRuleStore) DeleteRule(_ context.Context, hostID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, rule := range s.rules {
		if rule.HostID == hostID && rule.ID == id {
			s.rules = append(s.rules[:index], s.rules[index+1:]...)
			return nil
		}
	}
	return ErrRuleNotFound
}

// Difference is one entry that differs between two times.
type Difference struct {
	Category string `json:"category"`
	Key      string `json:"key"`
	Kind     string `json:"kind"` // added, removed, changed
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
}

// StateAt is the host's compared state at a time: the current state with
// every later change undone (newest first). changes must cover at least
// the time from at until now.
func StateAt(current map[string]string, changes []inventory.Change, at time.Time) map[string]string {
	state := make(map[string]string, len(current))
	for key, value := range current {
		state[key] = value
	}
	ordered := append([]inventory.Change{}, changes...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].ChangedAt.After(ordered[j].ChangedAt) })
	for _, change := range ordered {
		if !change.ChangedAt.After(at) {
			break
		}
		identity := change.Category + "\x00" + change.Key
		switch change.Kind {
		case "added":
			delete(state, identity)
		default:
			state[identity] = change.Before
		}
	}
	return state
}

// Compare lists what differs from one state to the other, by category.
func Compare(from, to map[string]string) []Difference {
	out := []Difference{}
	for identity, value := range to {
		category, key, _ := strings.Cut(identity, "\x00")
		old, existed := from[identity]
		switch {
		case !existed:
			out = append(out, Difference{Category: category, Key: key, Kind: "added", After: value})
		case old != value:
			out = append(out, Difference{Category: category, Key: key, Kind: "changed", Before: old, After: value})
		}
	}
	for identity, value := range from {
		if _, still := to[identity]; !still {
			category, key, _ := strings.Cut(identity, "\x00")
			out = append(out, Difference{Category: category, Key: key, Kind: "removed", Before: value})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Key < out[j].Key
	})
	return out
}
