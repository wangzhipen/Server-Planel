package logaudit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/google/uuid"
)

// Routine commands (next-phase batch 2, decision of 2026-12-15).
//
// Background engines send thousands of read-only checks a day, each noted
// twice (the panel's dispatch, the Agent's received and finished entries):
// 99.5% of the log audit. Commands the panel itself marked routine
// (cmdledger.WithRoutine) still pass every check: the Agent's chain is
// followed and signed entry by entry, and a routine command the Agent never
// confirms is still reported missing on its own. What changes is what is
// kept: the Agent's entries are not stored one by one (only their chain
// links, until the ledger position has moved past them), and the dispatches
// are folded into one summary event per host, engine, purpose and hour once
// the hour is over. An entry whose command is not a routine dispatch of this
// host with the same text is stored as before.

// KindRoutineCommands is an hourly summary of routine commands.
const KindRoutineCommands = "routine_commands"

// routineSettle is how long after an hour ends its routine commands stay
// one by one: long enough for host events to be attributed to them.
const routineSettle = 10 * time.Minute

var routineSchema = []string{
	`ALTER TABLE log_audit_dispatch ADD COLUMN routine INTEGER NOT NULL DEFAULT 0`,
	`CREATE TABLE IF NOT EXISTS log_audit_routine_chain (host_id TEXT NOT NULL, seq BIGINT NOT NULL, prev TEXT NOT NULL, hash TEXT NOT NULL, PRIMARY KEY (host_id, seq))`,
	`CREATE INDEX IF NOT EXISTS log_audit_dispatch_routine ON log_audit_dispatch(routine, state, sent_at)`,
}

func init() { schema = append(schema, routineSchema...) }

// tolerated reports whether a schema statement may fail: adding a column
// that an earlier start already added.
func tolerated(statement string) bool {
	return strings.HasPrefix(statement, "ALTER TABLE ")
}

// sameCommand reports whether an Agent entry describes the dispatch it
// names: same purpose and text (Agents up to r458 redacted twice).
func sameCommand(d Dispatch, entry cmdledger.Entry) bool {
	if d.Purpose != entry.Purpose {
		return false
	}
	if entry.Phase == cmdledger.PhaseFinished && entry.Summary == "" {
		return true // a finished entry carries only how it ended
	}
	normal := func(text string) string { return redactedTwice.ReplaceAllString(text, "[REDACTED]") }
	return entry.Phase == cmdledger.PhaseReceived && normal(d.Summary) == normal(cmdledger.Clip(entry.Summary))
}

// routineEntry reports whether an Agent ledger entry belongs to a routine
// command the panel sent this host, and so is kept only as a chain link.
func (s *Service) routineEntry(ctx context.Context, hostID string, entry cmdledger.Entry) bool {
	if entry.CommandID == "" || entry.Seq <= 0 {
		return false
	}
	d, ok, err := s.Store.DispatchByID(ctx, entry.CommandID)
	return err == nil && ok && d.Routine && d.HostID == hostID && sameCommand(d, entry)
}

// SaveRoutineChain keeps the chain links of Agent entries that are not
// stored as events.
func (s *SQLStore) SaveRoutineChain(ctx context.Context, hostID string, entries []cmdledger.Entry) error {
	if len(entries) == 0 {
		return nil
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, entry := range entries {
		if _, err := tx.ExecContext(ctx, `DELETE FROM log_audit_routine_chain WHERE host_id = ? AND seq = ?`, hostID, entry.Seq); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO log_audit_routine_chain (host_id, seq, prev, hash) VALUES (?,?,?,?)`, hostID, entry.Seq, entry.Prev, entry.Hash); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RoutineChain returns the kept chain links of a host from a sequence on.
func (s *SQLStore) RoutineChain(ctx context.Context, hostID string, after, until int64) (map[int64]cmdledger.Entry, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq, prev, hash FROM log_audit_routine_chain WHERE host_id = ? AND seq > ? AND seq < ?`, hostID, after, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]cmdledger.Entry{}
	for rows.Next() {
		var entry cmdledger.Entry
		if err := rows.Scan(&entry.Seq, &entry.Prev, &entry.Hash); err != nil {
			return nil, err
		}
		out[entry.Seq] = entry
	}
	return out, rows.Err()
}

// PruneRoutineChain drops the links the ledger position has passed.
func (s *SQLStore) PruneRoutineChain(ctx context.Context, hostID string, upTo int64) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM log_audit_routine_chain WHERE host_id = ? AND seq <= ?`, hostID, upTo)
	return err
}

// routineDispatches lists confirmed routine commands sent before a time.
func (s *SQLStore) routineDispatches(ctx context.Context, before time.Time, limit int) ([]Dispatch, error) {
	return s.queryDispatches(ctx, `WHERE routine = 1 AND state = ? AND sent_at < ? ORDER BY sent_at LIMIT `+strconv.Itoa(limit), DispatchMatched, stamp(before))
}

// deleteDispatches removes sent-command records.
func (s *SQLStore) deleteDispatches(ctx context.Context, ids []string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	for start := 0; start < len(ids); start += 200 {
		part := ids[start:min(start+200, len(ids))]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM log_audit_dispatch WHERE command_id IN (?`+strings.Repeat(",?", len(part)-1)+`)`, args...); err != nil {
			return err
		}
	}
	return nil
}

// routineGroup is one host's routine commands of one engine, purpose and hour.
type routineGroup struct {
	host, engine, purpose string
	hour                  time.Time
	items                 []Dispatch
}

// summariseRoutine turns a group into its summary event. The digest covers
// every command (ID, text, outcome) so the summary pins what it stands for.
func summariseRoutine(group routineGroup) Event {
	sort.Slice(group.items, func(i, j int) bool { return group.items[i].CommandID < group.items[j].CommandID })
	hash := sha256.New()
	failed := 0
	kinds := map[string]bool{}
	for _, d := range group.items {
		hash.Write([]byte(d.CommandID + "\x00" + d.Summary + "\x00" + d.Outcome + "\n"))
		if d.Outcome == "failure" {
			failed++
		}
		kinds[d.Summary] = true
	}
	count := strconv.Itoa(len(group.items))
	end := group.hour.Add(time.Hour)
	message := "后台例行检查：" + group.engine + " 在 " + group.hour.Format("2006-01-02 15:00") + "–" + end.Format("15:00") + "（UTC）发出 " + count + " 条只读命令（" + strconv.Itoa(len(kinds)) + " 种），" + strconv.Itoa(failed) + " 条失败；每条都已和 Agent 台账逐条核对。 Routine checks: " + group.engine + " sent " + count + " read-only commands (" + strconv.Itoa(len(kinds)) + " kinds) between " + group.hour.Format("2006-01-02 15:00") + " and " + end.Format("15:00") + " UTC, " + strconv.Itoa(failed) + " failed; each was checked against the Agent's ledger."
	return Event{ID: uuid.NewString(), Source: "panel", Kind: KindRoutineCommands, Severity: SeverityInfo, Actor: group.engine, Target: group.purpose,
		Outcome: map[bool]string{true: "failure", false: "success"}[failed > 0], Message: message,
		Fields: map[string]string{"engine": group.engine, "purpose": group.purpose, "hour": group.hour.Format(time.RFC3339), "count": count,
			"failed": strconv.Itoa(failed), "kinds": strconv.Itoa(len(kinds)), "digest": hex.EncodeToString(hash.Sum(nil))},
		At: end, ReceivedAt: end}
}

// RollupRoutine folds confirmed routine commands of finished hours into
// hourly summary events and drops their one-by-one records.
func (s *Service) RollupRoutine(ctx context.Context) {
	if s == nil || s.Store == nil {
		return
	}
	cutoff := s.now().Add(-routineSettle).UTC().Truncate(time.Hour)
	for round := 0; round < 50; round++ {
		list, err := s.Store.routineDispatches(ctx, cutoff, 5000)
		if err != nil {
			log.Printf("log audit routine summary: %v", err)
			return
		}
		if len(list) == 0 {
			return
		}
		groups := map[string]*routineGroup{}
		for _, d := range list {
			hour := d.SentAt.UTC().Truncate(time.Hour)
			key := d.HostID + "\x00" + d.UserID + "\x00" + d.Purpose + "\x00" + hour.Format(time.RFC3339)
			group := groups[key]
			if group == nil {
				group = &routineGroup{host: d.HostID, engine: d.UserID, purpose: d.Purpose, hour: hour}
				groups[key] = group
			}
			group.items = append(group.items, d)
		}
		// A batch may end part-way through an hour: that part is summed on
		// its own, which only splits a summary in two.
		byHost := map[string][]Event{}
		ids := map[string][]string{}
		for _, group := range groups {
			byHost[group.host] = append(byHost[group.host], summariseRoutine(*group))
			for _, d := range group.items {
				ids[group.host] = append(ids[group.host], d.CommandID)
			}
		}
		for host, events := range byHost {
			sort.Slice(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
			if _, err := s.Store.Apply(ctx, Batch{HostID: host, Events: events}); err != nil {
				log.Printf("log audit routine summary of %s: %v", host, err)
				return // the same rows would come first again
			}
			if err := s.Store.deleteDispatches(ctx, ids[host]); err != nil {
				log.Printf("log audit routine summary of %s: %v", host, err)
				return
			}
		}
		if len(list) < 5000 {
			return
		}
	}
}

func boolInt(on bool) int {
	if on {
		return 1
	}
	return 0
}

// DispatchUnchecked is a command sent before its host's Agent kept a
// ledger: there is nothing to compare it with.
const DispatchUnchecked = "unchecked"

// PurgeSettledDispatches removes matched and unchecked commands sent before
// a time; missing ones stay for the full retention.
func (s *SQLStore) PurgeSettledDispatches(ctx context.Context, before time.Time) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM log_audit_dispatch WHERE state IN (?, ?) AND sent_at < ?`, DispatchMatched, DispatchUnchecked, stamp(before))
	return err
}
