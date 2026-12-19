package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewTempSchemaSandbox returns a sandbox factory backed by an isolated
// temporary PostgreSQL schema on pool. Each invocation creates a fresh schema,
// binds a tiny compat SQL handle to its search_path, and drops the schema
// cascade on cleanup so production AI evaluations never require SQLite.
func NewTempSchemaSandbox(pool *pgxpool.Pool) func(context.Context) (*sql.DB, func(), error) {
	return func(ctx context.Context) (*sql.DB, func(), error) {
		if pool == nil {
			return nil, nil, errors.New("postgresql pool is unavailable")
		}
		var suffix [8]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return nil, nil, err
		}
		schema := "aieval_sb_" + hex.EncodeToString(suffix[:])
		if _, err := pool.Exec(ctx, fmt.Sprintf(`CREATE SCHEMA "%s"`, schema)); err != nil {
			return nil, nil, fmt.Errorf("create eval sandbox schema: %w", err)
		}
		dropSchema := func() {
			dropCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = pool.Exec(dropCtx, fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schema))
		}
		cfg := pool.Config().Copy()
		cfg.MaxConns = 2
		cfg.MinConns = 0
		if cfg.ConnConfig.RuntimeParams == nil {
			cfg.ConnConfig.RuntimeParams = map[string]string{}
		}
		cfg.ConnConfig.RuntimeParams["search_path"] = schema
		sbPool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			dropSchema()
			return nil, nil, fmt.Errorf("open eval sandbox pool: %w", err)
		}
		db := OpenSQLDB(sbPool)
		if db == nil {
			sbPool.Close()
			dropSchema()
			return nil, nil, errors.New("open eval sandbox sql bridge failed")
		}
		db.SetMaxOpenConns(2)
		db.SetMaxIdleConns(1)
		cleanup := func() {
			_ = db.Close()
			sbPool.Close()
			dropSchema()
		}
		return db, cleanup, nil
	}
}
