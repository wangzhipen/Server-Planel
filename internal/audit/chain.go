package audit

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The audit log is a hash chain (delivery plan 1.9). Each record stores its
// place in the chain, the previous record's hash and its own:
//
//	hash = HMAC-SHA256(key, [seq, previous hash, every stored field])
//
// The key is derived from the panel's encryption key, so someone who can
// write the database but not read the panel's environment file can't
// rebuild the chain after changing a record. Editing, inserting or deleting
// a record breaks it; deleting the newest records shows against the chain
// head; retention moves a recorded anchor forward instead of leaving a gap.
// Records written before the chain existed are counted as unchained.

const chainContext = "server-panel audit chain v1"

// ChainKey derives the chain key from PANEL_CREDENTIAL_ENCRYPTION_KEY (base64
// of 32 bytes). Without one the chain is plain SHA-256: it still catches
// edits, but not by someone who rebuilds the whole chain.
func ChainKey(encoded string) []byte {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(raw) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, raw)
	mac.Write([]byte(chainContext))
	return mac.Sum(nil)
}

// chainDialect hides what differs between PostgreSQL and SQLite.
type chainDialect struct {
	postgres bool
	// lock serializes chain writers where the database can't (SQLite).
	lock *sync.Mutex
}

func (d chainDialect) query(text string) string {
	if d.postgres {
		return dollarPlaceholders(text)
	}
	return text
}

func (d chainDialect) timeValue(value time.Time) any {
	if d.postgres {
		return value.UTC()
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func (d chainDialect) optionalTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return d.timeValue(*value)
}

// timeColumn reads a time column as text both dialects can parse back.
func (d chainDialect) timeColumn(column string) string {
	if d.postgres {
		return "(ROUND(EXTRACT(EPOCH FROM " + column + ")*1000000)::bigint)::text"
	}
	return column
}

func (d chainDialect) parseTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid || value.String == "" {
		return nil, nil
	}
	if d.postgres {
		micros, err := strconv.ParseInt(value.String, 10, 64)
		if err != nil {
			return nil, err
		}
		parsed := time.UnixMicro(micros).UTC()
		return &parsed, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value.String)
	if err != nil {
		return nil, err
	}
	parsed = parsed.UTC()
	return &parsed, nil
}

func micros(value *time.Time) string {
	if value == nil {
		return ""
	}
	return strconv.FormatInt(value.UnixMicro(), 10)
}

// chainHash is the record's hash; every field as stored takes part.
func chainHash(key []byte, seq int64, previous string, event Event) string {
	created := event.CreatedAt
	fields := []string{strconv.FormatInt(seq, 10), previous, event.ID, event.UserID, event.Username, event.Role, event.Action, event.HostID, event.Target, event.Outcome, event.Message, event.ProviderID, event.Model, micros(event.StartedAt), micros(event.CompletedAt), micros(&created)}
	raw, _ := json.Marshal(fields)
	mac := hmac.New(sha256.New, key)
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

// truncate keeps what both databases store exactly: microseconds, UTC.
func truncate(event Event) Event {
	event.CreatedAt = event.CreatedAt.UTC().Truncate(time.Microsecond)
	if event.StartedAt != nil {
		value := event.StartedAt.UTC().Truncate(time.Microsecond)
		event.StartedAt = &value
	}
	if event.CompletedAt != nil {
		value := event.CompletedAt.UTC().Truncate(time.Microsecond)
		event.CompletedAt = &value
	}
	return event
}

func ensureChainHead(ctx context.Context, execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}) error {
	_, err := execer.ExecContext(ctx, `INSERT INTO audit_chain (id,seq,hash,pruned_seq,pruned_hash) VALUES (1,0,'',0,'') ON CONFLICT (id) DO NOTHING`)
	return err
}

// recordChained appends one event to the chain in one transaction.
func recordChained(ctx context.Context, database *sql.DB, dialect chainDialect, key []byte, event Event) error {
	if database == nil {
		return errors.New("audit store is unavailable")
	}
	event = truncate(event)
	if dialect.lock != nil {
		dialect.lock.Lock()
		defer dialect.lock.Unlock()
	}
	if err := ensureChainHead(ctx, database); err != nil {
		return err
	}
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	head := `SELECT seq,hash FROM audit_chain WHERE id=1`
	if dialect.postgres {
		head += " FOR UPDATE"
	}
	var seq int64
	var previous string
	if err := tx.QueryRowContext(ctx, head).Scan(&seq, &previous); err != nil {
		return err
	}
	seq++
	hash := chainHash(key, seq, previous, event)
	if _, err := tx.ExecContext(ctx, dialect.query(`INSERT INTO audit_events
		(id,user_id,username,role,action,host_id,target,outcome,message,provider_id,model,started_at,completed_at,created_at,chain_seq,prev_hash,row_hash)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		event.ID, event.UserID, event.Username, event.Role, event.Action, nullIfEmpty(event.HostID), event.Target, event.Outcome, event.Message,
		nullIfEmpty(event.ProviderID), nullIfEmpty(event.Model), dialect.optionalTime(event.StartedAt), dialect.optionalTime(event.CompletedAt), dialect.timeValue(event.CreatedAt),
		seq, previous, hash); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, dialect.query(`UPDATE audit_chain SET seq=?, hash=? WHERE id=1`), seq, hash); err != nil {
		return err
	}
	return tx.Commit()
}

// pruneChained deletes the chain's oldest records up to and including the
// newest one older than cutoff, at most limit of them, and moves the anchor
// to the last one deleted, so what remains still verifies. Unchained records
// older than cutoff go too.
func pruneChained(ctx context.Context, database *sql.DB, dialect chainDialect, cutoff time.Time, limit int) (int, error) {
	if dialect.lock != nil {
		dialect.lock.Lock()
		defer dialect.lock.Unlock()
	}
	if err := ensureChainHead(ctx, database); err != nil {
		return 0, err
	}
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	head := `SELECT pruned_seq FROM audit_chain WHERE id=1`
	if dialect.postgres {
		head += " FOR UPDATE"
	}
	var prunedSeq int64
	if err := tx.QueryRowContext(ctx, head).Scan(&prunedSeq); err != nil {
		return 0, err
	}
	deleted := 0
	var through sql.NullInt64
	if err := tx.QueryRowContext(ctx, dialect.query(`SELECT MAX(chain_seq) FROM audit_events WHERE chain_seq IS NOT NULL AND chain_seq <= ? AND created_at < ?`), prunedSeq+int64(limit), dialect.timeValue(cutoff)).Scan(&through); err != nil {
		return 0, err
	}
	if through.Valid {
		var hash string
		if err := tx.QueryRowContext(ctx, dialect.query(`SELECT row_hash FROM audit_events WHERE chain_seq=?`), through.Int64).Scan(&hash); err != nil {
			return 0, err
		}
		result, err := tx.ExecContext(ctx, dialect.query(`DELETE FROM audit_events WHERE chain_seq IS NOT NULL AND chain_seq <= ?`), through.Int64)
		if err != nil {
			return 0, err
		}
		affected, _ := result.RowsAffected()
		deleted += int(affected)
		if _, err := tx.ExecContext(ctx, dialect.query(`UPDATE audit_chain SET pruned_seq=?, pruned_hash=? WHERE id=1`), through.Int64, hash); err != nil {
			return 0, err
		}
	}
	if deleted < limit {
		result, err := tx.ExecContext(ctx, dialect.query(`DELETE FROM audit_events WHERE id IN (SELECT id FROM audit_events WHERE chain_seq IS NULL AND created_at < ? ORDER BY created_at LIMIT ?)`), dialect.timeValue(cutoff), limit-deleted)
		if err != nil {
			return 0, err
		}
		affected, _ := result.RowsAffected()
		deleted += int(affected)
	}
	return deleted, tx.Commit()
}

// Verification is the result of checking the whole chain.
type Verification struct {
	Intact    bool      `json:"intact"`
	Checked   int       `json:"checked"`
	FirstSeq  int64     `json:"firstSeq,omitempty"`
	LastSeq   int64     `json:"lastSeq,omitempty"`
	Unchained int       `json:"unchained"`
	BrokenAt  int64     `json:"brokenAt,omitempty"`
	BrokenID  string    `json:"brokenId,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

func (v *Verification) broken(seq int64, id, reason string) Verification {
	v.Intact, v.BrokenAt, v.BrokenID, v.Reason = false, seq, id, reason
	return *v
}

// verifyChain walks the chain from the retention anchor to the head.
func verifyChain(ctx context.Context, database *sql.DB, dialect chainDialect, key []byte) (Verification, error) {
	result := Verification{Intact: true, CheckedAt: time.Now().UTC()}
	if database == nil {
		return result, errors.New("audit store is unavailable")
	}
	if err := ensureChainHead(ctx, database); err != nil {
		return result, err
	}
	var headSeq, prunedSeq int64
	var headHash, prunedHash string
	if err := database.QueryRowContext(ctx, `SELECT seq,hash,pruned_seq,pruned_hash FROM audit_chain WHERE id=1`).Scan(&headSeq, &headHash, &prunedSeq, &prunedHash); err != nil {
		return result, err
	}
	if err := database.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE chain_seq IS NULL`).Scan(&result.Unchained); err != nil {
		return result, err
	}
	expected, previous := prunedSeq+1, prunedHash
	query := dialect.query(`SELECT id,user_id,username,role,action,COALESCE(host_id,''),target,outcome,message,COALESCE(provider_id,''),COALESCE(model,''),` +
		dialect.timeColumn("started_at") + `,` + dialect.timeColumn("completed_at") + `,` + dialect.timeColumn("created_at") +
		`,chain_seq,prev_hash,row_hash FROM audit_events WHERE chain_seq IS NOT NULL AND chain_seq >= ? ORDER BY chain_seq LIMIT 1000`)
	for {
		rows, err := database.QueryContext(ctx, query, expected)
		if err != nil {
			return result, err
		}
		count := 0
		for rows.Next() {
			count++
			var event Event
			var started, completed, created sql.NullString
			var seq int64
			var prev, hash string
			if err := rows.Scan(&event.ID, &event.UserID, &event.Username, &event.Role, &event.Action, &event.HostID, &event.Target, &event.Outcome, &event.Message, &event.ProviderID, &event.Model, &started, &completed, &created, &seq, &prev, &hash); err != nil {
				rows.Close()
				return result, err
			}
			if event.StartedAt, err = dialect.parseTime(started); err == nil {
				event.CompletedAt, err = dialect.parseTime(completed)
			}
			createdAt, createErr := dialect.parseTime(created)
			if err != nil || createErr != nil || createdAt == nil {
				rows.Close()
				return result.broken(seq, event.ID, "a stored time can't be read"), nil
			}
			event.CreatedAt = *createdAt
			switch {
			case seq != expected:
				rows.Close()
				return result.broken(expected, event.ID, fmt.Sprintf("records %d to %d are missing", expected, seq-1)), nil
			case prev != previous:
				rows.Close()
				return result.broken(seq, event.ID, "the link to the previous record does not match"), nil
			case !hmac.Equal([]byte(chainHash(key, seq, prev, event)), []byte(hash)):
				rows.Close()
				return result.broken(seq, event.ID, "the record was changed after it was written"), nil
			}
			if result.FirstSeq == 0 {
				result.FirstSeq = seq
			}
			result.LastSeq, result.Checked = seq, result.Checked+1
			expected, previous = seq+1, hash
		}
		if err := rows.Close(); err != nil {
			return result, err
		}
		if count < 1000 {
			break
		}
	}
	if expected-1 != headSeq || previous != headHash {
		return result.broken(expected, "", fmt.Sprintf("the records and the chain head disagree (newest records deleted?): the records end at %d, the head says %d", expected-1, headSeq)), nil
	}
	return result, nil
}
