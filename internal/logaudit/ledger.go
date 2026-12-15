package logaudit

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/google/uuid"
)

// The two-sided command ledger and event attribution (log audit LA2,
// design sections 3.2 and 3.3).
//
// The panel notes each changing command it sends an Agent (a dispatch); the
// Agent notes each one it receives in its own hash-chained ledger and ships
// the entries as agent_command events. Reconciling the two finds commands
// the Agent ran that the panel never sent (someone used the Agent behind the
// panel's back, or the panel's records were removed) and commands the panel
// sent that never arrived. Host events are attributed to the panel command
// or panel terminal session they happened in, to the system, or to someone
// outside the panel.

// Kinds added by LA2.
const (
	// KindAgentCommand is an Agent ledger entry (sent by Agents).
	KindAgentCommand = "agent_command"
	// KindLedgerCheck is a reconciliation finding (written by the panel).
	KindLedgerCheck = "ledger_check"
)

// Reasons of a ledger_check event.
const (
	LedgerAgentOnly = "agent_only" // the Agent ran a command the panel has no record of
	LedgerPanelOnly = "panel_only" // the panel sent a command the Agent never noted
	LedgerChain     = "chain"      // the Agent's ledger does not follow on
	LedgerRestarted = "restarted"  // the Agent's ledger started over (reinstalled)
	LedgerLate      = "late"       // a command reported missing arrived after all
)

// Dispatch states.
const (
	DispatchPending = "pending"
	DispatchMatched = "matched"
	DispatchMissing = "missing"
)

// Attribution kinds: who an event on a host was by.
const (
	AttrPanel   = "panel"   // a panel command sent at that moment
	AttrSession = "session" // during a panel user's terminal session
	AttrSystem  = "system"  // the system itself (package manager, updates)
	AttrOutside = "outside" // none of those: someone outside the panel
)

// MissingAfter is how long a sent command may stay unconfirmed by the
// Agent's ledger before it is reported missing.
const MissingAfter = 30 * time.Minute

// commandWindow is how far around a panel command a host event may be and
// still be attributed to it.
const (
	commandBefore = 10 * time.Second
	commandAfter  = 2 * time.Minute
)

var ledgerSchema = []string{
	`CREATE TABLE IF NOT EXISTS log_audit_dispatch (command_id TEXT PRIMARY KEY, host_id TEXT NOT NULL, agent_id TEXT NOT NULL DEFAULT '', user_id TEXT NOT NULL DEFAULT '', trace_id TEXT NOT NULL DEFAULT '', session_id TEXT NOT NULL DEFAULT '', purpose TEXT NOT NULL DEFAULT '', summary TEXT NOT NULL DEFAULT '', sent_at TEXT NOT NULL, received_at TEXT NOT NULL DEFAULT '', finished_at TEXT NOT NULL DEFAULT '', outcome TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'pending')`,
	`CREATE INDEX IF NOT EXISTS log_audit_dispatch_host ON log_audit_dispatch(host_id, sent_at)`,
	`CREATE INDEX IF NOT EXISTS log_audit_dispatch_trace ON log_audit_dispatch(trace_id)`,
	`CREATE INDEX IF NOT EXISTS log_audit_dispatch_state ON log_audit_dispatch(state, sent_at)`,
	`CREATE TABLE IF NOT EXISTS log_audit_ledger (host_id TEXT PRIMARY KEY, since TEXT NOT NULL DEFAULT '', last_seq BIGINT NOT NULL DEFAULT 0, last_hash TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE IF NOT EXISTS log_audit_attribution (event_id TEXT PRIMARY KEY, host_id TEXT NOT NULL, at TEXT NOT NULL, kind TEXT NOT NULL, user_id TEXT NOT NULL DEFAULT '', trace_id TEXT NOT NULL DEFAULT '', command_id TEXT NOT NULL DEFAULT '', recording_id TEXT NOT NULL DEFAULT '', offset_ms BIGINT NOT NULL DEFAULT 0)`,
	`CREATE INDEX IF NOT EXISTS log_audit_attribution_trace ON log_audit_attribution(trace_id)`,
	`CREATE INDEX IF NOT EXISTS log_audit_attribution_user ON log_audit_attribution(user_id, at)`,
}

func init() { schema = append(schema, ledgerSchema...) }

// Dispatch is the panel's record of one changing command it sent.
type Dispatch struct {
	CommandID  string    `json:"commandId"`
	HostID     string    `json:"hostId"`
	AgentID    string    `json:"agentId,omitempty"`
	UserID     string    `json:"userId,omitempty"`
	TraceID    string    `json:"traceId,omitempty"`
	SessionID  string    `json:"sessionId,omitempty"`
	Purpose    string    `json:"purpose"`
	Summary    string    `json:"summary"`
	SentAt     time.Time `json:"sentAt"`
	ReceivedAt time.Time `json:"receivedAt,omitempty"`
	FinishedAt time.Time `json:"finishedAt,omitempty"`
	Outcome    string    `json:"outcome,omitempty"`
	State      string    `json:"state"`
	// Routine: a background engine's read-only check (summarised per hour).
	Routine bool `json:"routine,omitempty"`
}

// Attribution says who an event on a host was by.
type Attribution struct {
	EventID     string `json:"eventId"`
	Kind        string `json:"kind"`
	UserID      string `json:"userId,omitempty"`
	TraceID     string `json:"traceId,omitempty"`
	CommandID   string `json:"commandId,omitempty"`
	RecordingID string `json:"recordingId,omitempty"`
	// OffsetMs is where in the recording the event happened.
	OffsetMs int64 `json:"offsetMs,omitempty"`
}

// TerminalSession is a recorded panel terminal session on a host.
type TerminalSession struct {
	RecordingID string
	UserID      string
	StartedAt   time.Time
	EndedAt     time.Time // zero while it runs
}

// LedgerState is where a host's Agent ledger stands.
type LedgerState struct {
	Since    time.Time
	LastSeq  int64
	LastHash string
}

// ---- store ----

// SaveDispatch records a sent command.
func (s *SQLStore) SaveDispatch(ctx context.Context, d Dispatch) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if d.State == "" {
		d.State = DispatchPending
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO log_audit_dispatch (command_id, host_id, agent_id, user_id, trace_id, session_id, purpose, summary, sent_at, state, routine) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		d.CommandID, d.HostID, d.AgentID, d.UserID, d.TraceID, d.SessionID, d.Purpose, d.Summary, stamp(d.SentAt), d.State, boolInt(d.Routine))
	return err
}

const dispatchColumns = `command_id, host_id, agent_id, user_id, trace_id, session_id, purpose, summary, sent_at, received_at, finished_at, outcome, state, routine`

func scanDispatch(rows interface{ Scan(...any) error }) (Dispatch, error) {
	var d Dispatch
	var sent, received, finished string
	var routine int
	err := rows.Scan(&d.CommandID, &d.HostID, &d.AgentID, &d.UserID, &d.TraceID, &d.SessionID, &d.Purpose, &d.Summary, &sent, &received, &finished, &d.Outcome, &d.State, &routine)
	d.Routine = routine != 0
	d.SentAt, d.ReceivedAt, d.FinishedAt = parseStamp(sent), parseStamp(received), parseStamp(finished)
	return d, err
}

func (s *SQLStore) queryDispatches(ctx context.Context, clause string, args ...any) ([]Dispatch, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+dispatchColumns+` FROM log_audit_dispatch `+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Dispatch{}
	for rows.Next() {
		d, err := scanDispatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DispatchByID finds one sent command.
func (s *SQLStore) DispatchByID(ctx context.Context, commandID string) (Dispatch, bool, error) {
	list, err := s.queryDispatches(ctx, `WHERE command_id = ?`, commandID)
	if err != nil || len(list) == 0 {
		return Dispatch{}, false, err
	}
	return list[0], true, nil
}

// DispatchesByTrace lists the commands one panel request sent.
func (s *SQLStore) DispatchesByTrace(ctx context.Context, traceID string) ([]Dispatch, error) {
	return s.queryDispatches(ctx, `WHERE trace_id = ? ORDER BY sent_at LIMIT 200`, traceID)
}

// DispatchesAround lists a host's commands sent between two times.
func (s *SQLStore) DispatchesAround(ctx context.Context, hostID string, from, to time.Time) ([]Dispatch, error) {
	return s.queryDispatches(ctx, `WHERE host_id = ? AND sent_at >= ? AND sent_at <= ? ORDER BY sent_at LIMIT 500`, hostID, stamp(from), stamp(to))
}

// OverdueDispatches lists commands still unconfirmed that were sent before
// a time.
func (s *SQLStore) OverdueDispatches(ctx context.Context, before time.Time) ([]Dispatch, error) {
	return s.queryDispatches(ctx, `WHERE state = ? AND sent_at < ? ORDER BY sent_at LIMIT 1000`, DispatchPending, stamp(before))
}

// ConfirmDispatch notes what the Agent's ledger said about a command.
func (s *SQLStore) ConfirmDispatch(ctx context.Context, commandID, phase, outcome string, at time.Time) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	column := "received_at"
	if phase == cmdledger.PhaseFinished {
		column = "finished_at"
	}
	_, err := s.db.ExecContext(ctx, `UPDATE log_audit_dispatch SET `+column+` = ?, outcome = CASE WHEN ? <> '' THEN ? ELSE outcome END, state = ? WHERE command_id = ?`, stamp(at), outcome, outcome, DispatchMatched, commandID)
	return err
}

// MarkDispatch sets a command's state.
func (s *SQLStore) MarkDispatch(ctx context.Context, commandID, state string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE log_audit_dispatch SET state = ? WHERE command_id = ?`, state, commandID)
	return err
}

// PurgeDispatchesBefore removes sent-command records older than a time.
func (s *SQLStore) PurgeDispatchesBefore(ctx context.Context, before time.Time) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM log_audit_dispatch WHERE sent_at < ?`, stamp(before)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM log_audit_attribution WHERE at < ?`, stamp(before))
	return err
}

// Ledger returns where a host's Agent ledger stands.
func (s *SQLStore) Ledger(ctx context.Context, hostID string) (LedgerState, error) {
	if err := s.ensure(ctx); err != nil {
		return LedgerState{}, err
	}
	var since string
	var state LedgerState
	err := s.db.QueryRowContext(ctx, `SELECT since, last_seq, last_hash FROM log_audit_ledger WHERE host_id = ?`, hostID).Scan(&since, &state.LastSeq, &state.LastHash)
	if errors.Is(err, sql.ErrNoRows) {
		return LedgerState{}, nil
	}
	state.Since = parseStamp(since)
	return state, err
}

// SaveLedger stores where a host's Agent ledger stands.
func (s *SQLStore) SaveLedger(ctx context.Context, hostID string, state LedgerState) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE log_audit_ledger SET since = ?, last_seq = ?, last_hash = ? WHERE host_id = ?`, stamp(state.Since), state.LastSeq, state.LastHash, hostID)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		_, err = s.db.ExecContext(ctx, `INSERT INTO log_audit_ledger (host_id, since, last_seq, last_hash) VALUES (?,?,?,?)`, hostID, stamp(state.Since), state.LastSeq, state.LastHash)
	}
	return err
}

// SaveAttributions stores who events were by.
func (s *SQLStore) SaveAttributions(ctx context.Context, hostID string, items []Attribution, at map[string]time.Time) error {
	if len(items) == 0 {
		return nil
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	for _, item := range items {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO log_audit_attribution (event_id, host_id, at, kind, user_id, trace_id, command_id, recording_id, offset_ms) VALUES (?,?,?,?,?,?,?,?,?)`,
			item.EventID, hostID, stamp(at[item.EventID]), item.Kind, item.UserID, item.TraceID, item.CommandID, item.RecordingID, item.OffsetMs); err != nil {
			return err
		}
	}
	return nil
}

// Attributions returns the attribution of each listed event that has one.
func (s *SQLStore) Attributions(ctx context.Context, ids []string) (map[string]Attribution, error) {
	out := map[string]Attribution{}
	if len(ids) == 0 {
		return out, nil
	}
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	for start := 0; start < len(ids); start += 400 {
		chunk := ids[start:min(start+400, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx, `SELECT event_id, kind, user_id, trace_id, command_id, recording_id, offset_ms FROM log_audit_attribution WHERE event_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var item Attribution
			if err = rows.Scan(&item.EventID, &item.Kind, &item.UserID, &item.TraceID, &item.CommandID, &item.RecordingID, &item.OffsetMs); err != nil {
				rows.Close()
				return nil, err
			}
			out[item.EventID] = item
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Event finds one event.
func (s *SQLStore) Event(ctx context.Context, id string) (Event, bool, error) {
	if err := s.ensure(ctx); err != nil {
		return Event{}, false, err
	}
	event, err := scanEvent(s.db.QueryRowContext(ctx, `SELECT `+eventColumns+` FROM log_audit_events WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	return event, err == nil, err
}

// ---- service ----

// RecordDispatch notes a changing command the panel sent.
func (s *Service) RecordDispatch(ctx context.Context, d Dispatch) error {
	if s == nil || s.Store == nil || d.CommandID == "" || d.HostID == "" {
		return nil
	}
	d.Summary = cmdledger.Clip(d.Summary)
	if d.SentAt.IsZero() {
		d.SentAt = s.now()
	}
	return s.Store.SaveDispatch(ctx, d)
}

// rawLedger is an Agent ledger entry as it arrived, before the panel's own
// redaction pass (the Agent's signature covers the text it sent).
type rawLedger struct {
	seq   int64
	entry cmdledger.Entry
}

// Agents up to r458 redact an entry's text again after signing it, which added
// a "]" to a placeholder each time.
var redactedTwice = regexp.MustCompile(`\[REDACTED\]+`)

// follows reports whether an entry continues the chain. Where only the text
// differs, and only by such a second redaction, the entry is checked with the
// text the panel sent: the signature still has to match it.
func (s *Service) follows(ctx context.Context, lookup dispatchLookup, key []byte, hostID, prev string, prevSeq int64, entry cmdledger.Entry) bool {
	if cmdledger.Verify(key, prev, prevSeq, []cmdledger.Entry{entry}) == -1 {
		return true
	}
	if !strings.Contains(entry.Summary, audit.Placeholder) {
		return false
	}
	dispatch, ok, err := lookup(ctx, entry.CommandID)
	if err != nil || !ok || dispatch.HostID != hostID {
		return false
	}
	plain := func(text string) string {
		return redactedTwice.ReplaceAllString(audit.Redact(text), audit.Placeholder)
	}
	if plain(dispatch.Summary) != plain(entry.Summary) {
		return false
	}
	entry.Summary = dispatch.Summary
	return cmdledger.Verify(key, prev, prevSeq, []cmdledger.Entry{entry}) == -1
}

// dispatchGrace is how long a batch of ledger entries waits for the panel's
// own records: a command is recorded once it was written to the Agent, whose
// entry about it can arrive before that record is stored.
var dispatchGrace = 12 * time.Second

type dispatchLookup func(ctx context.Context, commandID string) (Dispatch, bool, error)

// patientLookup finds a command, waiting for its record. The grace is shared
// by the whole batch, so unknown commands cannot hold it up one by one.
func (s *Service) patientLookup() dispatchLookup {
	deadline := time.Now().Add(dispatchGrace)
	return func(ctx context.Context, commandID string) (Dispatch, bool, error) {
		for {
			dispatch, ok, err := s.Store.DispatchByID(ctx, commandID)
			if ok || err != nil || !time.Now().Before(deadline) {
				return dispatch, ok, err
			}
			select {
			case <-ctx.Done():
				return Dispatch{}, false, ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}

// catchUp moves the position over entries that are already stored: a panel
// stopped between storing a batch and saving how far it had come. Only an
// unbroken row of them counts, up to the entry before until.
func (s *Service) catchUp(ctx context.Context, hostID string, state *LedgerState, until int64) {
	if until-state.LastSeq > 500 {
		return
	}
	events, _, err := s.Store.List(ctx, Filter{HostID: hostID, Kinds: []string{KindAgentCommand}, Limit: 500})
	if err != nil {
		log.Printf("log audit ledger of %s: %v", hostID, err)
		return
	}
	stored, err := s.Store.RoutineChain(ctx, hostID, state.LastSeq, until)
	if err != nil {
		log.Printf("log audit ledger of %s: %v", hostID, err)
		return
	}
	for _, event := range events {
		entry := cmdledger.FromFields(event.Fields, event.Message)
		stored[entry.Seq] = entry
	}
	seq, hash := state.LastSeq, state.LastHash
	for seq+1 < until {
		entry, ok := stored[seq+1]
		if !ok || entry.Prev != hash {
			return
		}
		seq, hash = entry.Seq, entry.Hash
	}
	state.LastSeq, state.LastHash = seq, hash
}

// reconcile checks newly stored ledger entries against the Agent's chain and
// the panel's dispatches, and writes what it finds into the host's chain.
func (s *Service) reconcile(ctx context.Context, hostID string, stored []Event, raws []rawLedger) []Event {
	state, err := s.Store.Ledger(ctx, hostID)
	if err != nil {
		log.Printf("log audit ledger of %s: %v", hostID, err)
		return nil
	}
	var key []byte
	if s.LedgerKey != nil {
		key = s.LedgerKey(ctx, hostID)
	}
	now := s.now()
	findings := []Event{}
	note := func(reason, severity, message string, fields map[string]string) {
		fields["reason"] = reason
		findings = append(findings, Event{ID: uuid.NewString(), Source: "panel", Kind: KindLedgerCheck, Severity: severity, Message: message, Fields: fields, At: now, ReceivedAt: now})
	}
	// The events are stored: an Agent that gave up waiting for the answer
	// must not leave the ledger's position behind them.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	lookup := s.patientLookup()
	changed := false
	for _, event := range stored {
		if event.Kind == KindAgentStart && event.Fields["ledger"] == "1" && state.Since.IsZero() {
			state.Since, changed = event.At, true
		}
	}
	sort.Slice(raws, func(i, j int) bool { return raws[i].seq < raws[j].seq })
	for _, raw := range raws {
		entry := raw.entry
		if entry.Seq > state.LastSeq+1 && state.LastSeq > 0 {
			s.catchUp(ctx, hostID, &state, entry.Seq)
		}
		switch {
		case entry.Seq == 1 && entry.Prev == "" && state.LastSeq > 0:
			note(LedgerRestarted, SeverityNotice, "Agent 的命令台账重新开始（重装或数据目录丢失），之前的台账记录仍在面板上。 The Agent's command ledger started over (reinstalled or its data folder lost); earlier entries remain on the panel.", map[string]string{"previousSeq": itoa(state.LastSeq)})
		case key != nil && !s.follows(ctx, lookup, key, hostID, state.LastHash, state.LastSeq, entry):
			note(LedgerChain, SeverityCritical, "Agent 的命令台账接不上：第 "+itoa(entry.Seq)+" 条与前一条不连贯或签名不对，台账可能在主机上被改过。 The Agent's command ledger does not follow on at entry "+itoa(entry.Seq)+": it was not chained or not signed as expected, so the ledger may have been altered on the host.", map[string]string{"ledgerSeq": itoa(entry.Seq), "expectedSeq": itoa(state.LastSeq + 1)})
		}
		state.LastSeq, state.LastHash, changed = entry.Seq, entry.Hash, true
		if state.Since.IsZero() {
			state.Since = parseStamp(entry.At)
		}
		if entry.CommandID == "" {
			continue
		}
		dispatch, ok, err := lookup(ctx, entry.CommandID)
		if err != nil {
			log.Printf("log audit ledger lookup %s: %v", entry.CommandID, err)
			continue
		}
		if !ok || dispatch.HostID != hostID {
			if entry.Phase == cmdledger.PhaseReceived {
				note(LedgerAgentOnly, SeverityCritical, "Agent 执行了一条面板没有下发记录的命令："+entry.Summary+"。可能有人绕过面板直接调用了 Agent，或面板的记录被删除了。 The Agent ran a command the panel has no record of sending: "+entry.Summary+". Someone may have used the Agent behind the panel's back, or the panel's records were removed.", map[string]string{"commandId": entry.CommandID, "traceId": entry.TraceID, "purpose": entry.Purpose})
			}
			continue
		}
		at := parseStamp(entry.At)
		if at.IsZero() {
			at = now
		}
		if err = s.Store.ConfirmDispatch(ctx, entry.CommandID, entry.Phase, entry.Outcome, at); err != nil {
			log.Printf("log audit ledger confirm %s: %v", entry.CommandID, err)
		}
		if dispatch.State == DispatchMissing && entry.Phase == cmdledger.PhaseReceived {
			note(LedgerLate, SeverityInfo, "之前报告缺失的命令已经出现在 Agent 台账里："+dispatch.Summary+"。 A command reported missing has turned up in the Agent's ledger: "+dispatch.Summary+".", map[string]string{"commandId": entry.CommandID, "traceId": dispatch.TraceID})
		}
	}
	if changed {
		if err := s.Store.SaveLedger(ctx, hostID, state); err != nil {
			log.Printf("log audit ledger of %s: %v", hostID, err)
		} else if err := s.Store.PruneRoutineChain(ctx, hostID, state.LastSeq); err != nil {
			log.Printf("log audit ledger of %s: %v", hostID, err)
		}
	}
	if len(findings) == 0 {
		return nil
	}
	written, err := s.Store.Apply(ctx, Batch{HostID: hostID, Events: findings})
	if err != nil {
		log.Printf("log audit ledger findings of %s: %v", hostID, err)
		return nil
	}
	return written
}

// CheckOverdue reports commands the panel sent that no Agent ledger has
// confirmed within MissingAfter, for hosts whose Agent keeps a ledger.
func (s *Service) CheckOverdue(ctx context.Context) {
	if s == nil || s.Store == nil {
		return
	}
	now := s.now()
	overdue, err := s.Store.OverdueDispatches(ctx, now.Add(-MissingAfter))
	if err != nil {
		log.Printf("log audit overdue commands: %v", err)
		return
	}
	byHost := map[string][]Dispatch{}
	for _, d := range overdue {
		byHost[d.HostID] = append(byHost[d.HostID], d)
	}
	for hostID, list := range byHost {
		state, err := s.Store.Ledger(ctx, hostID)
		if err != nil {
			continue
		}
		findings := []Event{}
		for _, d := range list {
			if state.Since.IsZero() || d.SentAt.Before(state.Since) {
				// The Agent kept no ledger yet: nothing to compare with. Set it
				// aside, or it would stay at the head of the overdue list and
				// keep newer commands from ever being looked at.
				if err := s.Store.MarkDispatch(ctx, d.CommandID, DispatchUnchecked); err != nil {
					log.Printf("log audit overdue %s: %v", d.CommandID, err)
				}
				continue
			}
			if err := s.Store.MarkDispatch(ctx, d.CommandID, DispatchMissing); err != nil {
				continue
			}
			findings = append(findings, Event{ID: uuid.NewString(), Source: "panel", Kind: KindLedgerCheck, Severity: SeverityWarning,
				Message: "面板下发的命令没有出现在 Agent 台账里：" + d.Summary + "。可能没有送达，或在主机上被拦截。 A command the panel sent never appeared in the Agent's ledger: " + d.Summary + ". It may not have arrived, or was stopped on the host.",
				Fields:  map[string]string{"reason": LedgerPanelOnly, "commandId": d.CommandID, "traceId": d.TraceID, "purpose": d.Purpose},
				TraceID: d.TraceID, At: now, ReceivedAt: now})
		}
		if len(findings) == 0 {
			continue
		}
		written, err := s.Store.Apply(ctx, Batch{HostID: hostID, Events: findings})
		if err != nil {
			log.Printf("log audit overdue findings of %s: %v", hostID, err)
			continue
		}
		if s.Stored != nil {
			s.Stored(ctx, hostID, written, nil)
		}
	}
}

// attributable kinds: what happened on the host, as opposed to the Agent's
// own bookkeeping.
var attributable = map[string]bool{
	KindLoginSuccess: true, KindLoginFailure: true, KindPrivilege: true, KindAccountCreated: true, KindAccountDeleted: true,
	KindAccountChanged: true, KindGroupChanged: true, KindServiceInstalled: true, KindTaskCreated: true, KindPackageChanged: true,
	KindLogCleared: true, KindContainerExec: true, KindContainer: true, KindVolumeRemoved: true, KindImageRemoved: true,
}

// attribute decides who each stored host event was by and keeps it.
func (s *Service) attribute(ctx context.Context, hostID string, stored []Event) map[string]Attribution {
	from, to := time.Time{}, time.Time{}
	targets := []Event{}
	for _, event := range stored {
		if !attributable[event.Kind] {
			continue
		}
		targets = append(targets, event)
		if from.IsZero() || event.At.Before(from) {
			from = event.At
		}
		if event.At.After(to) {
			to = event.At
		}
	}
	if len(targets) == 0 {
		return nil
	}
	dispatches, err := s.Store.DispatchesAround(ctx, hostID, from.Add(-commandAfter), to.Add(commandBefore))
	if err != nil {
		log.Printf("log audit attribution of %s: %v", hostID, err)
	}
	var sessions []TerminalSession
	if s.Sessions != nil {
		sessions = s.Sessions(ctx, hostID, from, to)
	}
	items := []Attribution{}
	at := map[string]time.Time{}
	for _, event := range targets {
		item := Attribute(event, dispatches, sessions)
		items = append(items, item)
		at[item.EventID] = event.At
	}
	if err := s.Store.SaveAttributions(ctx, hostID, items, at); err != nil {
		log.Printf("log audit attribution of %s: %v", hostID, err)
	}
	out := make(map[string]Attribution, len(items))
	for _, item := range items {
		out[item.EventID] = item
	}
	return out
}

// RecordPanel stores events the panel itself found about a host (such as
// integrity changes) on the host's chain and passes them to Stored.
func (s *Service) RecordPanel(ctx context.Context, hostID string, events []Event) ([]Event, error) {
	if s == nil || s.Store == nil || hostID == "" || len(events) == 0 {
		return nil, nil
	}
	now := s.now()
	for i := range events {
		events[i].ID, events[i].Source, events[i].ReceivedAt = uuid.NewString(), "panel", now
		if events[i].At.IsZero() {
			events[i].At = now
		}
		if events[i].Severity == "" {
			events[i].Severity = SeverityNotice
		}
		events[i].Message = clip(audit.Redact(events[i].Message), maxText)
		events[i].Target = clip(audit.Redact(events[i].Target), maxShort)
	}
	stored, err := s.Store.Apply(ctx, Batch{HostID: hostID, Events: events})
	if err != nil {
		return nil, err
	}
	if s.Stored != nil && len(stored) > 0 {
		s.Stored(ctx, hostID, stored, nil)
	}
	return stored, nil
}

// Attribute decides who one host event was by: a panel command sent just
// before it (only for local events: a remote login is never a command's
// doing), a panel terminal session it happened in, the system (package
// changes nobody asked for), or someone outside the panel.
func Attribute(event Event, dispatches []Dispatch, sessions []TerminalSession) Attribution {
	item := Attribution{EventID: event.ID, Kind: AttrOutside}
	if event.Kind == KindContainerExec && event.Fields["repeated"] != "" {
		// A command a container runs over and over (a health check).
		item.Kind = AttrSystem
		return item
	}
	if event.Origin == "" {
		var best *Dispatch
		for index := range dispatches {
			d := &dispatches[index]
			end := d.SentAt.Add(commandAfter)
			if !d.FinishedAt.IsZero() && d.FinishedAt.Add(commandBefore).Before(end) {
				end = d.FinishedAt.Add(commandBefore)
			}
			if event.At.Before(d.SentAt.Add(-commandBefore)) || event.At.After(end) {
				continue
			}
			// The latest command sent before the event (or just after it, for
			// a host clock slightly behind) explains it best.
			if best == nil || d.SentAt.After(best.SentAt) {
				best = d
			}
		}
		if best != nil {
			item.Kind, item.UserID, item.TraceID, item.CommandID = AttrPanel, best.UserID, best.TraceID, best.CommandID
			return item
		}
		for _, session := range sessions {
			if event.At.Before(session.StartedAt) || !session.EndedAt.IsZero() && event.At.After(session.EndedAt) {
				continue
			}
			item.Kind, item.UserID, item.RecordingID = AttrSession, session.UserID, session.RecordingID
			item.OffsetMs = event.At.Sub(session.StartedAt).Milliseconds()
			return item
		}
		if event.Kind == KindPackageChanged {
			item.Kind = AttrSystem
		}
	}
	return item
}

func hasLedgerStart(events []Event) bool {
	for _, event := range events {
		if event.Kind == KindAgentStart && event.Fields["ledger"] == "1" {
			return true
		}
	}
	return false
}

// Evidence lists a host's attributable events in a time range with who each
// was by, for change tracking.
func (s *Service) Evidence(ctx context.Context, hostID string, from, to time.Time) ([]Event, map[string]Attribution, error) {
	if s == nil || s.Store == nil {
		return nil, nil, errors.New("log audit is unavailable")
	}
	kinds := make([]string, 0, len(attributable))
	for kind := range attributable {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	events, _, err := s.Store.List(ctx, Filter{HostID: hostID, Kinds: kinds, From: from, To: to, Limit: 500})
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.ID)
	}
	attributions, err := s.Store.Attributions(ctx, ids)
	return events, attributions, err
}
