package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
	"github.com/go-webauthn/webauthn/webauthn"
)

// PostgreSQL side of passkeys (tables user_passkeys and
// user_passkey_handles in internal/migration/postgres_schema.sql). The user
// handle a passkey carries is random, not the account ID.

func (s *postgresStore) passkeyHandle(ctx context.Context, userID string, create bool) ([]byte, error) {
	var handle string
	err := s.database.QueryRowContext(ctx, `SELECT handle FROM user_passkey_handles WHERE user_id=$1`, userID).Scan(&handle)
	if errors.Is(err, sql.ErrNoRows) && create {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		if _, err := s.database.ExecContext(ctx, `INSERT INTO user_passkey_handles(user_id,handle) VALUES ($1,$2) ON CONFLICT (user_id) DO NOTHING`, userID, base64.RawURLEncoding.EncodeToString(raw)); err != nil {
			return nil, err
		}
		err = s.database.QueryRowContext(ctx, `SELECT handle FROM user_passkey_handles WHERE user_id=$1`, userID).Scan(&handle)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return base64.RawURLEncoding.DecodeString(handle)
}

func (s *postgresStore) passkeyOwner(ctx context.Context, handle []byte) (string, error) {
	var userID string
	err := s.database.QueryRowContext(ctx, `SELECT h.user_id FROM user_passkey_handles h JOIN users u ON u.id=h.user_id WHERE h.handle=$1 AND u.deleted_at IS NULL`, base64.RawURLEncoding.EncodeToString(handle)).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrPasskeyFailed
	}
	return userID, err
}

func (s *postgresStore) listPasskeys(ctx context.Context, userID string) ([]storedPasskey, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT id,name,credential,created_at,last_used_at FROM user_passkeys WHERE user_id=$1 ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []storedPasskey{}
	for rows.Next() {
		var item storedPasskey
		var credential string
		var used dbtime.Time
		if err := rows.Scan(&item.ID, &item.Name, &credential, dbtime.Into{Target: &item.CreatedAt}, &used); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(credential), &item.Credential); err != nil {
			continue
		}
		if used.Valid {
			item.LastUsedAt = used.Time
		}
		item.Synced = item.Credential.Flags.BackupEligible
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *postgresStore) addPasskey(ctx context.Context, userID string, item storedPasskey) error {
	credential, err := json.Marshal(item.Credential)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `INSERT INTO user_passkeys(id,user_id,name,credential,created_at) VALUES ($1,$2,$3,$4,$5)`, item.ID, userID, item.Name, string(credential), item.CreatedAt.UTC())
	return err
}

func (s *postgresStore) renamePasskey(ctx context.Context, userID, id, name string) (bool, error) {
	result, err := s.database.ExecContext(ctx, `UPDATE user_passkeys SET name=$3 WHERE user_id=$1 AND id=$2`, userID, id, name)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *postgresStore) deletePasskey(ctx context.Context, userID, id string) (bool, error) {
	result, err := s.database.ExecContext(ctx, `DELETE FROM user_passkeys WHERE user_id=$1 AND id=$2`, userID, id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *postgresStore) usePasskey(ctx context.Context, id string, credential webauthn.Credential, now time.Time) error {
	data, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `UPDATE user_passkeys SET credential=$2,last_used_at=$3 WHERE id=$1`, id, string(data), now.UTC())
	return err
}

func (s *postgresStore) clearPasskeys(ctx context.Context, userID string) error {
	_, err := s.database.ExecContext(ctx, `DELETE FROM user_passkeys WHERE user_id=$1`, userID)
	return err
}
