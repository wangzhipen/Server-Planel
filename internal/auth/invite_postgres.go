package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
)

// PostgreSQL side of invitations (table user_invites in
// internal/migration/postgres_schema.sql).

const inviteColumns = `i.id,i.email,i.role,i.level,i.host_ids,i.created_by,COALESCE(c.username,''),i.created_at,i.expires_at,i.used_at,COALESCE(i.used_by,''),i.revoked_at`

type inviteScanner interface{ Scan(...any) error }

func scanInvite(row inviteScanner) (Invite, error) {
	var invite Invite
	var hosts string
	var used, revoked dbtime.Time
	if err := row.Scan(&invite.ID, &invite.Email, &invite.Role, &invite.Level, &hosts, &invite.CreatedBy, &invite.CreatorName, dbtime.Into{Target: &invite.CreatedAt}, dbtime.Into{Target: &invite.ExpiresAt}, &used, &invite.UsedBy, &revoked); err != nil {
		return Invite{}, err
	}
	_ = json.Unmarshal([]byte(hosts), &invite.HostIDs)
	if used.Valid {
		invite.UsedAt = used.Time
	}
	if revoked.Valid {
		invite.RevokedAt = revoked.Time
	}
	return invite, nil
}

func (s *postgresStore) createInvite(ctx context.Context, invite Invite, tokenHash string) error {
	hosts, err := json.Marshal(invite.HostIDs)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `INSERT INTO user_invites(id,token_hash,email,role,level,host_ids,created_by,created_at,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		invite.ID, tokenHash, invite.Email, invite.Role, invite.Level, string(hosts), invite.CreatedBy, invite.CreatedAt.UTC(), invite.ExpiresAt.UTC())
	return err
}

func (s *postgresStore) listInvites(ctx context.Context) ([]Invite, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT `+inviteColumns+` FROM user_invites i LEFT JOIN users c ON c.id=i.created_by ORDER BY i.created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Invite{}
	for rows.Next() {
		invite, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, invite)
	}
	return items, rows.Err()
}

func (s *postgresStore) revokeInvite(ctx context.Context, id string, now time.Time) (bool, error) {
	result, err := s.database.ExecContext(ctx, `UPDATE user_invites SET revoked_at=$2 WHERE id=$1 AND used_at IS NULL AND revoked_at IS NULL AND claimed_at IS NULL`, id, now.UTC())
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *postgresStore) inviteByToken(ctx context.Context, tokenHash string, now time.Time) (Invite, error) {
	invite, err := scanInvite(s.database.QueryRowContext(ctx, `SELECT `+inviteColumns+` FROM user_invites i LEFT JOIN users c ON c.id=i.created_by
WHERE i.token_hash=$1 AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.claimed_at IS NULL AND i.expires_at>$2`, tokenHash, now.UTC()))
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrInviteToken
	}
	return invite, err
}

// claimInvite marks a live link as being used, in one statement, so only
// one request can go on to make the account.
func (s *postgresStore) claimInvite(ctx context.Context, tokenHash string, now time.Time) (Invite, error) {
	var id string
	err := s.database.QueryRowContext(ctx, `UPDATE user_invites SET claimed_at=$2 WHERE token_hash=$1 AND used_at IS NULL AND revoked_at IS NULL AND claimed_at IS NULL AND expires_at>$2 RETURNING id`, tokenHash, now.UTC()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrInviteToken
	}
	if err != nil {
		return Invite{}, err
	}
	invite, err := scanInvite(s.database.QueryRowContext(ctx, `SELECT `+inviteColumns+` FROM user_invites i LEFT JOIN users c ON c.id=i.created_by WHERE i.id=$1`, id))
	if err != nil {
		_ = s.releaseInvite(ctx, id)
	}
	return invite, err
}

func (s *postgresStore) releaseInvite(ctx context.Context, id string) error {
	_, err := s.database.ExecContext(ctx, `UPDATE user_invites SET claimed_at=NULL WHERE id=$1 AND used_at IS NULL`, id)
	return err
}

func (s *postgresStore) finishInvite(ctx context.Context, id, userID string) error {
	_, err := s.database.ExecContext(ctx, `UPDATE user_invites SET used_at=COALESCE(claimed_at,now()),used_by=$2 WHERE id=$1 AND used_at IS NULL`, id, userID)
	return err
}

func (s *postgresStore) markEmailVerified(ctx context.Context, userID, email string, now time.Time) error {
	_, err := s.database.ExecContext(ctx, `UPDATE users SET email=$2,email_verified_at=$3,updated_at=$3 WHERE id=$1 AND deleted_at IS NULL`, userID, email, now.UTC())
	return err
}
