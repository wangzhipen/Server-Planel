package hosts

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pgxRepository struct {
	pool *pgxpool.Pool
}

// NewPGXRepository accesses the hosts table directly via pgxpool with native
// boolean/timestamptz types and LOWER(name) ordering (bypassing compatdb).
func NewPGXRepository(pool *pgxpool.Pool, fallback *sql.DB) Repository {
	if pool == nil {
		return NewPostgresRepository(fallback)
	}
	return &pgxRepository{pool: pool}
}

func NewPGXService(pool *pgxpool.Pool, fallback *sql.DB) *Service {
	if pool == nil {
		return NewPostgresService(fallback)
	}
	return NewService(&pgxRepository{pool: pool})
}

func NewPGXAccessResolver(pool *pgxpool.Pool, fallback *sql.DB) *AccessResolver {
	if pool == nil {
		return NewPostgresAccessResolver(fallback)
	}
	return &AccessResolver{
		repository: &pgxRepository{pool: pool},
		levels:     sqlGrantLevel(fallback, func(n int) string { return "$" + strconv.Itoa(n) }),
		access: func(userID, hostID string) (bool, error) {
			ctx := context.Background()
			var value int
			err := pool.QueryRow(ctx, `SELECT 1 FROM user_host_permissions WHERE user_id=$1 AND host_id=$2`, userID, hostID).Scan(&value)
			if err == nil {
				return true, nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return false, err
			}
			err = pool.QueryRow(ctx, `SELECT 1 FROM user_host_group_permissions g JOIN host_group_bindings b ON b.group_id=g.group_id WHERE g.user_id=$1 AND b.host_id=$2 LIMIT 1`, userID, hostID).Scan(&value)
			if err == nil {
				return true, nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return false, err
			}
			err = pool.QueryRow(ctx, `SELECT 1 FROM user_host_access WHERE user_id=$1 AND host_id=$2`, userID, hostID).Scan(&value)
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return err == nil, err
		},
	}
}

func (r *pgxRepository) List() ([]Host, error) {
	rows, err := r.pool.Query(context.Background(), `SELECT id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at FROM hosts ORDER BY LOWER(name),id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	output := []Host{}
	for rows.Next() {
		var host Host
		var credentialID *string
		if err = rows.Scan(&host.ID, &host.Name, &host.Address, &host.SSHPort, &host.RDPPort, &host.OS, &host.Environment, &host.MonitorType, &host.ConnectionMode, &credentialID, &host.Enabled, &host.CreatedAt, &host.UpdatedAt); err != nil {
			return nil, err
		}
		if credentialID != nil {
			host.CredentialID = *credentialID
		}
		output = append(output, host)
	}
	return output, rows.Err()
}

func (r *pgxRepository) Get(id string) (Host, error) {
	var host Host
	var credentialID *string
	err := r.pool.QueryRow(context.Background(), `SELECT id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at FROM hosts WHERE id=$1`, id).
		Scan(&host.ID, &host.Name, &host.Address, &host.SSHPort, &host.RDPPort, &host.OS, &host.Environment, &host.MonitorType, &host.ConnectionMode, &credentialID, &host.Enabled, &host.CreatedAt, &host.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Host{}, sql.ErrNoRows
	}
	if err != nil {
		return Host{}, err
	}
	if credentialID != nil {
		host.CredentialID = *credentialID
	}
	return host, nil
}

func (r *pgxRepository) Create(ctx context.Context, host Host) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		host.ID, host.Name, host.Address, host.SSHPort, host.RDPPort, host.OS, host.Environment, host.MonitorType, host.ConnectionMode, nullIfEmpty(host.CredentialID), host.Enabled, host.CreatedAt.UTC(), host.UpdatedAt.UTC())
	return err
}

func (r *pgxRepository) Update(ctx context.Context, host Host) error {
	tag, err := r.pool.Exec(ctx, `UPDATE hosts SET name=$1,address=$2,ssh_port=$3,rdp_port=$4,os=$5,environment=$6,monitor_type=$7,connection_mode=$8,credential_id=$9,enabled=$10,updated_at=$11 WHERE id=$12`,
		host.Name, host.Address, host.SSHPort, host.RDPPort, host.OS, host.Environment, host.MonitorType, host.ConnectionMode, nullIfEmpty(host.CredentialID), host.Enabled, host.UpdatedAt.UTC(), host.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrDenied
	}
	return nil
}

func (r *pgxRepository) Delete(ctx context.Context, id string) error {
	if r == nil || r.pool == nil {
		return ErrDenied
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, statement := range []string{
		`DELETE FROM agent_assets WHERE agent_id IN (SELECT agent_id FROM agents WHERE host_id=$1)`,
		`DELETE FROM agents WHERE host_id=$1`,
		`DELETE FROM user_host_access WHERE host_id=$1`,
		`DELETE FROM user_host_permissions WHERE host_id=$1`,
	} {
		if _, err = tx.Exec(ctx, statement, id); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `DELETE FROM hosts WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrDenied
	}
	return tx.Commit(ctx)
}
