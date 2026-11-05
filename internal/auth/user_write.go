package auth

import (
	"context"
	"database/sql"
)

// Serialize every change that can remove an administrator before reading its
// current state. The lock belongs to the database transaction, not a Service
// instance, so two processes cannot both remove the last administrators.
func (s *sqliteStore) beginUserWrite(ctx context.Context, postgres bool) (*sql.Tx, error) {
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	statement := "UPDATE users SET id=id WHERE 0"
	if postgres {
		statement = "SELECT pg_advisory_xact_lock(1397772621)"
	}
	if _, err := tx.ExecContext(ctx, statement); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}
