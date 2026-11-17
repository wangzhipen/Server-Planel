package logaudit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Rekey re-signs every host chain with a new chain key, inside the caller's
// transaction (panel-admin key rotation). Each chain is first checked with
// the old key: re-signing a chain that was already broken would hide the
// break, so that refuses instead. It returns how many events were re-signed.
func Rekey(ctx context.Context, tx *sql.Tx, oldKey, newKey []byte) (int, error) {
	if len(oldKey) == 0 || len(newKey) == 0 {
		return 0, errors.New("both chain keys are required")
	}
	// The table comes from the PostgreSQL schema, which the runtime applies
	// before this runs, so a missing table is an error, not "nothing to do".
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT host_id FROM log_audit_events`)
	if err != nil {
		return 0, err
	}
	hosts := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		hosts = append(hosts, id)
	}
	rows.Close()
	total := 0
	for _, hostID := range hosts {
		count, err := rekeyHost(ctx, tx, hostID, oldKey, newKey)
		if err != nil {
			return total, err
		}
		total += count
	}
	return total, nil
}

func rekeyHost(ctx context.Context, tx *sql.Tx, hostID string, oldKey, newKey []byte) (int, error) {
	var anchorSeq int64
	var anchorHash string
	err := tx.QueryRowContext(ctx, `SELECT chain_seq, hash FROM log_audit_anchors WHERE host_id = ?`, hostID).Scan(&anchorSeq, &anchorHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+eventColumns+` FROM log_audit_events WHERE host_id = ? ORDER BY chain_seq`, hostID)
	if err != nil {
		return 0, err
	}
	events := []Event{}
	expected, previous := anchorSeq+1, anchorHash
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		if event.ChainSeq != expected || event.PrevHash != previous || hashEvent(oldKey, event) != event.Hash {
			rows.Close()
			return 0, fmt.Errorf("log audit chain of host %s is already broken at %d; not re-signing it", hostID, event.ChainSeq)
		}
		expected, previous = event.ChainSeq+1, event.Hash
		events = append(events, event)
	}
	rows.Close()
	previous = anchorHash
	for _, event := range events {
		event.PrevHash = previous
		event.Hash = hashEvent(newKey, event)
		if _, err := tx.ExecContext(ctx, `UPDATE log_audit_events SET prev_hash = ?, hash = ? WHERE host_id = ? AND chain_seq = ?`, event.PrevHash, event.Hash, hostID, event.ChainSeq); err != nil {
			return 0, err
		}
		previous = event.Hash
	}
	return len(events), nil
}
