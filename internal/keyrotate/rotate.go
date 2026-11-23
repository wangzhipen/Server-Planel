package keyrotate

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// Column is one text column that held secrets, with how many values moved.
type Column struct {
	Table, Name string
	Values      int
}

// Dialect hides what differs between PostgreSQL (the panel) and SQLite
// (tests): how columns are listed and how a row is addressed.
type Dialect struct {
	Postgres bool
}

// skipped tables hold no sealed values and can be large.
var skipped = map[string]bool{"audit_events": true, "audit_chain": true, "schema_migrations": true}

func (d Dialect) placeholder(n int) string {
	if d.Postgres {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}

func (d Dialect) rowKey() string {
	if d.Postgres {
		return "ctid::text"
	}
	return "rowid"
}

func (d Dialect) keyMatch(n int) string {
	if d.Postgres {
		return "ctid = " + d.placeholder(n) + "::tid"
	}
	return "rowid = " + d.placeholder(n)
}

func quoteIdent(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// textColumns lists every table's text columns.
func (d Dialect) textColumns(ctx context.Context, tx *sql.Tx) (map[string][]string, error) {
	out := map[string][]string{}
	if d.Postgres {
		rows, err := tx.QueryContext(ctx, `SELECT c.table_name, c.column_name FROM information_schema.columns c
			JOIN information_schema.tables t ON t.table_schema=c.table_schema AND t.table_name=c.table_name AND t.table_type='BASE TABLE'
			WHERE c.table_schema = current_schema() AND c.data_type IN ('text','character varying','json','jsonb')`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var table, column string
			if err := rows.Scan(&table, &column); err != nil {
				return nil, err
			}
			out[table] = append(out[table], column)
		}
		return out, rows.Err()
	}
	rows, err := tx.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		tables = append(tables, name)
	}
	rows.Close()
	for _, table := range tables {
		info, err := tx.QueryContext(ctx, `SELECT name, type FROM pragma_table_info(?)`, table)
		if err != nil {
			return nil, err
		}
		for info.Next() {
			var name, kind string
			if err := info.Scan(&name, &kind); err != nil {
				info.Close()
				return nil, err
			}
			if kind = strings.ToUpper(kind); kind == "" || strings.Contains(kind, "TEXT") || strings.Contains(kind, "CHAR") || strings.Contains(kind, "JSON") {
				out[table] = append(out[table], name)
			}
		}
		info.Close()
	}
	return out, nil
}

// Rotate re-seals every secret in the database inside tx. The caller commits
// (or rolls back for a dry run) and re-signs the audit chain in the same
// transaction.
func Rotate(ctx context.Context, tx *sql.Tx, dialect Dialect, resealer *Resealer) ([]Column, error) {
	columns, err := dialect.textColumns(ctx, tx)
	if err != nil {
		return nil, err
	}
	tables := make([]string, 0, len(columns))
	for table := range columns {
		if !skipped[table] {
			tables = append(tables, table)
		}
	}
	sort.Strings(tables)
	var report []Column
	for _, table := range tables {
		names := columns[table]
		sort.Strings(names)
		moved, err := rotateTable(ctx, tx, dialect, resealer, table, names)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", table, err)
		}
		for index, count := range moved {
			if count > 0 {
				report = append(report, Column{Table: table, Name: names[index], Values: count})
			}
		}
	}
	return report, nil
}

func rotateTable(ctx context.Context, tx *sql.Tx, dialect Dialect, resealer *Resealer, table string, names []string) ([]int, error) {
	selected := make([]string, len(names))
	for index, name := range names {
		cast := quoteIdent(name)
		if dialect.Postgres {
			cast += "::text"
		}
		selected[index] = cast
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+dialect.rowKey()+`, `+strings.Join(selected, ", ")+` FROM `+quoteIdent(table))
	if err != nil {
		return nil, err
	}
	type change struct {
		key    string
		values map[int]string
	}
	var changes []change
	moved := make([]int, len(names))
	for rows.Next() {
		var key string
		values := make([]sql.NullString, len(names))
		targets := []any{&key}
		for index := range values {
			targets = append(targets, &values[index])
		}
		if err := rows.Scan(targets...); err != nil {
			rows.Close()
			return nil, err
		}
		item := change{key: key, values: map[int]string{}}
		for index, value := range values {
			if !value.Valid {
				continue
			}
			next, changed, err := resealer.Value(value.String)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if changed {
				item.values[index] = next
				moved[index]++
			}
		}
		if len(item.values) > 0 {
			changes = append(changes, item)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, item := range changes {
		sets, args := []string{}, []any{}
		for index, value := range item.values {
			args = append(args, value)
			set := quoteIdent(names[index]) + " = " + dialect.placeholder(len(args))
			sets = append(sets, set)
		}
		args = append(args, item.key)
		if _, err := tx.ExecContext(ctx, `UPDATE `+quoteIdent(table)+` SET `+strings.Join(sets, ", ")+` WHERE `+dialect.keyMatch(len(args)), args...); err != nil {
			return nil, err
		}
	}
	return moved, nil
}
