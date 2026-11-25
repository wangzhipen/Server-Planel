package auth

import (
	"context"
	"errors"
	"fmt"
)

// The durable SQLite store implements userManager. These methods enforce the
// v4.2 rules: soft delete, last-admin protection, and no password material in
// any projection.

func (s *sqliteStore) listUsers(ctx context.Context) ([]ManagedUser, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT id, username, role, status, last_login_at, created_at FROM users WHERE deleted_at = '' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ManagedUser{}
	for rows.Next() {
		var u ManagedUser
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.Status, &u.LastLoginAt, &u.CreatedAt); err != nil {
			continue
		}
		out = append(out, u)
	}
	return out, nil
}

func (s *sqliteStore) createUserManaged(ctx context.Context, username, password, role string) (ManagedUser, error) {
	if username == "" || password == "" {
		return ManagedUser{}, errors.New("username and password are required")
	}
	if !validRole(role) {
		return ManagedUser{}, errors.New("role must be admin, member, readonly or auditor")
	}
	salt, hash, err := hashPassword(password)
	if err != nil {
		return ManagedUser{}, err
	}
	id := "user:" + tokenKey(username+nowISO())
	now := nowISO()
	_, err = s.database.ExecContext(ctx, `INSERT INTO users (id, username, role, password_salt, password_hash, enabled, status, last_login_at, deleted_at, created_at, updated_at)
VALUES (?,?,?,?,?,1,'active','','',?,?)`, id, username, role, salt, hash, now, now)
	if err != nil {
		return ManagedUser{}, ErrUserExists
	}
	return ManagedUser{ID: id, Username: username, Role: role, Status: "active", CreatedAt: now}, nil
}

func (s *sqliteStore) countActiveAdmins(ctx context.Context) (int, error) {
	var count int
	err := s.database.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin' AND enabled=1 AND status='active' AND deleted_at=''`).Scan(&count)
	return count, err
}

func (s *sqliteStore) updateUser(ctx context.Context, id, role, status string) (ManagedUser, error) {
	tx, err := s.beginUserWrite(ctx, false)
	if err != nil {
		return ManagedUser{}, err
	}
	defer tx.Rollback()

	var current ManagedUser
	var enabled int
	err = tx.QueryRowContext(ctx, `SELECT id, username, role, status, last_login_at, created_at, enabled FROM users WHERE id=? AND deleted_at=''`, id).
		Scan(&current.ID, &current.Username, &current.Role, &current.Status, &current.LastLoginAt, &current.CreatedAt, &enabled)
	if err != nil {
		return ManagedUser{}, ErrUserNotFound
	}
	newRole, newStatus := current.Role, current.Status
	if role != "" {
		if !validRole(role) {
			return ManagedUser{}, errors.New("role must be admin, member, readonly or auditor")
		}
		newRole = role
	}
	if status != "" {
		if status != "active" && status != "disabled" {
			return ManagedUser{}, fmt.Errorf("%w: status must be active or disabled", ErrInvalidUserInput)
		}
		newStatus = status
	}
	// Last-admin protection on demotion or disable.
	if current.Role == "admin" && (newRole != "admin" || newStatus != "active") {
		var count int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin' AND enabled=1 AND status='active' AND deleted_at=''`).Scan(&count)
		if err != nil {
			return ManagedUser{}, err
		}
		if count <= 1 {
			return ManagedUser{}, ErrLastAdmin
		}
	}
	enabledFlag := 1
	if newStatus != "active" {
		enabledFlag = 0
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role=?, status=?, enabled=?, updated_at=? WHERE id=?`, newRole, newStatus, enabledFlag, nowISO(), id); err != nil {
		return ManagedUser{}, err
	}
	if newStatus != "active" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, id); err != nil {
			return ManagedUser{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ManagedUser{}, err
	}
	current.Role, current.Status = newRole, newStatus
	return current, nil
}

func (s *sqliteStore) setPassword(ctx context.Context, id, password string) error {
	if password == "" {
		return errors.New("password is required")
	}
	salt, hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	result, err := s.database.ExecContext(ctx, `UPDATE users SET password_salt=?, password_hash=?, password_reset_required=0, password_reset_expires_at='', updated_at=? WHERE id=? AND deleted_at=''`, salt, hash, nowISO(), id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrUserNotFound
	}
	return nil
}

func (s *sqliteStore) resetAdminPassword(ctx context.Context, id, password, expiresAt string) (ManagedUser, error) {
	if password == "" || expiresAt == "" {
		return ManagedUser{}, errors.New("password and expiry are required")
	}
	salt, hash, err := hashPassword(password)
	if err != nil {
		return ManagedUser{}, err
	}
	now := nowISO()
	result, err := s.database.ExecContext(ctx, `UPDATE users SET password_salt=?, password_hash=?, password_reset_required=1, password_reset_expires_at=?, updated_at=? WHERE id=? AND role='admin' AND enabled=1 AND status='active' AND deleted_at=''`, salt, hash, expiresAt, now, id)
	if err != nil {
		return ManagedUser{}, err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ManagedUser{}, ErrUserNotFound
	}
	var user ManagedUser
	err = s.database.QueryRowContext(ctx, `SELECT id, username, role, status, last_login_at, created_at FROM users WHERE id=?`, id).
		Scan(&user.ID, &user.Username, &user.Role, &user.Status, &user.LastLoginAt, &user.CreatedAt)
	if err != nil {
		return ManagedUser{}, ErrUserNotFound
	}
	return user, nil
}

func (s *sqliteStore) softDeleteUser(ctx context.Context, id string) error {
	tx, err := s.beginUserWrite(ctx, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var role string
	var enabled int
	var status string
	err = tx.QueryRowContext(ctx, `SELECT role, status, enabled FROM users WHERE id=? AND deleted_at=''`, id).Scan(&role, &status, &enabled)
	if err != nil {
		return ErrUserNotFound
	}
	if role == "admin" && enabled == 1 && status == "active" {
		var count int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin' AND enabled=1 AND status='active' AND deleted_at=''`).Scan(&count)
		if err != nil {
			return err
		}
		if count <= 1 {
			return ErrLastAdmin
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET deleted_at=?, enabled=0, updated_at=? WHERE id=?`, nowISO(), nowISO(), id); err != nil {
		return err
	}
	// Invalidate all sessions for the deleted user.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *sqliteStore) grantHost(ctx context.Context, userID, hostID string) error {
	_, err := s.database.ExecContext(ctx, `INSERT OR IGNORE INTO user_host_permissions (user_id, host_id, created_at) VALUES (?,?,?)`, userID, hostID, nowISO())
	return err
}

func (s *sqliteStore) revokeHost(ctx context.Context, userID, hostID string) error {
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Remove the migration source too: otherwise fallback or the next
	// legacy-grant migration would restore the access just revoked.
	for _, table := range []string{"user_host_access", "user_host_permissions"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE user_id=? AND host_id=?", userID, hostID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *sqliteStore) listUserHosts(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT host_id FROM user_host_permissions WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var hostID string
		if err := rows.Scan(&hostID); err != nil {
			continue
		}
		out = append(out, hostID)
	}
	return out, nil
}

func (s *sqliteStore) touchLogin(ctx context.Context, id string) error {
	_, err := s.database.ExecContext(ctx, `UPDATE users SET last_login_at=? WHERE id=?`, nowISO(), id)
	return err
}
