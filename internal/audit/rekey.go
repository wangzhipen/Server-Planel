package audit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// RekeyPostgres re-signs the PostgreSQL audit chain from oldKey to newKey
// inside tx, for a master key rotation. The chain must verify with oldKey
// first; the retention anchor is kept, every record after it gets new
// links. It returns how many records were re-signed.
func RekeyPostgres(ctx context.Context, tx *sql.Tx, oldKey, newKey []byte) (int, error) {
	return rekeyChain(ctx, tx, postgresDialect, oldKey, newKey)
}

func rekeyChain(ctx context.Context, tx *sql.Tx, dialect chainDialect, oldKey, newKey []byte) (int, error) {
	if len(oldKey) == 0 || len(newKey) == 0 {
		return 0, errors.New("both chain keys are required")
	}
	if err := ensureChainHead(ctx, tx); err != nil {
		return 0, err
	}
	var headSeq, prunedSeq int64
	var headHash, prunedHash string
	head := `SELECT seq,hash,pruned_seq,pruned_hash FROM audit_chain WHERE id=1`
	if dialect.postgres {
		head += " FOR UPDATE"
	}
	if err := tx.QueryRowContext(ctx, head).Scan(&headSeq, &headHash, &prunedSeq, &prunedHash); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, dialect.query(`SELECT id,user_id,username,role,action,COALESCE(host_id,''),target,outcome,message,COALESCE(provider_id,''),COALESCE(model,''),`+
		dialect.timeColumn("started_at")+`,`+dialect.timeColumn("completed_at")+`,`+dialect.timeColumn("created_at")+
		`,chain_seq,prev_hash,row_hash FROM audit_events WHERE chain_seq IS NOT NULL AND chain_seq > ? ORDER BY chain_seq`), prunedSeq)
	if err != nil {
		return 0, err
	}
	type link struct {
		seq        int64
		prev, hash string
	}
	var updates []link
	expected, oldPrevious, newPrevious := prunedSeq+1, prunedHash, prunedHash
	for rows.Next() {
		var event Event
		var started, completed, created sql.NullString
		var seq int64
		var prev, hash string
		if err := rows.Scan(&event.ID, &event.UserID, &event.Username, &event.Role, &event.Action, &event.HostID, &event.Target, &event.Outcome, &event.Message, &event.ProviderID, &event.Model, &started, &completed, &created, &seq, &prev, &hash); err != nil {
			rows.Close()
			return 0, err
		}
		if event.StartedAt, err = dialect.parseTime(started); err == nil {
			event.CompletedAt, err = dialect.parseTime(completed)
		}
		createdAt, createErr := dialect.parseTime(created)
		if err != nil || createErr != nil || createdAt == nil {
			rows.Close()
			return 0, fmt.Errorf("audit record %d: a stored time can't be read", seq)
		}
		event.CreatedAt = *createdAt
		if seq != expected || prev != oldPrevious || chainHash(oldKey, seq, prev, event) != hash {
			rows.Close()
			return 0, fmt.Errorf("the audit chain does not verify at record %d; it is left as it is", seq)
		}
		next := chainHash(newKey, seq, newPrevious, event)
		updates = append(updates, link{seq: seq, prev: newPrevious, hash: next})
		expected, oldPrevious, newPrevious = seq+1, hash, next
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if expected-1 != headSeq || oldPrevious != headHash {
		return 0, errors.New("the audit records and the chain head disagree; the chain is left as it is")
	}
	for _, item := range updates {
		if _, err := tx.ExecContext(ctx, dialect.query(`UPDATE audit_events SET prev_hash=?, row_hash=? WHERE chain_seq=?`), item.prev, item.hash, item.seq); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, dialect.query(`UPDATE audit_chain SET hash=? WHERE id=1`), newPrevious); err != nil {
		return 0, err
	}
	return len(updates), nil
}
