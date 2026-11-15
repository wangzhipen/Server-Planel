package auth

import (
	"context"
	"time"
)

// PostgreSQL side of recovery codes: one row per unused code, deleted when
// it is used, so a code cannot be used twice even by two requests at once.

func (s *postgresStore) replaceRecoveryCodes(ctx context.Context, id string, hashes []string) error {
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id=$1`, id); err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, hash := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_recovery_codes(user_id,code_hash,created_at) VALUES ($1,$2,$3)`, id, hash, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *postgresStore) consumeRecoveryCode(ctx context.Context, id, hash string) (bool, error) {
	result, err := s.database.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id=$1 AND code_hash=$2`, id, hash)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *postgresStore) recoveryCodesLeft(ctx context.Context, id string) (int, error) {
	var count int
	err := s.database.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id=$1`, id).Scan(&count)
	return count, err
}
