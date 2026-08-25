package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"

	"golang.org/x/crypto/scrypt"
)

// NewSQLiteStore is the durable adapter for the V4 users and sessions tables.
func NewSQLiteStore(database *sql.DB) Store { return &sqliteStore{database: database} }

type sqliteStore struct{ database *sql.DB }

func (s *sqliteStore) Authenticate(ctx context.Context, username, password string) (User, error) {
	var user User
	var salt, hash, status, deletedAt, resetExpiresAt string
	var enabled, resetRequired int
	err := s.database.QueryRowContext(ctx, "SELECT id, username, role, password_salt, password_hash, enabled, status, deleted_at, password_reset_required, password_reset_expires_at FROM users WHERE username = ? COLLATE NOCASE", username).Scan(&user.ID, &user.Username, &user.Role, &salt, &hash, &enabled, &status, &deletedAt, &resetRequired, &resetExpiresAt)
	if err != nil || enabled == 0 || deletedAt != "" || status != "active" {
		return User{}, ErrUnauthorized
	}
	// Recovery marker states: 0 is a normal credential, 1 is a pending
	// one-time credential, and 2 is a consumed recovery credential. A normal
	// SetPassword operation clears the marker back to 0.
	if resetRequired == 2 {
		return User{}, ErrUnauthorized
	}
	if resetRequired != 0 {
		expiresAt, parseErr := time.Parse(time.RFC3339Nano, resetExpiresAt)
		if parseErr != nil || !expiresAt.After(time.Now().UTC()) {
			return User{}, ErrUnauthorized
		}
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
	if resetRequired != 0 {
		result, updateErr := s.database.ExecContext(ctx, `UPDATE users SET password_reset_required=2, password_reset_expires_at='', updated_at=? WHERE id=? AND password_reset_required=1`, time.Now().UTC().Format(time.RFC3339Nano), user.ID)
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
func (s *sqliteStore) CreateUser(ctx context.Context, user User) error {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	hash, err := scrypt.Key([]byte(user.Password), salt, 16384, 8, 1, 64)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := s.database.ExecContext(ctx, "INSERT INTO users (id,username,role,password_salt,password_hash,enabled,status,last_login_at,deleted_at,created_at,updated_at) VALUES (?,?,?,?,?,1,'active','','',?,?) ON CONFLICT(username) DO NOTHING", user.ID, user.Username, user.Role, base64.StdEncoding.EncodeToString(salt), base64.StdEncoding.EncodeToString(hash), now, now)
	if err != nil {
		return err
	}
	if created, _ := result.RowsAffected(); created != 1 {
		return ErrUserExists
	}
	return nil
}
func (s *sqliteStore) User(ctx context.Context, id string) (User, error) {
	var user User
	var enabled int
	err := s.database.QueryRowContext(ctx, "SELECT id, username, role, enabled FROM users WHERE id = ?", id).Scan(&user.ID, &user.Username, &user.Role, &enabled)
	if err != nil {
		return User{}, err
	}
	user.Enabled = enabled != 0
	return user, nil
}
func (s *sqliteStore) UserByUsername(ctx context.Context, username string) (User, error) {
	var user User
	var enabled int
	err := s.database.QueryRowContext(ctx, "SELECT id, username, role, enabled FROM users WHERE username = ? COLLATE NOCASE", username).Scan(&user.ID, &user.Username, &user.Role, &enabled)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrUnauthorized
		}
		return User{}, err
	}
	user.Enabled = enabled != 0
	return user, nil
}
func (s *sqliteStore) CreateSession(ctx context.Context, session Session) error {
	_, err := s.database.ExecContext(ctx, "INSERT INTO sessions (token_hash,user_id,selected_host_id,expires_at,created_at) VALUES (?, ?, ?, ?, ?)", session.Token, session.UserID, nilIfEmpty(session.SelectedHostID), session.ExpiresAt.UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
func (s *sqliteStore) Session(ctx context.Context, token string) (Session, error) {
	var session Session
	var selected sql.NullString
	var expiry string
	err := s.database.QueryRowContext(ctx, "SELECT token_hash,user_id,selected_host_id,expires_at FROM sessions WHERE token_hash = ?", token).Scan(&session.Token, &session.UserID, &selected, &expiry)
	if err != nil {
		return Session{}, err
	}
	session.SelectedHostID = selected.String
	session.ExpiresAt, err = time.Parse(time.RFC3339Nano, expiry)
	return session, err
}
func (s *sqliteStore) DeleteSession(ctx context.Context, token string) error {
	_, err := s.database.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", token)
	return err
}
func (s *sqliteStore) SelectHost(ctx context.Context, token, hostID string) error {
	result, err := s.database.ExecContext(ctx, "UPDATE sessions SET selected_host_id = ? WHERE token_hash = ?", nilIfEmpty(hostID), token)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return errors.New("session does not exist")
	}
	return nil
}
func nilIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
