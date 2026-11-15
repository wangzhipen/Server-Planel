package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// PostgreSQL side of password reset links. The columns come from the
// idempotent ALTERs in internal/migration/postgres_schema.sql.

// findResetAccount matches a username or a verified address
// without regard to case; a username wins over someone else's address.
func (s *postgresStore) findResetAccount(ctx context.Context, login string) (ResetAccount, bool, error) {
	var account ResetAccount
	err := s.database.QueryRowContext(ctx, `SELECT id,username,role,email,mail_language,email_verified_at IS NOT NULL FROM users
WHERE deleted_at IS NULL AND enabled AND status='active' AND (LOWER(username)=LOWER($1) OR (LOWER(email)=LOWER($1) AND email_verified_at IS NOT NULL))
ORDER BY (LOWER(username)=LOWER($1)) DESC LIMIT 1`, login).Scan(&account.ID, &account.Username, &account.Role, &account.Email, &account.Language, &account.Verified)
	if errors.Is(err, sql.ErrNoRows) {
		return ResetAccount{}, false, nil
	}
	if err != nil {
		return ResetAccount{}, false, err
	}
	return account, true, nil
}

func (s *postgresStore) setResetToken(ctx context.Context, id, hash string, expires time.Time) error {
	result, err := s.database.ExecContext(ctx, `UPDATE users SET reset_token_hash=$1,reset_token_expires_at=$2 WHERE id=$3 AND deleted_at IS NULL`, hash, expires.UTC(), id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserNotFound
	}
	return nil
}

func (s *postgresStore) resetTokenOwner(ctx context.Context, hash string, now time.Time) (string, error) {
	var id string
	err := s.database.QueryRowContext(ctx, `SELECT id FROM users WHERE reset_token_hash=$1 AND reset_token_hash<>'' AND reset_token_expires_at>$2 AND deleted_at IS NULL AND enabled`, hash, now.UTC()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrResetToken
	}
	return id, err
}

// consumeResetToken clears a live link in one statement, so two submits
// at once cannot both use it.
func (s *postgresStore) consumeResetToken(ctx context.Context, id, hash string, now time.Time) (bool, error) {
	result, err := s.database.ExecContext(ctx, `UPDATE users SET reset_token_hash='',reset_token_expires_at=NULL WHERE id=$1 AND reset_token_hash=$2 AND reset_token_hash<>'' AND reset_token_expires_at>$3 AND deleted_at IS NULL`, id, hash, now.UTC())
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
