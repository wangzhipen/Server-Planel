package postgres

// compatdb provides the narrow database/sql bridge used while the domain
// packages converge on repository-specific pgx implementations. The bridge
// is backed by pgx/pgxpool; it only translates legacy placeholder and
// case-insensitive SQL syntax so existing repository interfaces can be wired
// to PostgreSQL without opening a SQLite connection.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

type compatConnector struct{ inner driver.Connector }

// OpenSQLDB exposes the bounded pgxpool through database/sql for legacy
// repository interfaces. Callers must close the returned *sql.DB before the
// pool; the SQL DB does not create a second network pool.
func OpenSQLDB(pool *pgxpool.Pool) *sql.DB {
	if pool == nil {
		return nil
	}
	return sql.OpenDB(&compatConnector{inner: stdlib.GetPoolConnector(pool)})
}

func (c *compatConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &compatConn{Conn: conn}, nil
}
func (c *compatConnector) Driver() driver.Driver { return c.inner.Driver() }

type compatConn struct{ driver.Conn }

func (c *compatConn) Prepare(query string) (driver.Stmt, error) {
	stmt, err := c.Conn.Prepare(rewriteSQL(query))
	if err != nil {
		return nil, err
	}
	return &compatStmt{Stmt: stmt}, nil
}
func (c *compatConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if p, ok := c.Conn.(driver.ConnPrepareContext); ok {
		stmt, err := p.PrepareContext(ctx, rewriteSQL(query))
		if err != nil {
			return nil, err
		}
		return &compatStmt{Stmt: stmt}, nil
	}
	return c.Prepare(query)
}
func (c *compatConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if e, ok := c.Conn.(driver.ExecerContext); ok {
		rewritten := rewriteSQL(query)
		return e.ExecContext(ctx, rewritten, normalizeArgs(rewritten, args))
	}
	return nil, driver.ErrSkip
}
func (c *compatConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if q, ok := c.Conn.(driver.QueryerContext); ok {
		rewritten := rewriteSQL(query)
		rows, err := q.QueryContext(ctx, rewritten, normalizeArgs(rewritten, args))
		if err != nil {
			return nil, err
		}
		return &compatRows{Rows: rows}, nil
	}
	return nil, driver.ErrSkip
}
func (c *compatConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if b, ok := c.Conn.(driver.ConnBeginTx); ok {
		return b.BeginTx(ctx, opts)
	}
	return c.Conn.Begin()
}
func (c *compatConn) Ping(ctx context.Context) error {
	if p, ok := c.Conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}
func (c *compatConn) ResetSession(ctx context.Context) error {
	if r, ok := c.Conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}
func (c *compatConn) IsValid() bool {
	if v, ok := c.Conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}
func (c *compatConn) CheckNamedValue(value *driver.NamedValue) error {
	if checker, ok := c.Conn.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(value)
	}
	return driver.ErrSkip
}

type compatStmt struct{ driver.Stmt }

func (s *compatStmt) Exec(args []driver.Value) (driver.Result, error) { return s.Stmt.Exec(args) }
func (s *compatStmt) Query(args []driver.Value) (driver.Rows, error) {
	rows, err := s.Stmt.Query(args)
	if err != nil {
		return nil, err
	}
	return &compatRows{Rows: rows}, nil
}
func (s *compatStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	if e, ok := s.Stmt.(driver.StmtExecContext); ok {
		return e.ExecContext(ctx, normalizeArgs("", args))
	}
	return nil, driver.ErrSkip
}
func (s *compatStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	if q, ok := s.Stmt.(driver.StmtQueryContext); ok {
		rows, err := q.QueryContext(ctx, normalizeArgs("", args))
		if err != nil {
			return nil, err
		}
		return &compatRows{Rows: rows}, nil
	}
	return nil, driver.ErrSkip
}

type compatRows struct{ driver.Rows }

func (r *compatRows) Next(dest []driver.Value) error {
	if err := r.Rows.Next(dest); err != nil {
		return err
	}
	for i, value := range dest {
		switch typed := value.(type) {
		case bool:
			// Existing repository contracts historically scanned SQLite booleans
			// into ints. Preserve that contract while PostgreSQL stores BOOLEAN.
			if typed {
				dest[i] = int64(1)
			} else {
				dest[i] = int64(0)
			}
		case time.Time:
			// Existing stores parse RFC3339 strings. PostgreSQL values are UTC
			// timestamptz; keep the instant and expose a canonical string.
			dest[i] = typed.UTC().Format(time.RFC3339Nano)
		}
	}
	return nil
}

var noCaseEquality = regexp.MustCompile(`(?i)([a-z_][a-z0-9_.]*)\s*=\s*(\$[0-9]+)\s+COLLATE\s+NOCASE`)
var noCaseOrder = regexp.MustCompile(`(?i)([a-z_][a-z0-9_.]*)\s+COLLATE\s+NOCASE`)

// booleanColumns is the compatibility contract for repositories that still
// expose SQLite-era 0/1 values through database/sql. It is deliberately kept
// as a single registry: both literal rewriting and bound-parameter conversion
// use it, and schema_contract_test verifies it covers every PostgreSQL BOOLEAN
// column in the checked-in migration.
//
// A few historical names (healthy, read_only and secret) remain here because
// the compatibility bridge can still receive queries for retained data during
// an upgrade. They do not weaken the conversion: only an explicitly named
// column is ever converted.
var booleanColumns = map[string]struct{}{
	"backend":                 {},
	"built_in":                {},
	"cancel_requested":        {},
	"cancellable":             {},
	"confirmed":               {},
	"enabled":                 {},
	"encrypted":               {},
	"frontend":                {},
	"grafana_enabled":         {},
	"healthy":                 {},
	"installed":               {},
	"is_secret":               {},
	"locked":                  {},
	"managed":                 {},
	"official":                {},
	"optional":                {},
	"password_reset_required": {},
	"must_change_password":    {},
	"totp_enabled":            {},
	"read_only":               {},
	"reasoning":               {},
	"rollback_available":      {},
	"running":                 {},
	"retained":                {},
	"secret":                  {},
	"streaming":               {},
	"success":                 {},
	"supports_chat":           {},
	"supports_json_mode":      {},
	"supports_stream":         {},
	"supports_tools":          {},
	"supports_tools_override": {},
	"supports_vision":         {},
}

// integerColumns lists columns whose names are in booleanColumns but which
// are INTEGER (0/1) in their table, because the store creates that table at
// runtime outside the PostgreSQL schema. Converting their 0/1 to true/false
// makes every write fail with "unable to encode true into binary format for
// int4". TestRuntimeIntegerColumnsAreNotConverted keeps this list complete.
var integerColumns = map[string][]string{
	"guard_hosts":     {"enabled"},
	"recovery_points": {"encrypted"},
}

var tableReference = regexp.MustCompile(`(?i)\b(?:from|into|update|join)\s+([a-z_][a-z0-9_]*)`)

// integerOverrides is the set of column names that must stay integers in
// query: those listed in integerColumns for a table the query names.
func integerOverrides(query string) map[string]bool {
	var result map[string]bool
	for _, match := range tableReference.FindAllStringSubmatch(query, -1) {
		for _, column := range integerColumns[strings.ToLower(match[1])] {
			if result == nil {
				result = map[string]bool{}
			}
			result[column] = true
		}
	}
	return result
}

var boolLiteral = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s*(=|<>|!=)\s*([01])\b`)
var nullTimestampLiteral = regexp.MustCompile(`(?i)\b(lock_acquired_at)\s*=\s*''`)
var insertColumns = regexp.MustCompile(`(?is)\binsert\s+into\s+[^\s(]+\s*\(([^)]*)\)\s*values\s*\(([^)]*)\)`)
var assignmentParameter = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*)\s*=\s*\$(\d+)`)

// rewriteSQL handles the small, audited compatibility surface shared by the
// pre-cutover repositories. It never interpolates a user value.
func rewriteSQL(query string) string {
	query = strings.TrimSpace(query)
	query = nullTimestampLiteral.ReplaceAllString(query, "$1 = NULL")
	query = replaceQuestionPlaceholders(query)
	integers := integerOverrides(query)
	query = rewriteOutsideQuotes(query, func(segment string) string {
		segment = noCaseEquality.ReplaceAllString(segment, "LOWER($1) = LOWER($2)")
		segment = noCaseOrder.ReplaceAllString(segment, "LOWER($1)")
		segment = boolLiteral.ReplaceAllStringFunc(segment, func(value string) string {
			parts := boolLiteral.FindStringSubmatch(value)
			if len(parts) != 4 || !isBooleanColumn(parts[1]) || integers[strings.ToLower(parts[1])] {
				return value
			}
			literal := strings.TrimSpace(parts[3])
			if literal == "1" {
				literal = "TRUE"
			} else {
				literal = "FALSE"
			}
			return parts[1] + " " + parts[2] + " " + literal
		})
		return segment
	})
	lower := strings.ToLower(query)
	if strings.HasPrefix(lower, "insert or ignore") {
		query = query[len("insert or ignore"):]
		query = "INSERT" + query
		if !strings.Contains(strings.ToLower(query), " on conflict") {
			query = appendConflictDoNothing(query)
		}
	}
	if strings.HasPrefix(strings.ToLower(query), "pragma ") {
		return "SELECT 1 WHERE FALSE"
	}
	return query
}

func rewriteOutsideQuotes(query string, rewrite func(string) string) string {
	var b strings.Builder
	start := 0
	inSingle, inDouble := false, false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' && !inDouble {
			if !inSingle {
				b.WriteString(rewrite(query[start:i]))
				start = i
				inSingle = true
			} else if i+1 < len(query) && query[i+1] == '\'' {
				i++
			} else {
				inSingle = false
				b.WriteString(query[start : i+1])
				start = i + 1
			}
		} else if ch == '"' && !inSingle {
			if !inDouble {
				b.WriteString(rewrite(query[start:i]))
				start = i
				inDouble = true
			} else if i+1 < len(query) && query[i+1] == '"' {
				i++
			} else {
				inDouble = false
				b.WriteString(query[start : i+1])
				start = i + 1
			}
		}
	}
	if start < len(query) {
		b.WriteString(rewrite(query[start:]))
	}
	return b.String()
}

func appendConflictDoNothing(query string) string {
	semi := strings.LastIndex(query, ";")
	if semi < 0 {
		return query + " ON CONFLICT DO NOTHING"
	}
	return query[:semi] + " ON CONFLICT DO NOTHING" + query[semi:]
}

func replaceQuestionPlaceholders(query string) string {
	var b strings.Builder
	index := 0
	inSingle, inDouble := false, false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' && !inDouble {
			if i+1 < len(query) && query[i+1] == '\'' {
				b.WriteByte(ch)
				b.WriteByte(query[i+1])
				i++
				continue
			}
			inSingle = !inSingle
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
		}
		if ch == '?' && !inSingle && !inDouble {
			index++
			b.WriteString(fmt.Sprintf("$%d", index))
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func normalizeArgs(query string, args []driver.NamedValue) []driver.NamedValue {
	// PostgreSQL accepts bool parameters for BOOLEAN columns. Legacy stores
	// encode booleans as 0/1, so convert only when the SQL context names a
	// known boolean column; numeric progress/ports remain integers.
	boolOrdinals := boolParameterOrdinals(query, booleanColumns)
	for i := range args {
		value, ok := args[i].Value.(int)
		if !ok || (value != 0 && value != 1) {
			continue
		}
		if boolOrdinals[args[i].Ordinal] {
			args[i].Value = value == 1
		}
	}
	return args
}

// boolParameterOrdinals identifies positional parameters that target boolean
// columns. The previous context-window heuristic failed for wide INSERTs
// where the column name was more than 64 bytes away from its VALUES marker;
// that made PostgreSQL reject an otherwise valid legacy 0/1 value. Keep the
// conversion restricted to the audited boolean column list so ports/counts
// remain numeric.
func boolParameterOrdinals(query string, known map[string]struct{}) map[int]bool {
	result := map[int]bool{}
	integers := integerOverrides(query)
	if match := insertColumns.FindStringSubmatch(query); len(match) == 3 {
		columns := strings.Split(match[1], ",")
		values := strings.Split(match[2], ",")
		for i := 0; i < len(columns) && i < len(values); i++ {
			column := strings.ToLower(strings.TrimSpace(columns[i]))
			marker := strings.TrimSpace(values[i])
			if !isKnownBooleanColumn(known, column) || integers[column] || !strings.HasPrefix(marker, "$") {
				continue
			}
			if ordinal, err := strconv.Atoi(strings.TrimPrefix(marker, "$")); err == nil {
				result[ordinal] = true
			}
		}
	}
	for _, match := range assignmentParameter.FindAllStringSubmatch(query, -1) {
		if isKnownBooleanColumn(known, match[1]) && !integers[strings.ToLower(match[1])] {
			if ordinal, err := strconv.Atoi(match[2]); err == nil {
				result[ordinal] = true
			}
		}
	}
	return result
}

func isBooleanColumn(column string) bool {
	return isKnownBooleanColumn(booleanColumns, column)
}

func isKnownBooleanColumn(known map[string]struct{}, column string) bool {
	_, ok := known[strings.ToLower(strings.TrimSpace(column))]
	return ok
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ driver.Connector = (*compatConnector)(nil)
var _ driver.Conn = (*compatConn)(nil)
var _ driver.ExecerContext = (*compatConn)(nil)
var _ driver.QueryerContext = (*compatConn)(nil)
var _ driver.ConnBeginTx = (*compatConn)(nil)
var _ driver.Rows = (*compatRows)(nil)
var _ = io.EOF
