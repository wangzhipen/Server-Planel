package logaudit

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/google/uuid"
)

// MinRetentionDays is the shortest retention for audit-class events: the
// 等保 2.0 requirement of at least six months.
const MinRetentionDays = 180

// clockTolerance is how far an event's own time may be from when it arrived
// before it is marked as having a suspect clock. Buffered events that arrive
// late after an outage are expected; the mark only says "ordered by arrival".
const clockTolerance = 5 * time.Minute

const (
	maxBatchEvents = 1000
	maxText        = 1000
	maxShort       = 200
	maxFields      = 16
	maxFieldKey    = 40
	maxFieldValue  = 300
	maxEpoch       = 64
)

var ErrInvalid = errors.New("log batch is invalid")

// Service accepts Agent batches and answers the API.
type Service struct {
	Store *SQLStore
	Now   func() time.Time
	// RetentionDays is the configured retention; values under
	// MinRetentionDays are raised to it.
	RetentionDays func() int
	// Stored is told about events after they are saved, with who each
	// attributable one was by (detection rules, LA4).
	Stored func(ctx context.Context, hostID string, events []Event, attributions map[string]Attribution)
	// LedgerKey is the key a host's Agent signs its command ledger with
	// (cmdledger.Key of its credential); nil when unknown, and the ledger
	// chain is then not checked.
	LedgerKey func(ctx context.Context, hostID string) []byte
	// Sessions lists recorded panel terminal sessions on a host that
	// overlap a time range (for attribution).
	Sessions func(ctx context.Context, hostID string, from, to time.Time) []TerminalSession
	// HoldFrom is the earliest moment a legal hold covers on a host (zero
	// for none); retention keeps everything from then on (LA5).
	HoldFrom func(hostID string) time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Retention is the effective retention in days.
func (s *Service) Retention() int {
	days := MinRetentionDays
	if s.RetentionDays != nil {
		if configured := s.RetentionDays(); configured > days {
			days = configured
		}
	}
	return days
}

// severityFor is the panel's severity for an event; an Agent's own value is
// not trusted.
func severityFor(kind, outcome string, fields map[string]string) string {
	if K8sKind(kind) {
		return k8sSeverity(kind, outcome, fields)
	}
	switch kind {
	case KindLogCleared:
		return SeverityCritical
	case KindBulkDelete, KindDBDrop, KindDBBulkDelete:
		return SeverityWarning
	case KindLoginFailure, KindClockJump, KindAccountCreated, KindAccountDeleted, KindServiceInstalled, KindContainerExec, KindVolumeRemoved:
		return SeverityWarning
	case KindPrivilege, KindAccountChanged, KindGroupChanged, KindTaskCreated, KindAgentStop:
		if outcome == "failure" {
			return SeverityWarning
		}
		return SeverityNotice
	case KindLoginSuccess:
		if fields["root"] == "true" {
			return SeverityNotice
		}
	}
	if outcome == "failure" {
		return SeverityWarning
	}
	return SeverityInfo
}

// k8sSeverity: changes made outside the panel rank one step higher than the
// same change through it; RBAC, Secret reads and exec are the sensitive ones.
func k8sSeverity(kind, outcome string, fields map[string]string) string {
	outside := fields["via"] == "outside"
	if outcome == "failure" {
		if kind == KindK8sSecretRead || kind == KindK8sRBAC || kind == KindK8sExec {
			return SeverityWarning
		}
		return SeverityNotice
	}
	switch kind {
	case KindK8sRBAC, KindK8sSecretRead, KindK8sExec:
		if outside {
			return SeverityWarning
		}
		return SeverityNotice
	case KindK8sDelete:
		if outside {
			return SeverityWarning
		}
		return SeverityNotice
	}
	if outside {
		return SeverityNotice
	}
	return SeverityInfo
}

func clip(value string, limit int) string {
	value = strings.ToValidUTF8(strings.TrimSpace(value), "")
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "…"
}

// clean redacts and bounds what an Agent sent. The Agent already redacted;
// this is the panel's own pass, so a stale Agent can't store a secret.
func clean(in protocol.LogEvent) (Event, bool) {
	kind := strings.TrimSpace(in.Kind)
	if !agentKinds[kind] {
		return Event{}, false
	}
	outcome := strings.ToLower(strings.TrimSpace(in.Outcome))
	if outcome != "success" && outcome != "failure" {
		outcome = ""
	}
	fields := map[string]string{}
	keys := make([]string, 0, len(in.Fields))
	for key := range in.Fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if len(fields) == maxFields {
			break
		}
		name := clip(key, maxFieldKey)
		if name == "" {
			continue
		}
		value := in.Fields[key]
		if audit.SensitiveKey(name) && name != "auth" && name != "method" {
			value = audit.Placeholder
		}
		fields[name] = clip(audit.Redact(value), maxFieldValue)
	}
	event := Event{
		Source:  in.Source,
		Seq:     in.Seq,
		Kind:    kind,
		Actor:   clip(audit.Redact(in.Actor), maxShort),
		Origin:  clip(in.Origin, maxShort),
		Target:  clip(audit.Redact(in.Target), maxShort),
		Outcome: outcome,
		Message: clip(audit.Redact(in.Message), maxText),
		Fields:  fields,
	}
	event.Severity = severityFor(kind, outcome, fields)
	return event, true
}

// Ingest stores one Agent batch for a host and returns, per source, the
// highest sequence now stored (the Agent drops its buffer up to it).
func (s *Service) Ingest(ctx context.Context, hostID string, states []protocol.LogSourceState, incoming []protocol.LogEvent) (map[string]int64, error) {
	if s == nil || s.Store == nil {
		return nil, errors.New("log audit is unavailable")
	}
	if hostID == "" || len(incoming) > maxBatchEvents || len(states) > 32 {
		return nil, ErrInvalid
	}
	now := s.now()
	existing, err := s.Store.Sources(ctx, hostID)
	if err != nil {
		return nil, err
	}
	known := map[string]Source{}
	for _, item := range existing {
		known[item.Source] = item
	}
	batch := Batch{HostID: hostID}
	raws := []rawLedger{}
	links := []cmdledger.Entry{}
	note := func(source, kind, severity, message string, fields map[string]string) {
		batch.Events = append(batch.Events, Event{ID: uuid.NewString(), Source: source, Kind: kind, Severity: severity, Message: message, Fields: fields, At: now, ReceivedAt: now})
	}
	current := map[string]*Source{}
	for _, state := range states {
		name := strings.TrimSpace(state.Source)
		epoch := strings.TrimSpace(state.Epoch)
		if !agentSources[name] || epoch == "" || len(epoch) > maxEpoch || current[name] != nil {
			return nil, ErrInvalid
		}
		item, ok := known[name]
		if !ok {
			item = Source{HostID: hostID, Source: name}
		}
		if item.Epoch != epoch {
			if item.Epoch != "" && item.LastSeq > 0 {
				note(name, KindSourceReset, SeverityNotice, "Agent 的日志序号重新开始（重装或状态文件丢失），之前收到的记录不受影响。 The Agent's log sequence started over (reinstalled or state file lost); records received before are unaffected.", map[string]string{"previousSeq": itoa(item.LastSeq)})
			}
			item.Epoch, item.LastSeq = epoch, 0
		}
		item.Mode = clip(state.Mode, 40)
		item.BufferBytes = max(state.BufferBytes, 0)
		item.Dropped = max(state.Dropped, 0)
		item.Error = clip(audit.Redact(state.Error), maxShort)
		item.ReceivedAt = now
		current[name] = &item
	}
	sort.SliceStable(incoming, func(i, j int) bool {
		if incoming[i].Source != incoming[j].Source {
			return incoming[i].Source < incoming[j].Source
		}
		return incoming[i].Seq < incoming[j].Seq
	})
	for _, raw := range incoming {
		source := current[raw.Source]
		if source == nil {
			// Events must come with their source's state.
			return nil, ErrInvalid
		}
		if raw.Seq <= source.LastSeq {
			continue // already stored: a retry
		}
		if missing := raw.Seq - source.LastSeq - 1; missing > 0 {
			source.Gaps += missing
			note(raw.Source, KindLogGap, SeverityWarning, "缺少 "+itoa(missing)+" 条记录（序号 "+itoa(source.LastSeq+1)+"–"+itoa(raw.Seq-1)+"）。 "+itoa(missing)+" records are missing (sequence "+itoa(source.LastSeq+1)+"–"+itoa(raw.Seq-1)+").", map[string]string{"from": itoa(source.LastSeq + 1), "to": itoa(raw.Seq - 1), "count": itoa(missing)})
		}
		source.LastSeq = raw.Seq
		event, ok := clean(raw)
		if !ok {
			continue // unknown kind: counted as received, not stored
		}
		if event.Kind == KindAgentCommand {
			entry := cmdledger.FromFields(raw.Fields, raw.Message)
			raws = append(raws, rawLedger{seq: raw.Seq, entry: entry})
			event.TraceID = clip(entry.TraceID, 80)
			if s.routineEntry(ctx, hostID, entry) {
				// Checked in reconcile like any entry; summarised hourly.
				links = append(links, entry)
				continue
			}
		}
		event.ID, event.ReceivedAt = uuid.NewString(), now
		at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw.Time))
		if err != nil || at.IsZero() {
			at, event.ClockSuspect = now, true
		}
		event.At = at.UTC()
		if now.Sub(event.At) < -clockTolerance {
			// From the future: the host clock is ahead. Late events (buffered
			// during an outage) are expected and not marked.
			event.ClockSuspect = true
		}
		if event.At.After(source.LastAt) {
			source.LastAt = event.At
		}
		batch.Events = append(batch.Events, event)
	}
	for _, source := range current {
		batch.Sources = append(batch.Sources, *source)
	}
	sort.Slice(batch.Sources, func(i, j int) bool { return batch.Sources[i].Source < batch.Sources[j].Source })
	// The links go first: a panel stopped after Apply must still find them.
	if err := s.Store.SaveRoutineChain(ctx, hostID, links); err != nil {
		return nil, err
	}
	stored, err := s.Store.Apply(ctx, batch)
	if err != nil {
		return nil, err
	}
	if len(raws) > 0 || hasLedgerStart(stored) {
		stored = append(stored, s.reconcile(ctx, hostID, stored, raws)...)
	}
	attributions := s.attribute(ctx, hostID, stored)
	if s.Stored != nil && len(stored) > 0 {
		s.Stored(ctx, hostID, stored, attributions)
	}
	accepted := map[string]int64{}
	for name, source := range current {
		accepted[name] = source.LastSeq
	}
	return accepted, nil
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	digits := []byte{}
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	if negative {
		return "-" + string(digits)
	}
	return string(digits)
}

// Summary builds a host's card for the last days.
func (s *Service) Summary(ctx context.Context, hostID string, days int) (Summary, error) {
	if s == nil || s.Store == nil {
		return Summary{}, errors.New("log audit is unavailable")
	}
	if days <= 0 || days > 90 {
		days = 7
	}
	since := s.now().Add(-time.Duration(days) * 24 * time.Hour)
	counts, err := s.Store.CountKinds(ctx, hostID, since)
	if err != nil {
		return Summary{}, err
	}
	summary := Summary{
		Since:          since,
		LoginSuccess:   counts[KindLoginSuccess],
		LoginFailure:   counts[KindLoginFailure],
		Privilege:      counts[KindPrivilege],
		AccountChanges: counts[KindAccountCreated] + counts[KindAccountDeleted] + counts[KindAccountChanged] + counts[KindGroupChanged],
		Containers:     counts[KindContainerExec] + counts[KindContainer] + counts[KindVolumeRemoved] + counts[KindImageRemoved],
		Gaps:           counts[KindLogGap],
	}
	if summary.FailedOrigins, err = s.Store.TopOrigins(ctx, hostID, KindLoginFailure, since, 5); err != nil {
		return Summary{}, err
	}
	// Failed logins are left out of the recent list: the count and the
	// origins above already say what they are, and a brute-force run would
	// push everything else off the card.
	recent, _, err := s.Store.List(ctx, Filter{HostID: hostID, From: since, Limit: 12, Kinds: []string{KindLoginSuccess, KindPrivilege, KindAccountCreated, KindAccountDeleted, KindAccountChanged, KindGroupChanged, KindServiceInstalled, KindTaskCreated, KindPackageChanged, KindLogCleared, KindContainerExec, KindContainer, KindVolumeRemoved, KindImageRemoved, KindAgentStop, KindClockJump, KindLogGap, KindSourceReset, KindLedgerCheck, KindBulkDelete, KindDBDrop, KindDBBulkDelete}})
	if err != nil {
		return Summary{}, err
	}
	summary.Recent = recent
	if summary.Sources, err = s.Store.Sources(ctx, hostID); err != nil {
		return Summary{}, err
	}
	if check, _, ok, err := s.Store.LastCheck(ctx, hostID); err != nil {
		return Summary{}, err
	} else if ok {
		summary.Chain = check
	} else {
		summary.Chain = Verify{Intact: true}
	}
	return summary, nil
}

// Verify checks a host's chain now and keeps the result.
func (s *Service) Verify(ctx context.Context, hostID string) (Verify, error) {
	if s == nil || s.Store == nil {
		return Verify{}, errors.New("log audit is unavailable")
	}
	result, err := s.Store.Verify(ctx, hostID)
	if err != nil {
		return Verify{}, err
	}
	return result, s.Store.SaveCheck(ctx, hostID, s.now(), result)
}

// Maintain removes events past retention and re-verifies every chain. Broken
// chains are logged; LA4 turns them into alerts.
func (s *Service) Maintain(ctx context.Context) {
	if s == nil || s.Store == nil {
		return
	}
	cutoff := s.now().Add(-time.Duration(s.Retention()) * 24 * time.Hour)
	if removed, err := s.Store.PurgeBefore(ctx, cutoff, s.HoldFrom); err != nil {
		log.Printf("log audit retention failed: %v", err)
	} else if removed > 0 {
		log.Printf("log audit retention removed %d events", removed)
	}
	if removed, err := s.Store.PurgeSegments(ctx, cutoff, s.HoldFrom); err != nil {
		log.Printf("log audit archive retention failed: %v", err)
	} else if removed > 0 {
		log.Printf("log audit retention removed %d archived events", removed)
	}
	if moved, err := s.Store.Archive(ctx, s.now().Add(-ArchiveAfter)); err != nil {
		log.Printf("log audit archive failed: %v", err)
	} else if moved > 0 {
		log.Printf("log audit archived %d events", moved)
	}
	if err := s.Store.PurgeDispatchesBefore(ctx, cutoff); err != nil {
		log.Printf("log audit command retention failed: %v", err)
	}
	// Confirmed commands are also kept as the Agent's ledger entries: the
	// panel's half is only needed while there is something to reconcile.
	if err := s.Store.PurgeSettledDispatches(ctx, s.now().Add(-ArchiveAfter)); err != nil {
		log.Printf("log audit command clean-up failed: %v", err)
	}
	hosts, err := s.Store.Hosts(ctx)
	if err != nil {
		log.Printf("log audit verification failed: %v", err)
		return
	}
	for _, hostID := range hosts {
		result, err := s.Verify(ctx, hostID)
		if err != nil {
			log.Printf("log audit verification of %s failed: %v", hostID, err)
		} else if !result.Intact {
			log.Printf("log audit chain of %s is broken at %d (%s)", hostID, result.BrokenAt, result.Problem)
		}
	}
}

// Run maintains the store every six hours after a first pass a minute in,
// and looks for unconfirmed commands every five minutes.
func (s *Service) Run(ctx context.Context) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	overdue := time.NewTicker(5 * time.Minute)
	defer overdue.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-overdue.C:
			s.CheckOverdue(ctx)
			s.RollupRoutine(ctx)
		case <-timer.C:
			s.Maintain(ctx)
			timer.Reset(6 * time.Hour)
		}
	}
}
