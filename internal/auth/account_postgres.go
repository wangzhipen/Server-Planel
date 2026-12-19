package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
)

// PostgreSQL implementation of accountStore. The columns are created by the
// idempotent ALTERs in internal/migration/postgres_schema.sql.

func (s *postgresStore) loginState(ctx context.Context, username string) (string, time.Time, bool, error) {
	var id string
	var locked sql.NullString
	err := s.database.QueryRowContext(ctx, `SELECT id,locked_until FROM users WHERE LOWER(username)=LOWER($1) AND deleted_at IS NULL`, username).Scan(&id, &locked)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, err
	}
	return id, parseStamp(locked), true, nil
}

func (s *postgresStore) recordLoginFailure(ctx context.Context, id string, max int, lock time.Duration) (bool, error) {
	var count int
	err := s.database.QueryRowContext(ctx, `UPDATE users SET failed_login_count=failed_login_count+1 WHERE id=$1 RETURNING failed_login_count`, id).Scan(&count)
	if err != nil {
		return false, err
	}
	if max > 0 && count >= max {
		_, err = s.database.ExecContext(ctx, `UPDATE users SET locked_until=$1,failed_login_count=0 WHERE id=$2`, time.Now().UTC().Add(lock), id)
		return err == nil, err
	}
	return false, nil
}

func (s *postgresStore) clearLoginFailures(ctx context.Context, id string) error {
	_, err := s.database.ExecContext(ctx, `UPDATE users SET failed_login_count=0,locked_until=NULL WHERE id=$1 AND (failed_login_count<>0 OR locked_until IS NOT NULL)`, id)
	return err
}

func (s *postgresStore) unlock(ctx context.Context, id string) error {
	result, err := s.database.ExecContext(ctx, `UPDATE users SET failed_login_count=0,locked_until=NULL WHERE id=$1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserNotFound
	}
	return nil
}

func (s *postgresStore) accountFlags(ctx context.Context, id string) (accountFlags, error) {
	var flags accountFlags
	var changed, created, lastLogin sql.NullString
	err := s.database.QueryRowContext(ctx, `SELECT username,role,must_change_password,password_changed_at,created_at,totp_enabled,totp_secret,last_login_at,display_name,email FROM users WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&flags.Username, &flags.Role, &flags.MustChangePassword, &changed, &created, &flags.MFAEnabled, &flags.SealedTOTP, &lastLogin, &flags.DisplayName, &flags.Email)
	if err != nil {
		return accountFlags{}, err
	}
	flags.PasswordChangedAt = parseStamp(changed)
	if !changed.Valid {
		flags.PasswordChangedAt = parseStamp(created)
	}
	flags.LastLoginAt = parseStamp(lastLogin)
	flags.CreatedAt = parseStamp(created)
	return flags, nil
}

// sessionUserWithFlags loads the session, active user, and account policy flags
// in a single PostgreSQL JOIN, cutting 3 sequential queries per request to 1.
func (s *postgresStore) sessionUserWithFlags(ctx context.Context, tokenHash string) (Session, User, accountFlags, error) {
	var (
		session Session
		user    User
		flags   accountFlags
		expires dbtime.Time
		changed sql.NullString
		created sql.NullString
	)
	err := s.database.QueryRowContext(ctx, `
		SELECT s.user_id, s.expires_at,
		       u.id, u.username, u.role, u.enabled,
		       u.must_change_password, u.password_changed_at, u.created_at, u.totp_enabled
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
		  AND u.deleted_at IS NULL
		  AND u.status = 'active'
		  AND (u.expires_at IS NULL OR u.expires_at > CURRENT_TIMESTAMP)`, tokenHash).
		Scan(&session.UserID, &expires, &user.ID, &user.Username, &user.Role, &user.Enabled,
			&flags.MustChangePassword, &changed, &created, &flags.MFAEnabled)
	if err != nil {
		return Session{}, User{}, accountFlags{}, err
	}
	if expires.Valid {
		session.ExpiresAt = expires.Time.UTC()
	}
	flags.Username = user.Username
	flags.Role = user.Role
	flags.PasswordChangedAt = parseStamp(changed)
	if !changed.Valid {
		flags.PasswordChangedAt = parseStamp(created)
	}
	return session, user, flags, nil
}

func (s *postgresStore) setMustChangePassword(ctx context.Context, id string, value bool) error {
	_, err := s.database.ExecContext(ctx, `UPDATE users SET must_change_password=$1,updated_at=$2 WHERE id=$3 AND deleted_at IS NULL`, value, time.Now().UTC(), id)
	return err
}

func (s *postgresStore) setPasswordChecked(ctx context.Context, id, password string, mustChange bool) error {
	salt, hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	result, err := s.database.ExecContext(ctx, `UPDATE users SET password_salt=$1,password_hash=$2,password_reset_required=false,password_reset_expires_at=NULL,must_change_password=$3,password_changed_at=$4,failed_login_count=0,locked_until=NULL,updated_at=$4 WHERE id=$5 AND deleted_at IS NULL`, salt, hash, mustChange, now, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserNotFound
	}
	return nil
}

func (s *postgresStore) updateProfile(ctx context.Context, id string, update UserProfileUpdate) error {
	sets, args := []string{}, []any{}
	add := func(column string, value *string) {
		if value != nil {
			args = append(args, *value)
			sets = append(sets, fmt.Sprintf("%s=$%d", column, len(args)))
		}
	}
	add("display_name", update.DisplayName)
	add("email", update.Email)
	if update.Email != nil {
		// An address set by someone else is not verified until its owner
		// opens a link sent to it; the same address keeps its state.
		sets = append(sets, fmt.Sprintf("email_verified_at=CASE WHEN LOWER(email)=LOWER($%d) THEN email_verified_at ELSE NULL END", len(args)))
	}
	add("note", update.Note)
	if update.ExpiresAt != nil {
		if strings.TrimSpace(*update.ExpiresAt) == "" {
			sets = append(sets, "expires_at=NULL")
		} else {
			at, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(*update.ExpiresAt))
			if parseErr != nil {
				return fmt.Errorf("%w: expiry must be a date and time", ErrInvalidUserInput)
			}
			args = append(args, at.UTC())
			sets = append(sets, fmt.Sprintf("expires_at=$%d", len(args)))
		}
	}
	if update.MustChangePassword != nil {
		args = append(args, *update.MustChangePassword)
		sets = append(sets, fmt.Sprintf("must_change_password=$%d", len(args)))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, time.Now().UTC(), id)
	query := fmt.Sprintf(`UPDATE users SET %s,updated_at=$%d WHERE id=$%d AND deleted_at IS NULL`, strings.Join(sets, ","), len(args)-1, len(args))
	result, err := s.database.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserNotFound
	}
	return nil
}

func (s *postgresStore) setTOTP(ctx context.Context, id, sealed string, enabled bool) error {
	result, err := s.database.ExecContext(ctx, `UPDATE users SET totp_secret=$1,totp_enabled=$2,updated_at=$3 WHERE id=$4 AND deleted_at IS NULL`, sealed, enabled, time.Now().UTC(), id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserNotFound
	}
	return nil
}

func (s *postgresStore) CreateSession(ctx context.Context, session Session) error {
	return s.createSessionWithMeta(ctx, session, "", "")
}

func (s *postgresStore) createSessionWithMeta(ctx context.Context, session Session, clientIP, userAgent string) error {
	now := time.Now().UTC()
	if s.pool != nil {
		_, err := s.pool.Exec(ctx, `INSERT INTO sessions (token_hash,user_id,selected_host_id,expires_at,created_at,client_ip,user_agent,last_seen_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$5)`, session.Token, session.UserID, nilIfEmpty(session.SelectedHostID), session.ExpiresAt.UTC(), now, clientIP, userAgent)
		return err
	}
	_, err := s.database.ExecContext(ctx, `INSERT INTO sessions (token_hash,user_id,selected_host_id,expires_at,created_at,client_ip,user_agent,last_seen_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$5)`, session.Token, session.UserID, nilIfEmpty(session.SelectedHostID), session.ExpiresAt.UTC(), now, clientIP, userAgent)
	return err
}

func (s *postgresStore) listSessions(ctx context.Context, userID string) ([]sessionRow, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT token_hash,client_ip,user_agent,created_at,expires_at,last_seen_at FROM sessions WHERE user_id=$1 AND expires_at > CURRENT_TIMESTAMP ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sessionRow{}
	for rows.Next() {
		var row sessionRow
		var created, expires, seen sql.NullString
		if err := rows.Scan(&row.TokenHash, &row.ClientIP, &row.UserAgent, &created, &expires, &seen); err != nil {
			return nil, err
		}
		row.CreatedAt, row.ExpiresAt, row.LastSeen = parseStamp(created), parseStamp(expires), parseStamp(seen)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *postgresStore) deleteSessions(ctx context.Context, userID string, tokenHashes []string, all bool, keep string) (int, error) {
	var result sql.Result
	var err error
	if all {
		result, err = s.database.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1 AND token_hash<>$2`, userID, keep)
	} else {
		total := 0
		for _, hash := range tokenHashes {
			result, err = s.database.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1 AND token_hash=$2`, userID, hash)
			if err != nil {
				return total, err
			}
			n, _ := result.RowsAffected()
			total += int(n)
		}
		return total, nil
	}
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return int(n), nil
}

func (s *postgresStore) touchSession(ctx context.Context, tokenHash string, at, expiresAt time.Time) error {
	// Activity extends the idle timeout, but never past MaxSessionLifetime
	// from sign-in: a session in daily use still ends and asks again.
	_, err := s.database.ExecContext(ctx, `UPDATE sessions SET last_seen_at=$1, expires_at=LEAST(GREATEST(expires_at,$3), created_at + $4::interval) WHERE token_hash=$2 AND expires_at>$1`, at.UTC(), tokenHash, expiresAt.UTC(), sessionLifetimeInterval())
	return err
}

func (s *postgresStore) loginHistory(ctx context.Context, id, username string, limit int) ([]LoginEvent, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT created_at,action,outcome,target,message FROM audit_events WHERE action IN ('auth.login','auth.logout','auth.mfa') AND (user_id=$1 OR (user_id='unknown' AND LOWER(username)=LOWER($2))) ORDER BY created_at DESC LIMIT $3`, id, username, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LoginEvent{}
	for rows.Next() {
		var event LoginEvent
		var at sql.NullString
		if err := rows.Scan(&at, &event.Action, &event.Outcome, &event.ClientIP, &event.Message); err != nil {
			return nil, err
		}
		event.At = parseStamp(at).UTC().Format(time.RFC3339)
		out = append(out, event)
	}
	return out, rows.Err()
}

func (s *postgresStore) userGroups(ctx context.Context, id string) ([]string, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT group_id FROM user_host_group_permissions WHERE user_id=$1 ORDER BY created_at`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var group string
		if err := rows.Scan(&group); err != nil {
			return nil, err
		}
		out = append(out, group)
	}
	return out, rows.Err()
}

func (s *postgresStore) setUserGroups(ctx context.Context, id string, groupIDs []string) error {
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND deleted_at IS NULL)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrUserNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_host_group_permissions WHERE user_id=$1`, id); err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, group := range groupIDs {
		var found bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM host_groups WHERE id=$1)`, group).Scan(&found); err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: unknown host group %s", ErrInvalidUserInput, group)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_host_group_permissions (user_id,group_id,created_at) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, id, group, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// parseStamp reads a timestamp delivered as text by the compat driver (or by
// an explicit ::text cast); unparseable or NULL values become the zero time.
func parseStamp(value sql.NullString) time.Time {
	if !value.Valid || value.String == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07", "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05-07"} {
		if parsed, err := time.Parse(layout, value.String); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

// expireUsers disables temporary accounts whose time has come and signs
// them out; administrators are never temporary.
func (s *postgresStore) expireUsers(ctx context.Context) ([]string, error) {
	rows, err := s.database.QueryContext(ctx, `UPDATE users SET status='disabled',enabled=false,updated_at=$1 WHERE expires_at IS NOT NULL AND expires_at <= $1 AND status='active' AND role<>'admin' AND deleted_at IS NULL RETURNING id,username`, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	expired := []string{}
	ids := []string{}
	for rows.Next() {
		var id, username string
		if err := rows.Scan(&id, &username); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
		expired = append(expired, username)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, err := s.database.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1`, id); err != nil {
			return expired, err
		}
	}
	return expired, nil
}
