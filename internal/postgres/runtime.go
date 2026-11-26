package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrDatabaseConfigurationRequired = errors.New("DATABASE_CONFIGURATION_REQUIRED")
	ErrDatabaseSchemaMismatch        = errors.New("DATABASE_SCHEMA_MISMATCH")
)

type Runtime struct {
	Pool *pgxpool.Pool
	DB   *sql.DB
}

// OpenRuntime validates, connects and verifies the PostgreSQL database before
// the panel composition root is built. No SQLite fallback is provided.
func OpenRuntime(ctx context.Context, dsn, schemaPath string, allowRemote bool) (*Runtime, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, ErrDatabaseConfigurationRequired
	}
	pool, err := NewPool(ctx, dsn, PoolOptions{MaxConns: 32, AllowRemote: allowRemote})
	if err != nil {
		return nil, err
	}
	closeRuntime := func(e error) (*Runtime, error) {
		pool.Close()
		return nil, e
	}
	var currentUser string
	if err := pool.QueryRow(ctx, "SELECT current_user").Scan(&currentUser); err != nil {
		return closeRuntime(fmt.Errorf("PostgreSQL identity check: %w", err))
	}
	if strings.EqualFold(strings.TrimSpace(currentUser), "postgres") {
		return closeRuntime(ErrSuperuserDenied)
	}
	if _, err := VerifySchema(ctx, pool); err != nil {
		return closeRuntime(fmt.Errorf("%w: %v", ErrDatabaseSchemaMismatch, err))
	}
	db := OpenSQLDB(pool)
	if db == nil {
		return closeRuntime(errors.New("open PostgreSQL SQL compatibility bridge"))
	}
	// Keep sql.DB's max open/idle strictly below pgxpool.MaxConns (32) so
	// stdlib.GetPoolConnector can never starve direct pgxpool callers or
	// deadlock waiting for a connection held idle by sql.DB itself.
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(8)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(2 * time.Minute)
	return &Runtime{Pool: pool, DB: db}, nil
}

func (r *Runtime) Close() {
	if r == nil {
		return
	}
	if r.DB != nil {
		_ = r.DB.Close()
	}
	if r.Pool != nil {
		r.Pool.Close()
	}
}
