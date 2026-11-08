package audit

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type postgresStore struct{ database *sql.DB }

func NewPostgresStore(db *sql.DB) Store { return &postgresStore{database: db} }

func (s *postgresStore) Record(ctx context.Context, event Event) error {
	if s == nil || s.database == nil {
		return errors.New("audit store is unavailable")
	}
	_, err := s.database.ExecContext(ctx, `INSERT INTO audit_events
		(id,user_id,username,role,action,host_id,target,outcome,message,provider_id,model,started_at,completed_at,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		event.ID, event.UserID, event.Username, event.Role, event.Action,
		nullIfEmpty(event.HostID), event.Target, event.Outcome, event.Message,
		nullIfEmpty(event.ProviderID), nullIfEmpty(event.Model), nullableTimeValue(event.StartedAt),
		nullableTimeValue(event.CompletedAt), event.CreatedAt.UTC())
	return err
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
	rows, err := s.database.QueryContext(ctx, `SELECT id FROM audit_events WHERE created_at < $1 ORDER BY created_at ASC,id ASC LIMIT $2`, cutoff, batchSize)
	if err != nil {
		return report, err
	}
	ids := make([]string, 0, batchSize)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return report, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return report, err
	}
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		result, err := tx.ExecContext(ctx, `DELETE FROM audit_events WHERE id=$1 AND created_at < $2`, id, cutoff)
		if err != nil {
			return report, err
		}
		if affected, _ := result.RowsAffected(); affected > 0 {
			report.Deleted += int(affected)
		}
	}
	if err := tx.Commit(); err != nil {
		return report, err
	}
	return report, nil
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
