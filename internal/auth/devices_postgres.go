package auth

import (
	"context"
	"time"
)

// PostgreSQL side of known devices (table user_known_devices in
// internal/migration/postgres_schema.sql).

func (s *postgresStore) touchDevice(ctx context.Context, userID, key string, now, cutoff time.Time) (bool, bool, error) {
	if _, err := s.database.ExecContext(ctx, `DELETE FROM user_known_devices WHERE user_id=$1 AND last_seen<$2`, userID, cutoff); err != nil {
		return false, false, err
	}
	var hadOthers bool
	if err := s.database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM user_known_devices WHERE user_id=$1 AND device_key<>$2)`, userID, key).Scan(&hadOthers); err != nil {
		return false, false, err
	}
	var inserted bool
	err := s.database.QueryRowContext(ctx, `INSERT INTO user_known_devices(user_id,device_key,first_seen,last_seen) VALUES ($1,$2,$3,$3)
ON CONFLICT (user_id,device_key) DO UPDATE SET last_seen=EXCLUDED.last_seen RETURNING (xmax=0)`, userID, key, now).Scan(&inserted)
	if err != nil {
		return false, false, err
	}
	return inserted, hadOthers, nil
}
