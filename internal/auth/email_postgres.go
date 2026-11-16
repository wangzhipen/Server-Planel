package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
)

// PostgreSQL side of email verification. Columns come from the idempotent
// ALTERs in internal/migration/postgres_schema.sql.

func (s *postgresStore) emailState(ctx context.Context, id string) (EmailState, error) {
	var state EmailState
	var verified, expires dbtime.Time
	err := s.database.QueryRowContext(ctx, `SELECT email,email_verified_at,email_pending,email_token_expires_at,mail_language FROM users WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&state.Email, &verified, &state.Pending, &expires, &state.Language)
	if err != nil {
		return EmailState{}, err
	}
	if verified.Valid {
		state.VerifiedAt = verified.Time
	}
	if expires.Valid {
		state.PendingExpires = expires.Time
	}
	return state, nil
}

func (s *postgresStore) emailTaken(ctx context.Context, email, exceptID string) (bool, error) {
	var taken bool
	err := s.database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE LOWER(email)=LOWER($1) AND email_verified_at IS NOT NULL AND id<>$2 AND deleted_at IS NULL)`, email, exceptID).Scan(&taken)
	return taken, err
}

func (s *postgresStore) setPendingEmail(ctx context.Context, id, email, tokenHash string, expires time.Time) error {
	result, err := s.database.ExecContext(ctx, `UPDATE users SET email_pending=$1,email_token_hash=$2,email_token_expires_at=$3,updated_at=$4 WHERE id=$5 AND deleted_at IS NULL`, email, tokenHash, expires.UTC(), time.Now().UTC(), id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserNotFound
	}
	return nil
}

func (s *postgresStore) clearPendingEmail(ctx context.Context, id string) error {
	_, err := s.database.ExecContext(ctx, `UPDATE users SET email_pending='',email_token_hash='',email_token_expires_at=NULL WHERE id=$1 AND deleted_at IS NULL`, id)
	return err
}

// confirmEmail is one statement: it finds the live token, applies the
// address and clears the token, so a link cannot be used twice even by two
// clicks at once. The old values come from the same row before the update.
func (s *postgresStore) confirmEmail(ctx context.Context, tokenHash string, now time.Time) (EmailChange, error) {
	var change EmailChange
	err := s.database.QueryRowContext(ctx, `UPDATE users u SET email=u.email_pending,email_verified_at=$2,email_pending='',email_token_hash='',email_token_expires_at=NULL,updated_at=$2
FROM (SELECT id,email AS old_email,email_verified_at IS NOT NULL AS old_verified FROM users WHERE email_token_hash=$1 AND email_token_hash<>'' AND deleted_at IS NULL FOR UPDATE) o
WHERE u.id=o.id AND u.email_token_expires_at>$2 AND u.email_pending<>''
 AND NOT EXISTS(SELECT 1 FROM users x WHERE LOWER(x.email)=LOWER(u.email_pending) AND x.email_verified_at IS NOT NULL AND x.id<>u.id AND x.deleted_at IS NULL)
RETURNING u.id,u.username,o.old_email,o.old_verified,u.email,u.mail_language`, tokenHash, now.UTC()).Scan(&change.UserID, &change.Username, &change.OldEmail, &change.OldVerified, &change.NewEmail, &change.Language)
	if errors.Is(err, sql.ErrNoRows) {
		return EmailChange{}, ErrEmailToken
	}
	return change, err
}

func (s *postgresStore) setMailLanguage(ctx context.Context, id, language string) error {
	_, err := s.database.ExecContext(ctx, `UPDATE users SET mail_language=$1 WHERE id=$2 AND deleted_at IS NULL AND mail_language<>$1`, language, id)
	return err
}
