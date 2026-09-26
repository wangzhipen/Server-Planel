package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const CurrentSchemaVersion = 22

// ApplySchema applies the checked-in schema in a single transaction. The
// schema file is trusted application code; user values are never interpolated
// into it.
func ApplySchema(ctx context.Context, pool *pgxpool.Pool, path string) error {
	if pool == nil {
		return errors.New("PostgreSQL pool is unavailable")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read PostgreSQL schema: %w", err)
	}
	if len(body) == 0 {
		return errors.New("PostgreSQL schema is empty")
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin schema transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, string(body)); err != nil {
		return fmt.Errorf("apply PostgreSQL schema: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit PostgreSQL schema: %w", err)
	}
	return nil
}

func VerifySchema(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	if pool == nil {
		return 0, errors.New("PostgreSQL pool is unavailable")
	}
	var version int
	if err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&version); err != nil {
		return 0, err
	}
	if version != CurrentSchemaVersion {
		return version, fmt.Errorf("PostgreSQL schema version %d, want %d", version, CurrentSchemaVersion)
	}
	return version, nil
}

func SchemaDigest(path string) (string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:]), nil
}

func NormalizeSchemaPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "internal/migration/postgres_schema.sql"
	}
	return path
}
