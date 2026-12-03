package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// PostgreSQL side of outside identities (table user_identities in
// internal/migration/postgres_schema.sql). An account has at most one link:
// the first provider that signs it in owns it.

func (s *postgresStore) identityOwner(ctx context.Context, provider, subject string) (string, error) {
	var userID string
	err := s.database.QueryRowContext(ctx, `SELECT i.user_id FROM user_identities i JOIN users u ON u.id=i.user_id WHERE i.provider=$1 AND i.subject=$2 AND u.deleted_at IS NULL`, provider, subject).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return userID, err
}

func (s *postgresStore) linkIdentity(ctx context.Context, provider, subject, userID string, now time.Time) error {
	// A link left by a deleted account is taken over by the new one.
	_, err := s.database.ExecContext(ctx, `INSERT INTO user_identities(provider,subject,user_id,created_at,last_login_at) VALUES ($1,$2,$3,$4,$4)
ON CONFLICT (provider,subject) DO UPDATE SET user_id=EXCLUDED.user_id, created_at=EXCLUDED.created_at, last_login_at=EXCLUDED.last_login_at
WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.id=user_identities.user_id AND u.deleted_at IS NULL)`, provider, subject, userID, now.UTC())
	if err != nil {
		return err
	}
	owner, err := s.identityOwner(ctx, provider, subject)
	if err != nil {
		return err
	}
	if owner != userID {
		return ErrSSOConflict
	}
	return nil
}

func (s *postgresStore) touchIdentity(ctx context.Context, provider, subject string, now time.Time) error {
	_, err := s.database.ExecContext(ctx, `UPDATE user_identities SET last_login_at=$3 WHERE provider=$1 AND subject=$2`, provider, subject, now.UTC())
	return err
}

func (s *postgresStore) userProvider(ctx context.Context, userID string) (string, error) {
	var provider string
	err := s.database.QueryRowContext(ctx, `SELECT provider FROM user_identities WHERE user_id=$1 ORDER BY created_at LIMIT 1`, userID).Scan(&provider)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return provider, err
}

func (s *postgresStore) identityProviders(ctx context.Context) (map[string]string, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT user_id,provider FROM user_identities ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var userID, provider string
		if err := rows.Scan(&userID, &provider); err != nil {
			return nil, err
		}
		if _, seen := result[userID]; !seen {
			result[userID] = provider
		}
	}
	return result, rows.Err()
}

func (s *postgresStore) unlinkUser(ctx context.Context, userID string) error {
	_, err := s.database.ExecContext(ctx, `DELETE FROM user_identities WHERE user_id=$1`, userID)
	return err
}
