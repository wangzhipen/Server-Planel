package auth

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/scrypt"
)

type postgresStore struct {
	*sqliteStore
	pool *pgxpool.Pool
}

// NewPostgresStore keeps auth on PostgreSQL while preserving the service
// contract. PostgreSQL stores lifecycle timestamps as NULL instead of the
// empty strings used by the historical SQLite adapter.
func NewPostgresStore(database *sql.DB) Store {
	return &postgresStore{sqliteStore: &sqliteStore{database: database}}
}

// NewPGXStore runs hot per-request session and user lookups directly on
// pgxpool (bypassing the SQLite->PG compatibility rewrite bridge) while
// keeping less frequent admin flows on the shared database handle.
func NewPGXStore(pool *pgxpool.Pool, database *sql.DB) Store {
	return &postgresStore{sqliteStore: &sqliteStore{database: database}, pool: pool}
}

func (s *postgresStore) Session(ctx context.Context, token string) (Session, error) {
	if s.pool != nil {
		var session Session
		var selected *string
		err := s.pool.QueryRow(ctx, `SELECT token_hash,user_id,selected_host_id,expires_at FROM sessions WHERE token_hash=$1`, token).
			Scan(&session.Token, &session.UserID, &selected, &session.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, sql.ErrNoRows
		}
		if err != nil {
			return Session{}, err
		}
		if selected != nil {
			session.SelectedHostID = *selected
		}
		return session, nil
	}
	var session Session
	var selected sql.NullString
	var expiry string
	err := s.database.QueryRowContext(ctx, `SELECT token_hash,user_id,selected_host_id,expires_at FROM sessions WHERE token_hash=$1`, token).
		Scan(&session.Token, &session.UserID, &selected, &expiry)
	if err != nil {
		return Session{}, err
	}
	session.SelectedHostID = selected.String
	session.ExpiresAt, err = time.Parse(time.RFC3339Nano, expiry)
	return session, err
}

func (s *postgresStore) DeleteSession(ctx context.Context, token string) error {
	if s.pool != nil {
		_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1`, token)
		return err
	}
	_, err := s.database.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=$1`, token)
	return err
}

func (s *postgresStore) SelectHost(ctx context.Context, token, hostID string) error {
	if s.pool != nil {
		tag, err := s.pool.Exec(ctx, `UPDATE sessions SET selected_host_id=$1 WHERE token_hash=$2`, nilIfEmpty(hostID), token)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("session does not exist")
		}
		return nil
	}
	result, err := s.database.ExecContext(ctx, `UPDATE sessions SET selected_host_id=$1 WHERE token_hash=$2`, nilIfEmpty(hostID), token)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return errors.New("session does not exist")
	}
	return nil
}

// PurgeExpiredSessions removes sessions that can no longer authenticate.
func (s *postgresStore) PurgeExpiredSessions(ctx context.Context) (int64, error) {
	result, err := s.database.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < CURRENT_TIMESTAMP`)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *postgresStore) Authenticate(ctx context.Context, username, password string) (User, error) {
	var user User
	var salt, hash, status string
	var enabled, resetRequired, resetValid, expired bool
	err := s.database.QueryRowContext(ctx, `SELECT id,username,role,password_salt,password_hash,enabled,status,password_reset_required,COALESCE(password_reset_expires_at > CURRENT_TIMESTAMP,false),COALESCE(expires_at <= CURRENT_TIMESTAMP,false) FROM users WHERE LOWER(username)=LOWER($1) AND deleted_at IS NULL`, username).Scan(&user.ID, &user.Username, &user.Role, &salt, &hash, &enabled, &status, &resetRequired, &resetValid, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUnauthorized
	}
	if err != nil {
		return User{}, err
	}
	if !enabled || status != "active" || expired {
		return User{}, ErrUnauthorized
	}
	if resetRequired && !resetValid {
		return User{}, ErrUnauthorized
	}
	saltBytes, err := base64.StdEncoding.DecodeString(salt)
	if err != nil {
		return User{}, ErrUnauthorized
	}
	derived, err := scrypt.Key([]byte(password), saltBytes, 16384, 8, 1, 64)
	if err != nil {
		return User{}, err
	}
	expected, err := base64.StdEncoding.DecodeString(hash)
	if err != nil || subtle.ConstantTimeCompare(derived, expected) != 1 {
		return User{}, ErrUnauthorized
	}
	if resetRequired {
		result, updateErr := s.database.ExecContext(ctx, `UPDATE users SET password_reset_expires_at=NULL,updated_at=$1 WHERE id=$2 AND password_reset_required=true AND password_reset_expires_at > CURRENT_TIMESTAMP`, time.Now().UTC(), user.ID)
		if updateErr != nil {
			return User{}, updateErr
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return User{}, ErrUnauthorized
		}
	}
	user.Enabled = true
	return user, nil
}

func (s *postgresStore) CreateUser(ctx context.Context, user User) error {
	salt, hash, err := hashPassword(user.Password)
	if err != nil {
		return err
	}
	if _, err := s.database.ExecContext(ctx, `UPDATE users SET username=username || '~deleted~' || substr(md5(id),1,10) WHERE LOWER(username)=LOWER($1) AND deleted_at IS NOT NULL`, user.Username); err != nil {
		return err
	}
	// Bootstrap ids are derived from the name; a deleted account may still
	// hold that id, so give the new account a distinct one.
	var taken bool
	if err := s.database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND deleted_at IS NOT NULL)`, user.ID).Scan(&taken); err != nil {
		return err
	}
	if taken {
		user.ID += ":" + tokenKey(nowISO())[:10]
	}
	result, err := s.database.ExecContext(ctx, `INSERT INTO users (id,username,role,password_salt,password_hash,enabled,status,last_login_at,deleted_at,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,'active',NULL,NULL,$7,$7) ON CONFLICT(username) DO NOTHING`, user.ID, user.Username, user.Role, salt, hash, user.Enabled, time.Now().UTC())
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserExists
	}
	return nil
}

func (s *postgresStore) User(ctx context.Context, id string) (User, error) {
	var user User
	if s.pool != nil {
		err := s.pool.QueryRow(ctx, `SELECT id,username,role,enabled FROM users WHERE id=$1 AND deleted_at IS NULL AND status='active' AND (expires_at IS NULL OR expires_at > CURRENT_TIMESTAMP)`, id).Scan(&user.ID, &user.Username, &user.Role, &user.Enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, sql.ErrNoRows
		}
		if err != nil {
			return User{}, err
		}
		return user, nil
	}
	err := s.database.QueryRowContext(ctx, `SELECT id,username,role,enabled FROM users WHERE id=$1 AND deleted_at IS NULL AND status='active' AND (expires_at IS NULL OR expires_at > CURRENT_TIMESTAMP)`, id).Scan(&user.ID, &user.Username, &user.Role, &user.Enabled)
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (s *postgresStore) UserByUsername(ctx context.Context, username string) (User, error) {
	var user User
	err := s.database.QueryRowContext(ctx, `SELECT id,username,role,enabled FROM users WHERE LOWER(username)=LOWER($1) AND deleted_at IS NULL`, username).Scan(&user.ID, &user.Username, &user.Role, &user.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUnauthorized
	}
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (s *postgresStore) listUsers(ctx context.Context) ([]ManagedUser, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT u.id,u.username,u.role,u.status,COALESCE(u.last_login_at::text,''),COALESCE(u.created_at::text,''),
 u.display_name,u.email,u.note,u.totp_enabled,u.must_change_password,CASE WHEN u.locked_until > CURRENT_TIMESTAMP THEN u.locked_until::text ELSE '' END,
 (SELECT COUNT(*) FROM user_host_permissions p WHERE p.user_id=u.id),
 COALESCE((SELECT string_agg(g.group_id, ',' ORDER BY g.created_at) FROM user_host_group_permissions g WHERE g.user_id=u.id),''),
 (SELECT COUNT(*) FROM sessions x WHERE x.user_id=u.id AND x.expires_at > CURRENT_TIMESTAMP),
 u.expires_at,u.email_verified_at IS NOT NULL
 FROM users u WHERE u.deleted_at IS NULL ORDER BY u.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ManagedUser{}
	for rows.Next() {
		var user ManagedUser
		var groups string
		var expires dbtime.Time
		if err := rows.Scan(&user.ID, &user.Username, &user.Role, &user.Status, &user.LastLoginAt, &user.CreatedAt, &user.DisplayName, &user.Email, &user.Note, &user.MFAEnabled, &user.MustChangePassword, &user.LockedUntil, &user.HostCount, &groups, &user.SessionCount, &expires, &user.EmailVerified); err != nil {
			return nil, err
		}
		if expires.Valid {
			user.ExpiresAt = expires.Time.UTC().Format(time.RFC3339)
		}
		user.GroupIDs = []string{}
		if groups != "" {
			user.GroupIDs = strings.Split(groups, ",")
		}
		result = append(result, user)
	}
	return result, rows.Err()
}

func validUsername(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func (s *postgresStore) createUserManaged(ctx context.Context, username, password, role string) (ManagedUser, error) {
	username = strings.TrimSpace(username)
	if !validUsername(username) || password == "" {
		return ManagedUser{}, fmt.Errorf("%w: valid username (1-64 chars) and password are required", ErrInvalidUserInput)
	}
	if !validRole(role) {
		return ManagedUser{}, fmt.Errorf("%w: role must be admin, member, readonly or auditor", ErrInvalidUserInput)
	}
	salt, hash, err := hashPassword(password)
	if err != nil {
		return ManagedUser{}, err
	}
	id := "user:" + tokenKey(username+nowISO())
	now := time.Now().UTC()
	// Deleted accounts keep their row for audit history; move a deleted
	// holder of this name aside so the name can be used again.
	if _, err := s.database.ExecContext(ctx, `UPDATE users SET username=username || '~deleted~' || substr(md5(id),1,10) WHERE LOWER(username)=LOWER($1) AND deleted_at IS NOT NULL`, username); err != nil {
		return ManagedUser{}, err
	}
	_, err = s.database.ExecContext(ctx, `INSERT INTO users (id,username,role,password_salt,password_hash,enabled,status,last_login_at,deleted_at,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,true,'active',NULL,NULL,$6,$6)`, id, username, role, salt, hash, now)
	if err != nil {
		return ManagedUser{}, ErrUserExists
	}
	return ManagedUser{ID: id, Username: username, Role: role, Status: "active", CreatedAt: now.Format(time.RFC3339Nano)}, nil
}

func (s *postgresStore) countActiveAdmins(ctx context.Context) (int, error) {
	var count int
	err := s.database.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin' AND enabled=true AND status='active' AND deleted_at IS NULL`).Scan(&count)
	return count, err
}

func (s *postgresStore) updateUser(ctx context.Context, id, role, status string) (ManagedUser, error) {
	tx, err := s.beginUserWrite(ctx, true)
	if err != nil {
		return ManagedUser{}, err
	}
	defer tx.Rollback()

	var current ManagedUser
	var enabled bool
	err = tx.QueryRowContext(ctx, `SELECT id,username,role,status,COALESCE(last_login_at::text,''),COALESCE(created_at::text,''),enabled FROM users WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&current.ID, &current.Username, &current.Role, &current.Status, &current.LastLoginAt, &current.CreatedAt, &enabled)
	if err != nil {
		return ManagedUser{}, ErrUserNotFound
	}
	newRole, newStatus := current.Role, current.Status
	if role != "" {
		if !validRole(role) {
			return ManagedUser{}, fmt.Errorf("%w: role must be admin, member, readonly or auditor", ErrInvalidUserInput)
		}
		newRole = role
	}
	if status != "" {
		if status != "active" && status != "disabled" {
			return ManagedUser{}, fmt.Errorf("%w: status must be active or disabled", ErrInvalidUserInput)
		}
		newStatus = status
	}
	if current.Role == "admin" && (newRole != "admin" || newStatus != "active") {
		var count int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin' AND enabled=true AND status='active' AND deleted_at IS NULL`).Scan(&count)
		if err != nil {
			return ManagedUser{}, err
		}
		if count <= 1 {
			return ManagedUser{}, ErrLastAdmin
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role=$1,status=$2,enabled=$3,updated_at=$4,expires_at=CASE WHEN $1='admin' THEN NULL ELSE expires_at END WHERE id=$5 AND deleted_at IS NULL`, newRole, newStatus, newStatus == "active", time.Now().UTC(), id); err != nil {
		return ManagedUser{}, err
	}
	if newStatus != "active" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1`, id); err != nil {
			return ManagedUser{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ManagedUser{}, err
	}
	current.Role, current.Status = newRole, newStatus
	return current, nil
}

func (s *postgresStore) setPassword(ctx context.Context, id, password string) error {
	if password == "" {
		return fmt.Errorf("%w: password is required", ErrInvalidUserInput)
	}
	salt, hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	result, err := s.database.ExecContext(ctx, `UPDATE users SET password_salt=$1,password_hash=$2,password_reset_required=false,password_reset_expires_at=NULL,password_changed_at=$3,failed_login_count=0,locked_until=NULL,updated_at=$3 WHERE id=$4 AND deleted_at IS NULL`, salt, hash, now, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserNotFound
	}
	_, _ = s.database.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1`, id)
	return nil
}

func (s *postgresStore) resetAdminPassword(ctx context.Context, id, password, expiresAt string) (ManagedUser, error) {
	if password == "" || expiresAt == "" {
		return ManagedUser{}, fmt.Errorf("%w: password and expiry are required", ErrInvalidUserInput)
	}
	salt, hash, err := hashPassword(password)
	if err != nil {
		return ManagedUser{}, err
	}
	result, err := s.database.ExecContext(ctx, `UPDATE users SET password_salt=$1,password_hash=$2,password_reset_required=true,password_reset_expires_at=$3,updated_at=$4 WHERE id=$5 AND role='admin' AND enabled=true AND status='active' AND deleted_at IS NULL`, salt, hash, expiresAt, time.Now().UTC(), id)
	if err != nil {
		return ManagedUser{}, err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ManagedUser{}, ErrUserNotFound
	}
	var user ManagedUser
	err = s.database.QueryRowContext(ctx, `SELECT id,username,role,status,COALESCE(last_login_at::text,''),COALESCE(created_at::text,'') FROM users WHERE id=$1`, id).Scan(&user.ID, &user.Username, &user.Role, &user.Status, &user.LastLoginAt, &user.CreatedAt)
	if err != nil {
		return ManagedUser{}, ErrUserNotFound
	}
	return user, nil
}

func (s *postgresStore) softDeleteUser(ctx context.Context, id string) error {
	tx, err := s.beginUserWrite(ctx, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var role, status string
	var enabled bool
	if err = tx.QueryRowContext(ctx, `SELECT role,status,enabled FROM users WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&role, &status, &enabled); err != nil {
		return ErrUserNotFound
	}
	if role == "admin" && enabled && status == "active" {
		var count int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin' AND enabled=true AND status='active' AND deleted_at IS NULL`).Scan(&count)
		if err != nil {
			return err
		}
		if count <= 1 {
			return ErrLastAdmin
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET deleted_at=$1,enabled=false,updated_at=$1 WHERE id=$2`, time.Now().UTC(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *postgresStore) touchLogin(ctx context.Context, id string) error {
	_, err := s.database.ExecContext(ctx, `UPDATE users SET last_login_at=$1 WHERE id=$2`, time.Now().UTC(), id)
	return err
}
