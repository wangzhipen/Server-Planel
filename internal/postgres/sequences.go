package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SequenceRepair changes only an owned serial generator, never business rows.
type SequenceRepair struct {
	Table   string `json:"table"`
	Before  int64  `json:"before"`
	After   int64  `json:"after"`
	Changed bool   `json:"changed"`
}

func sequenceTarget(table string) bool {
	for _, owned := range CoreTableOrder {
		if table == owned {
			return true
		}
	}
	return false
}
func sequenceAdvance(last, maximum int64) (int64, bool) {
	if maximum > last {
		return maximum, true
	}
	return last, false
}

// RepairImportedSequences is an explicit maintenance operation, not runtime DDL.
// Explicit SQLite ids do not advance PostgreSQL serial generators. Table locks
// prevent ordinary INSERTs racing the observed maximum; a generator is never
// moved backwards, including when it is already ahead of its stored rows.
func RepairImportedSequences(ctx context.Context, pool *pgxpool.Pool, tables []string) ([]SequenceRepair, error) {
	if pool == nil || len(tables) == 0 {
		return nil, errors.New("sequence repair requires an explicit table scope")
	}
	for _, table := range tables {
		if !sequenceTarget(table) {
			return nil, errors.New("sequence repair table is not owned by Panel")
		}
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout='5s'"); err != nil {
		return nil, err
	}
	var results []SequenceRepair
	for _, table := range tables {
		var hasID bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 AND column_name='id')", table).Scan(&hasID); err != nil {
			return nil, err
		}
		if !hasID {
			continue
		}
		// All serial ids in the official schema use the id column. Tables without
		// it or without an owned serial generator require no repair.
		var seq *string
		if err = tx.QueryRow(ctx, "SELECT pg_get_serial_sequence($1,'id')", "public."+table).Scan(&seq); err != nil {
			return nil, fmt.Errorf("serial lookup %s: %w", table, err)
		}
		if seq == nil {
			continue
		}
		parts := strings.Split(*seq, ".")
		if len(parts) != 2 || parts[0] != "public" || !identifierPattern.MatchString(parts[1]) {
			return nil, errors.New("serial generator is outside the owned public schema")
		}
		ident := pgx.Identifier{"public", table}.Sanitize()
		if _, err = tx.Exec(ctx, "LOCK TABLE "+ident+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return nil, err
		}
		var last, max int64
		if err = tx.QueryRow(ctx, "SELECT last_value FROM "+pgx.Identifier{parts[0], parts[1]}.Sanitize()).Scan(&last); err != nil {
			return nil, err
		}
		if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(id),0) FROM "+ident).Scan(&max); err != nil {
			return nil, err
		}
		after, changed := sequenceAdvance(last, max)
		if changed {
			if _, err = tx.Exec(ctx, "SELECT setval($1::regclass,$2,true)", *seq, after); err != nil {
				return nil, err
			}
		}
		results = append(results, SequenceRepair{Table: table, Before: last, After: after, Changed: changed})
	}
	return results, tx.Commit(ctx)
}
