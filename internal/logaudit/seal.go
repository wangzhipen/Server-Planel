package logaudit

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Head is the newest link of a host's chain (the anchor when every event
// was removed by retention).
func (s *SQLStore) Head(ctx context.Context, hostID string) (int64, string, error) {
	if err := s.ensure(ctx); err != nil {
		return 0, "", err
	}
	var seq int64
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT chain_seq, hash FROM log_audit_events WHERE host_id = ? ORDER BY chain_seq DESC LIMIT 1`, hostID).Scan(&seq, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRowContext(ctx, `SELECT chain_seq, hash FROM log_audit_anchors WHERE host_id = ?`, hostID).Scan(&seq, &hash)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "", nil
		}
	}
	return seq, hash, err
}

// HashAt is the stored hash of one link of a host's chain. found is false
// when retention removed it (it is older than the anchor).
func (s *SQLStore) HashAt(ctx context.Context, hostID string, seq int64) (string, bool, error) {
	if err := s.ensure(ctx); err != nil {
		return "", false, err
	}
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT hash FROM log_audit_events WHERE host_id = ? AND chain_seq = ?`, hostID, seq).Scan(&hash)
	if err == nil {
		return hash, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	var anchor int64
	err = s.db.QueryRowContext(ctx, `SELECT chain_seq, hash FROM log_audit_anchors WHERE host_id = ?`, hostID).Scan(&anchor, &hash)
	if err == nil && anchor == seq {
		return hash, true, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	return "", false, nil
}

// CountKindsByHost counts a kind of event per host since a moment (ledger
// mismatches, gaps and cleared logs for the audit health card).
func (s *SQLStore) CountKindsByHost(ctx context.Context, since time.Time, kinds ...string) (map[string]int, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	out := map[string]int{}
	if len(kinds) == 0 {
		return out, nil
	}
	args := []any{stamp(since)}
	marks := ""
	for index, kind := range kinds {
		if index > 0 {
			marks += ", "
		}
		marks += "?"
		args = append(args, kind)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT host_id, COUNT(*) FROM log_audit_events WHERE at >= ? AND kind IN (`+marks+`) GROUP BY host_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host string
		var count int
		if err = rows.Scan(&host, &count); err != nil {
			return nil, err
		}
		out[host] = count
	}
	return out, rows.Err()
}

// EventsAfter returns up to limit events received after a moment, oldest
// first, for the export to SIEMs (cursor: received_at then id).
func (s *SQLStore) EventsAfter(ctx context.Context, after time.Time, afterID string, limit int) ([]Event, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM log_audit_events WHERE received_at > ? OR (received_at = ? AND id > ?) ORDER BY received_at, id LIMIT ?`, stamp(after), stamp(after), afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}
