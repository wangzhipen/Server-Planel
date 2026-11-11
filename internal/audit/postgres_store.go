package audit

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type postgresStore struct {
	database *sql.DB
	key      []byte
}

func NewPostgresStore(db *sql.DB) Store { return &postgresStore{database: db} }

var postgresDialect = chainDialect{postgres: true}

func (s *postgresStore) setChainKey(key []byte) { s.key = key }

func (s *postgresStore) Record(ctx context.Context, event Event) error {
	if s == nil || s.database == nil {
		return errors.New("audit store is unavailable")
	}
	return recordChained(ctx, s.database, postgresDialect, s.key, event)
}

func (s *postgresStore) Verify(ctx context.Context) (Verification, error) {
	return verifyChain(ctx, s.database, postgresDialect, s.key)
}

func (s *postgresStore) List(ctx context.Context, filter Filter) ([]Event, error) {
	if s == nil || s.database == nil {
		return nil, errors.New("audit store is unavailable")
	}
	query := `SELECT id,user_id,username,role,action,host_id,target,outcome,message,provider_id,model,
		ROUND(EXTRACT(EPOCH FROM started_at)*1000000)::bigint,
		ROUND(EXTRACT(EPOCH FROM completed_at)*1000000)::bigint,
		ROUND(EXTRACT(EPOCH FROM created_at)*1000000)::bigint
		FROM audit_events WHERE TRUE`
	clauses, args := filter.conditions(postgresTime)
	args = append(args, filter.Limit, filter.Offset)
	query = dollarPlaceholders(query + clauses + " ORDER BY created_at DESC LIMIT ? OFFSET ?")
	rows, err := s.database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Event, 0)
	for rows.Next() {
		var event Event
		var hostID, providerID, model sql.NullString
		var startedAt, completedAt sql.NullInt64
		var createdAt int64
		if err := rows.Scan(&event.ID, &event.UserID, &event.Username, &event.Role, &event.Action,
			&hostID, &event.Target, &event.Outcome, &event.Message, &providerID, &model,
			&startedAt, &completedAt, &createdAt); err != nil {
			return nil, err
		}
		event.HostID, event.ProviderID, event.Model = hostID.String, providerID.String, model.String
		if startedAt.Valid {
			value := time.UnixMicro(startedAt.Int64).UTC()
			event.StartedAt = &value
		}
		if completedAt.Valid {
			value := time.UnixMicro(completedAt.Int64).UTC()
			event.CompletedAt = &value
		}
		event.CreatedAt = time.UnixMicro(createdAt).UTC()
		result = append(result, event)
	}
	return result, rows.Err()
}

func (s *postgresStore) Prune(ctx context.Context, cutoff time.Time, batchSize int, dryRun bool) (RetentionReport, error) {
	if s == nil || s.database == nil {
		return RetentionReport{}, errors.New("audit store is unavailable")
	}
	if batchSize <= 0 || batchSize > 1000 {
		batchSize = 100
	}
	cutoff = cutoff.UTC()
	var candidates int
	if err := s.database.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE created_at < $1`, cutoff).Scan(&candidates); err != nil {
		return RetentionReport{}, err
	}
	var oldest sql.NullInt64
	if err := s.database.QueryRowContext(ctx, `SELECT ROUND(EXTRACT(EPOCH FROM MIN(created_at))*1000000)::bigint FROM audit_events`).Scan(&oldest); err != nil {
		return RetentionReport{}, err
	}
	report := RetentionReport{Cutoff: cutoff, Candidates: candidates}
	if oldest.Valid {
		value := time.UnixMicro(oldest.Int64).UTC()
		report.Oldest = &value
	}
	if dryRun || candidates == 0 {
		return report, nil
	}
	deleted, err := pruneChained(ctx, s.database, postgresDialect, cutoff, batchSize)
	report.Deleted = deleted
	return report, err
}

func nullableTimeValue(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return value.UTC()
}

func postgresTime(value time.Time) any { return value.UTC() }

func (s *postgresStore) Summary(ctx context.Context, filter Filter) (Summary, error) {
	if s == nil || s.database == nil {
		return Summary{}, errors.New("audit store is unavailable")
	}
	clauses, args := filter.conditions(postgresTime)
	var summary Summary
	err := s.database.QueryRowContext(ctx, dollarPlaceholders(summarySelect+clauses), args...).Scan(&summary.Total, &summary.Failed, &summary.Logins, &summary.Users, &summary.Hosts, &summary.Changes, &summary.Sensitive)
	return summary, err
}
