// Package auditexport sends audit records and operational log lines to the
// systems an organisation already watches (log audit design LA5): a syslog
// server (RFC 5424 over TCP, optionally TLS) and a JSON webhook signed with
// HMAC. Audit records are read from where they are kept with a cursor per
// destination, so nothing is lost while a destination is down; operational
// lines are buffered on disk (up to 200 MB per destination) and retried.
package auditexport

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auditseal"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
)

// Event is the unified event model (design section 2) as it is sent.
type Event struct {
	ID         string            `json:"id"`
	Seq        int64             `json:"seq,omitempty"`
	Time       time.Time         `json:"time"`
	ReceivedAt time.Time         `json:"receivedAt,omitempty"`
	HostID     string            `json:"hostId,omitempty"`
	Host       string            `json:"host,omitempty"`
	Source     string            `json:"source"`
	Class      string            `json:"class"` // audit | ops
	Kind       string            `json:"kind,omitempty"`
	Severity   string            `json:"severity"`
	Actor      string            `json:"actor,omitempty"`
	Origin     string            `json:"origin,omitempty"`
	Target     string            `json:"target,omitempty"`
	Outcome    string            `json:"outcome,omitempty"`
	TraceID    string            `json:"traceId,omitempty"`
	Message    string            `json:"message,omitempty"`
	Fields     map[string]string `json:"fields,omitempty"`
}

// Destinations.
const (
	Syslog  = "syslog"
	Webhook = "webhook"
)

// SyslogSettings send to a syslog server.
type SyslogSettings struct {
	Enabled bool   `json:"enabled"`
	Address string `json:"address"` // host:port
	TLS     bool   `json:"tls"`
	// CA is a PEM certificate to trust instead of the system's.
	CA         string `json:"ca,omitempty"`
	SkipVerify bool   `json:"skipVerify"`
	AuditOnly  bool   `json:"auditOnly"`
}

// WebhookSettings POST batches of events.
type WebhookSettings struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	// Secret signs each request; it is write-only (HasSecret says it is set).
	Secret    string `json:"secret,omitempty"`
	HasSecret bool   `json:"hasSecret"`
	AuditOnly bool   `json:"auditOnly"`
}

// Settings are the export and archive settings (设置 → 日志收集 → 外发).
type Settings struct {
	Syslog  SyslogSettings  `json:"syslog"`
	Webhook WebhookSettings `json:"webhook"`
	// PushEvents copies each day's full audit events offsite with its seal.
	PushEvents bool                      `json:"pushEvents"`
	Archive    auditseal.ArchiveSettings `json:"archive"`
}

// Status is how a destination is doing.
type Status struct {
	Enabled     bool       `json:"enabled"`
	Sent        int64      `json:"sent"`
	LastSentAt  *time.Time `json:"lastSentAt,omitempty"`
	LastError   string     `json:"lastError,omitempty"`
	LastErrorAt *time.Time `json:"lastErrorAt,omitempty"`
	// Buffered is what waits on disk (operational lines); Dropped the
	// lines lost to the buffer limit.
	Buffered int64 `json:"buffered"`
	Dropped  int64 `json:"dropped"`
}

type cursor struct {
	PanelSeq int64     `json:"panelSeq"`
	HostAt   time.Time `json:"hostAt"`
	HostID   string    `json:"hostId"`
}

var (
	ErrInvalid     = errors.New("export settings are invalid")
	ErrUnavailable = errors.New("export is unavailable")
)

// Exporter runs the destinations.
type Exporter struct {
	DB     *sql.DB
	Sealer interface {
		EncryptSecret(string) (string, error)
		DecryptSecret(string) (string, error)
	}
	// Panel reads panel audit events after a chain position; PanelHead is
	// where the chain is now (a destination turned on starts there).
	Panel     func(ctx context.Context, after int64, limit int) ([]audit.SeqEvent, error)
	PanelHead func(ctx context.Context) (int64, error)
	// Hosts reads host audit events received after a moment.
	Hosts    func(ctx context.Context, after time.Time, afterID string, limit int) ([]logaudit.Event, error)
	HostName func(hostID string) string
	SpoolDir string
	Now      func() time.Time
	Client   *http.Client

	mu       sync.Mutex
	ready    bool
	settings *Settings
	sealed   string
	status   map[string]*Status
	spools   map[string]*spool
	backoff  map[string]time.Time
	failures map[string]int
	wake     chan struct{}
}

var schema = []string{
	`CREATE TABLE IF NOT EXISTS audit_export_state (id TEXT PRIMARY KEY, value TEXT NOT NULL)`,
}

func (e *Exporter) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

func (e *Exporter) ensureLocked(ctx context.Context) error {
	if e.ready {
		return nil
	}
	if e.DB == nil {
		return ErrUnavailable
	}
	for _, statement := range schema {
		if _, err := e.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	e.status = map[string]*Status{Syslog: {}, Webhook: {}}
	e.spools = map[string]*spool{}
	e.backoff = map[string]time.Time{}
	e.failures = map[string]int{}
	if e.SpoolDir != "" {
		e.spools[Syslog] = newSpool(filepath.Join(e.SpoolDir, Syslog))
		e.spools[Webhook] = newSpool(filepath.Join(e.SpoolDir, Webhook))
	}
	if e.wake == nil {
		e.wake = make(chan struct{}, 1)
	}
	e.ready = true
	return nil
}

func (e *Exporter) load(ctx context.Context, id string, into any) (bool, error) {
	var raw string
	err := e.DB.QueryRowContext(ctx, `SELECT value FROM audit_export_state WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), into)
}

func (e *Exporter) save(ctx context.Context, id string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	result, err := e.DB.ExecContext(ctx, `UPDATE audit_export_state SET value = ? WHERE id = ?`, string(raw), id)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		_, err = e.DB.ExecContext(ctx, `INSERT INTO audit_export_state (id, value) VALUES (?, ?)`, id, string(raw))
	}
	return err
}

type storedSettings struct {
	Settings
	SealedSecret string `json:"sealedSecret,omitempty"`
}

// settingsLocked reads the settings; the webhook secret stays sealed.
func (e *Exporter) settingsLocked(ctx context.Context) (Settings, string, error) {
	if err := e.ensureLocked(ctx); err != nil {
		return Settings{}, "", err
	}
	if e.settings != nil {
		return *e.settings, e.sealed, nil
	}
	var stored storedSettings
	if _, err := e.load(ctx, "settings", &stored); err != nil {
		return Settings{}, "", err
	}
	stored.Settings.Webhook.Secret = ""
	stored.Settings.Webhook.HasSecret = stored.SealedSecret != ""
	if stored.Settings.Archive.ImportDays <= 0 {
		stored.Settings.Archive.ImportDays = auditseal.DefaultImportDays
	}
	value := stored.Settings
	e.settings, e.sealed = &value, stored.SealedSecret
	return value, stored.SealedSecret, nil
}

// Settings returns the settings (the webhook secret is never returned).
func (e *Exporter) Settings(ctx context.Context) (Settings, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	value, _, err := e.settingsLocked(ctx)
	return value, err
}

func validate(value *Settings) error {
	value.Syslog.Address = strings.TrimSpace(value.Syslog.Address)
	value.Webhook.URL = strings.TrimSpace(value.Webhook.URL)
	if value.Syslog.Enabled || value.Syslog.Address != "" {
		host, port, err := net.SplitHostPort(value.Syslog.Address)
		if err != nil || host == "" {
			return fmt.Errorf("%w: the syslog server must look like siem.example.com:6514", ErrInvalid)
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("%w: the syslog port is not valid", ErrInvalid)
		}
	}
	if value.Syslog.CA = strings.TrimSpace(value.Syslog.CA); value.Syslog.CA != "" {
		if !x509.NewCertPool().AppendCertsFromPEM([]byte(value.Syslog.CA)) {
			return fmt.Errorf("%w: the CA certificate is not PEM", ErrInvalid)
		}
	}
	if value.Webhook.Enabled || value.Webhook.URL != "" {
		parsed, err := url.Parse(value.Webhook.URL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			return fmt.Errorf("%w: the webhook address must start with https://", ErrInvalid)
		}
	}
	if value.Archive.ImportDays < 0 || value.Archive.ImportDays > 90 {
		return fmt.Errorf("%w: imported logs stay 1–90 days", ErrInvalid)
	}
	if value.Archive.Enabled && strings.TrimSpace(value.Archive.TargetID) == "" {
		return fmt.Errorf("%w: choose the offsite target to archive to", ErrInvalid)
	}
	return nil
}

// SaveSettings validates and keeps new settings. An empty webhook secret
// keeps the stored one. A destination turned on starts at the newest
// records, not the whole history.
func (e *Exporter) SaveSettings(ctx context.Context, value Settings) (Settings, error) {
	if err := validate(&value); err != nil {
		return Settings{}, err
	}
	e.mu.Lock()
	previous, sealed, err := e.settingsLocked(ctx)
	if err != nil {
		e.mu.Unlock()
		return Settings{}, err
	}
	if secret := strings.TrimSpace(value.Webhook.Secret); secret != "" {
		if e.Sealer == nil {
			e.mu.Unlock()
			return Settings{}, fmt.Errorf("%w: secrets cannot be stored without the panel key", ErrUnavailable)
		}
		if sealed, err = e.Sealer.EncryptSecret(secret); err != nil {
			e.mu.Unlock()
			return Settings{}, err
		}
	}
	if value.Webhook.Enabled && sealed == "" {
		e.mu.Unlock()
		return Settings{}, fmt.Errorf("%w: the webhook needs a signing secret", ErrInvalid)
	}
	value.Webhook.Secret = ""
	value.Webhook.HasSecret = sealed != ""
	if value.Archive.ImportDays == 0 {
		value.Archive.ImportDays = auditseal.DefaultImportDays
	}
	if err = e.save(ctx, "settings", storedSettings{Settings: value, SealedSecret: sealed}); err != nil {
		e.mu.Unlock()
		return Settings{}, err
	}
	e.settings, e.sealed = &value, sealed
	turnedOn := map[string]bool{Syslog: value.Syslog.Enabled && !previous.Syslog.Enabled, Webhook: value.Webhook.Enabled && !previous.Webhook.Enabled}
	turnedOff := map[string]bool{Syslog: !value.Syslog.Enabled, Webhook: !value.Webhook.Enabled}
	e.mu.Unlock()
	for name, on := range turnedOn {
		if on {
			if err := e.startCursor(ctx, name); err != nil {
				return value, err
			}
		}
	}
	for name, off := range turnedOff {
		if off {
			if sp := e.spool(name); sp != nil {
				_ = sp.Clear()
			}
		}
	}
	e.Wake()
	return value, nil
}

func (e *Exporter) startCursor(ctx context.Context, name string) error {
	start := cursor{HostAt: e.now()}
	if e.PanelHead != nil {
		seq, err := e.PanelHead(ctx)
		if err != nil {
			return err
		}
		start.PanelSeq = seq
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.save(ctx, "cursor:"+name, start)
}

func (e *Exporter) spool(name string) *spool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.spools == nil {
		return nil
	}
	return e.spools[name]
}

// Statuses reports every destination.
func (e *Exporter) Statuses(ctx context.Context) map[string]Status {
	e.mu.Lock()
	settings, _, err := e.settingsLocked(ctx)
	out := map[string]Status{}
	if err != nil {
		e.mu.Unlock()
		return out
	}
	for name, item := range e.status {
		copy := *item
		copy.Enabled = (name == Syslog && settings.Syslog.Enabled) || (name == Webhook && settings.Webhook.Enabled)
		out[name] = copy
	}
	spools := e.spools
	e.mu.Unlock()
	for name, sp := range spools {
		item := out[name]
		item.Buffered, item.Dropped = sp.Size()
		out[name] = item
	}
	return out
}

// Wake runs a pass soon.
func (e *Exporter) Wake() {
	e.mu.Lock()
	if e.wake == nil {
		e.wake = make(chan struct{}, 1)
	}
	wake := e.wake
	e.mu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

// Shipped buffers operational lines for the destinations that want them.
func (e *Exporter) Shipped(hostID string, lines []oplog.ShippedLine) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	e.mu.Lock()
	settings, _, err := e.settingsLocked(ctx)
	e.mu.Unlock()
	if err != nil {
		return
	}
	wanted := []string{}
	if settings.Syslog.Enabled && !settings.Syslog.AuditOnly {
		wanted = append(wanted, Syslog)
	}
	if settings.Webhook.Enabled && !settings.Webhook.AuditOnly {
		wanted = append(wanted, Webhook)
	}
	if len(wanted) == 0 {
		return
	}
	events := make([]Event, 0, len(lines))
	for _, line := range lines {
		events = append(events, Event{ID: hostID + ":" + line.Source + ":" + strconv.FormatInt(line.Seq, 10), Seq: line.Seq, Time: line.At, HostID: hostID, Host: e.hostName(hostID), Source: line.Source, Class: "ops", Severity: opsSeverity(line.Level), Message: line.Message})
	}
	for _, name := range wanted {
		if sp := e.spool(name); sp != nil {
			if err := sp.Append(events); err != nil {
				log.Printf("audit export buffer (%s): %v", name, err)
			}
		}
	}
	e.Wake()
}

func opsSeverity(level string) string {
	switch level {
	case oplog.LevelError:
		return "error"
	case oplog.LevelWarning:
		return "warning"
	case oplog.LevelDebug:
		return "debug"
	}
	return "info"
}

func (e *Exporter) hostName(hostID string) string {
	if e.HostName != nil && hostID != "" {
		return e.HostName(hostID)
	}
	return ""
}

// FromPanel is a panel audit event in the unified model.
func FromPanel(item audit.SeqEvent) Event {
	severity := "info"
	if item.Outcome == "failed" {
		severity = "warning"
	}
	if audit.IsSensitive(item.Action) {
		severity = "notice"
	}
	return Event{ID: item.ID, Seq: item.Seq, Time: item.CreatedAt, ReceivedAt: item.CreatedAt, HostID: item.HostID, Source: "panel", Class: "audit", Kind: item.Action, Severity: severity,
		Actor: item.Username, Target: item.Target, Outcome: item.Outcome, Message: item.Message, Fields: map[string]string{"userId": item.UserID, "role": item.Role}}
}

// FromHost is a host audit event in the unified model.
func (e *Exporter) FromHost(item logaudit.Event) Event {
	return Event{ID: item.ID, Seq: item.Seq, Time: item.At, ReceivedAt: item.ReceivedAt, HostID: item.HostID, Host: e.hostName(item.HostID), Source: item.Source, Class: "audit", Kind: item.Kind, Severity: item.Severity,
		Actor: item.Actor, Origin: item.Origin, Target: item.Target, Outcome: item.Outcome, TraceID: item.TraceID, Message: item.Message, Fields: item.Fields}
}

// ---- sending ----

const batchSize = 200

// sender delivers one batch to a destination.
type sender func(ctx context.Context, events []Event) error

func (e *Exporter) senderFor(settings Settings, sealed, name string) (sender, error) {
	switch name {
	case Syslog:
		return func(ctx context.Context, events []Event) error { return sendSyslog(ctx, settings.Syslog, events) }, nil
	case Webhook:
		if e.Sealer == nil || sealed == "" {
			return nil, fmt.Errorf("%w: the webhook secret is not set", ErrInvalid)
		}
		secret, err := e.Sealer.DecryptSecret(sealed)
		if err != nil {
			return nil, err
		}
		client := e.Client
		if client == nil {
			client = defaultWebhookClient
		}
		return func(ctx context.Context, events []Event) error {
			return sendWebhook(ctx, client, settings.Webhook.URL, secret, events, e.now())
		}, nil
	}
	return nil, ErrInvalid
}

var defaultWebhookClient = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           netguard.Dialer(10*time.Second, true).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Test sends one test event to a destination now.
func (e *Exporter) Test(ctx context.Context, name string) error {
	e.mu.Lock()
	settings, sealed, err := e.settingsLocked(ctx)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if (name == Syslog && settings.Syslog.Address == "") || (name == Webhook && settings.Webhook.URL == "") {
		return fmt.Errorf("%w: save the destination first", ErrInvalid)
	}
	send, err := e.senderFor(settings, sealed, name)
	if err != nil {
		return err
	}
	now := e.now()
	return send(ctx, []Event{{ID: "test-" + strconv.FormatInt(now.UnixNano(), 36), Time: now, ReceivedAt: now, Source: "panel", Class: "audit", Kind: "export.test", Severity: "info", Message: "服务器面板外发测试 / Server panel export test"}})
}

func (e *Exporter) failed(name string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	item := e.status[name]
	item.LastError, item.LastErrorAt = clip(err.Error(), 300), &now
	e.failures[name]++
	wait := time.Duration(1<<min(e.failures[name], 6)) * 5 * time.Second
	if wait > 5*time.Minute {
		wait = 5 * time.Minute
	}
	e.backoff[name] = now.Add(wait)
}

func (e *Exporter) sent(name string, count int) {
	if count == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	item := e.status[name]
	item.Sent += int64(count)
	item.LastSentAt = &now
	item.LastError, item.LastErrorAt = "", nil
	e.failures[name] = 0
	delete(e.backoff, name)
}

func clip(text string, limit int) string {
	if len(text) > limit {
		return text[:limit]
	}
	return text
}

// Pass sends what is waiting to each destination that is on.
func (e *Exporter) Pass(ctx context.Context) {
	e.mu.Lock()
	settings, sealed, err := e.settingsLocked(ctx)
	e.mu.Unlock()
	if err != nil {
		return
	}
	for _, name := range []string{Syslog, Webhook} {
		on := (name == Syslog && settings.Syslog.Enabled) || (name == Webhook && settings.Webhook.Enabled)
		if !on {
			continue
		}
		e.mu.Lock()
		until := e.backoff[name]
		e.mu.Unlock()
		if e.now().Before(until) {
			continue
		}
		auditOnly := (name == Syslog && settings.Syslog.AuditOnly) || (name == Webhook && settings.Webhook.AuditOnly)
		if err := e.passOne(ctx, settings, sealed, name, auditOnly); err != nil && ctx.Err() == nil {
			e.failed(name, err)
		}
	}
}

func (e *Exporter) passOne(ctx context.Context, settings Settings, sealed, name string, auditOnly bool) error {
	send, err := e.senderFor(settings, sealed, name)
	if err != nil {
		return err
	}
	var position cursor
	e.mu.Lock()
	found, err := e.load(ctx, "cursor:"+name, &position)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if !found {
		if err := e.startCursor(ctx, name); err != nil {
			return err
		}
		e.mu.Lock()
		_, err = e.load(ctx, "cursor:"+name, &position)
		e.mu.Unlock()
		if err != nil {
			return err
		}
	}
	saveCursor := func() error {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.save(ctx, "cursor:"+name, position)
	}
	for rounds := 0; rounds < 50; rounds++ {
		progressed := false
		if e.Panel != nil {
			items, err := e.Panel(ctx, position.PanelSeq, batchSize)
			if err != nil {
				return err
			}
			if len(items) > 0 {
				events := make([]Event, 0, len(items))
				for _, item := range items {
					events = append(events, FromPanel(item))
				}
				if err := send(ctx, events); err != nil {
					return err
				}
				position.PanelSeq = items[len(items)-1].Seq
				if err := saveCursor(); err != nil {
					return err
				}
				e.sent(name, len(events))
				progressed = true
			}
		}
		if e.Hosts != nil {
			items, err := e.Hosts(ctx, position.HostAt, position.HostID, batchSize)
			if err != nil {
				return err
			}
			if len(items) > 0 {
				events := make([]Event, 0, len(items))
				for _, item := range items {
					events = append(events, e.FromHost(item))
				}
				if err := send(ctx, events); err != nil {
					return err
				}
				last := items[len(items)-1]
				position.HostAt, position.HostID = last.ReceivedAt, last.ID
				if err := saveCursor(); err != nil {
					return err
				}
				e.sent(name, len(events))
				progressed = true
			}
		}
		if !auditOnly {
			if sp := e.spool(name); sp != nil {
				events, commit := sp.Peek(batchSize)
				if len(events) > 0 {
					if err := send(ctx, events); err != nil {
						return err
					}
					e.sent(name, len(events))
					progressed = true
				}
				commit()
			}
		}
		if !progressed || ctx.Err() != nil {
			return nil
		}
	}
	return nil
}

// Run sends every few seconds, and soon after new lines arrive.
func (e *Exporter) Run(ctx context.Context) {
	e.mu.Lock()
	if err := e.ensureLocked(ctx); err != nil {
		e.mu.Unlock()
		return
	}
	wake := e.wake
	e.mu.Unlock()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-wake:
		}
		e.Pass(ctx)
	}
}

// ---- syslog ----

// syslogBOM marks the message as UTF-8 (RFC 5424 section 6.4).
const syslogBOM = string(rune(0xFEFF))

func syslogSeverity(severity string) int {
	switch severity {
	case "critical":
		return 2
	case "error":
		return 3
	case "warning":
		return 4
	case "notice":
		return 5
	case "debug":
		return 7
	}
	return 6
}

func sdEscape(text string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, `]`, `\]`).Replace(text)
}

func header(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if r <= 32 || r >= 127 {
			return '_'
		}
		return r
	}, text)
	if text == "" {
		return "-"
	}
	if len(text) > limit {
		text = text[:limit]
	}
	return text
}

// FormatSyslog renders one event as an RFC 5424 message: facility authpriv
// (10) for audit records, local0 (16) for operational lines, with the
// event's fields as structured data.
func FormatSyslog(event Event) string {
	facility := 16
	if event.Class == "audit" {
		facility = 10
	}
	host := event.Host
	if host == "" {
		host = event.HostID
	}
	if host == "" {
		host = "server-panel"
	}
	msgID := event.Kind
	if msgID == "" {
		msgID = event.Class
	}
	params := [][2]string{{"id", event.ID}, {"class", event.Class}, {"source", event.Source}, {"hostId", event.HostID}, {"actor", event.Actor}, {"origin", event.Origin}, {"target", event.Target}, {"outcome", event.Outcome}, {"traceId", event.TraceID}}
	var sd strings.Builder
	sd.WriteString("[panel@32473")
	for _, pair := range params {
		if pair[1] != "" {
			sd.WriteString(" " + pair[0] + `="` + sdEscape(pair[1]) + `"`)
		}
	}
	sd.WriteString("]")
	at := event.Time
	if at.IsZero() {
		at = time.Now()
	}
	return "<" + strconv.Itoa(facility*8+syslogSeverity(event.Severity)) + ">1 " + at.UTC().Format("2006-01-02T15:04:05.000000Z") + " " + header(host, 255) + " server-panel - " + header(msgID, 32) + " " + sd.String() + " " + syslogBOM + event.Message
}

func sendSyslog(ctx context.Context, settings SyslogSettings, events []Event) error {
	dialer := netguard.Dialer(10*time.Second, true)
	var conn net.Conn
	var err error
	if settings.TLS {
		host, _, _ := net.SplitHostPort(settings.Address)
		config := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: settings.SkipVerify}
		if settings.CA != "" {
			pool := x509.NewCertPool()
			pool.AppendCertsFromPEM([]byte(settings.CA))
			config.RootCAs = pool
		}
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: config}).DialContext(ctx, "tcp", settings.Address)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", settings.Address)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	var buffer bytes.Buffer
	for _, event := range events {
		message := FormatSyslog(event)
		// Octet counting (RFC 6587), which keeps multi-line messages whole.
		buffer.WriteString(strconv.Itoa(len(message)) + " " + message)
	}
	_, err = conn.Write(buffer.Bytes())
	return err
}

// ---- webhook ----

// SignatureHeader carries "sha256=<hex HMAC of timestamp.body>".
const SignatureHeader = "X-Panel-Signature"

// TimestampHeader is the Unix time the signature covers.
const TimestampHeader = "X-Panel-Timestamp"

// WebhookSignature signs a webhook body the way receivers check it.
func WebhookSignature(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func sendWebhook(ctx context.Context, client *http.Client, target, secret string, events []Event, now time.Time) error {
	body, err := json.Marshal(map[string]any{"format": "server-panel-events/1", "sentAt": now, "events": events})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	timestamp := strconv.FormatInt(now.Unix(), 10)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "server-panel-audit-export/1")
	request.Header.Set(TimestampHeader, timestamp)
	request.Header.Set(SignatureHeader, WebhookSignature(secret, timestamp, body))
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("the webhook answered %s", response.Status)
	}
	return nil
}
