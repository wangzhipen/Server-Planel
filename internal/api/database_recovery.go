package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	"github.com/gin-gonic/gin"
)

// Deletion protection for databases (log-audit design LA7): dropping a
// database, dropping or emptying a table (also from the SQL editor) first
// dumps the database next to the panel's database backups; dropping a
// user first keeps its definition and grants. A database comes back under
// a new name unless overwriting is asked for.

// databaseRecoveryDir is the panel's database backup root (dumps must be
// there); recovery dumps are named recovery-*.sql.
const databaseRecoveryDir = "/var/lib/server-panel/data/backups"

// databaseCredentialKey carries the credential of the request to the
// recovery point (restoring needs it again).
const databaseCredentialKey = "recovery.databaseCredential"

// SetRecovery turns on deletion protection and registers the restorers.
func (h *DatabaseHandler) SetRecovery(service *recovery.Service) {
	if h == nil || service == nil {
		return
	}
	h.recovery = service
	service.Register(recovery.KindDatabase, databaseRestorer{h})
	service.Register(recovery.KindDBUser, databaseUserRestorer{h})
}

var (
	dropDatabaseStatement = regexp.MustCompile(`(?is)^\s*drop\s+(?:database|schema)\s+(?:if\s+exists\s+)?([^\s;]+)`)
	dropTableStatement    = regexp.MustCompile(`(?is)^\s*drop\s+table\s+(?:if\s+exists\s+)?([^\s;,]+)`)
	truncateStatement     = regexp.MustCompile(`(?is)^\s*truncate\s+(?:table\s+)?([^\s;,]+)`)
)

func unquoteIdentifier(value string) string {
	return strings.Trim(value, "`\"[]")
}

// databaseTarget is what a database request would delete: the database
// (and table) to dump, or the user to keep.
func databaseTarget(action string, request protocol.DatabaseRequest) (kind recovery.Kind, database, table string) {
	switch action {
	case "delete_database":
		return recovery.KindDatabase, request.Database, ""
	case "delete_user":
		return recovery.KindDBUser, "", ""
	case databaseservice.SQLAction:
		if request.ReadOnly {
			return "", "", ""
		}
		if match := dropDatabaseStatement.FindStringSubmatch(request.SQL); match != nil {
			return recovery.KindDatabase, unquoteIdentifier(match[1]), ""
		}
		for _, pattern := range []*regexp.Regexp{dropTableStatement, truncateStatement} {
			if match := pattern.FindStringSubmatch(request.SQL); match != nil {
				name := unquoteIdentifier(match[1])
				database := request.Database
				if schema, table, ok := strings.Cut(name, "."); ok && databaseservice.NormalizeEngine(request.Engine) != "postgresql" {
					database, name = unquoteIdentifier(schema), unquoteIdentifier(table)
				}
				if database == "" {
					return "", "", ""
				}
				return recovery.KindDatabase, database, name
			}
		}
	}
	return "", "", ""
}

// protectDatabase keeps a recovery point before a database delete; done
// is told the outcome.
func (h *DatabaseHandler) protectDatabase(c *gin.Context, actor hosts.User, hostID, action string, request protocol.DatabaseRequest) (func(error), error) {
	if h.recovery == nil {
		return func(error) {}, nil
	}
	kind, database, table := databaseTarget(action, request)
	if kind == "" {
		return func(error) {}, nil
	}
	ctx := c.Request.Context()
	_, username, _ := recovery.ActorFrom(ctx)
	meta := map[string]string{"engine": databaseservice.NormalizeEngine(request.Engine), "port": strconv.Itoa(request.Port), "credentialId": c.GetString(databaseCredentialKey)}
	if kind == recovery.KindDBUser {
		meta["user"] = request.User
		ticket, err := h.recovery.Protect(ctx, actor, username, recovery.Capture{HostID: hostID, Kind: kind, Object: request.User, Label: "数据库用户 / database user " + request.User, Storage: recovery.StoragePanel, Estimate: -1, Take: func(ctx context.Context) (recovery.Taken, error) {
			statements, err := h.userStatements(ctx, actor, hostID, request)
			if err != nil {
				return recovery.Taken{}, err
			}
			data, _ := json.Marshal(statements)
			return recovery.Taken{Payload: data, Manifest: recovery.Manifest{Items: len(statements)}, Meta: meta}, nil
		}})
		if err != nil {
			return nil, err
		}
		return ticket.Done, nil
	}
	meta["database"] = database
	label := "数据库 / database " + database
	object := database
	if table != "" {
		meta["table"] = table
		label = "数据表 / table " + database + "." + table
		object = table
	}
	estimate := h.databaseSize(ctx, actor, hostID, request, database)
	ticket, err := h.recovery.Protect(ctx, actor, username, recovery.Capture{HostID: hostID, Kind: kind, Object: object, Label: label, Storage: recovery.StorageHost, Estimate: estimate, Take: func(ctx context.Context) (recovery.Taken, error) {
		dump := request
		dump.Action, dump.Database, dump.SQL, dump.ReadOnly = "backup", database, "", false
		dump.BackupPath = path.Join(databaseRecoveryDir, fmt.Sprintf("recovery-%s-%s.sql", time.Now().UTC().Format("20060102-150405"), safeFileName(database)))
		response, _, err := h.service.Execute(ctx, actor, hostID, dump)
		if err != nil {
			return recovery.Taken{}, err
		}
		if !response.Success {
			return recovery.Taken{}, errors.New(firstNonEmptyString(response.Error, "the database could not be dumped"))
		}
		checksum := extractSHA256(response.Output)
		if checksum == "" {
			return recovery.Taken{}, errors.New("the dump has no checksum")
		}
		meta["sha256"] = checksum
		tables, _ := h.tableCounts(ctx, actor, hostID, request, database)
		size := estimate
		if size < 0 {
			size = 0
		}
		return recovery.Taken{Location: firstNonEmptyString(backupPathFrom(response.Output), dump.BackupPath), Size: size, Manifest: recovery.Manifest{Tables: tables, Items: len(tables)}, Meta: meta}, nil
	}})
	if err != nil {
		return nil, err
	}
	return ticket.Done, nil
}

func safeFileName(value string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, value)
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// readSQL runs one read-only statement (needs the SQL editor on the host).
func (h *DatabaseHandler) readSQL(ctx context.Context, actor hosts.User, hostID string, base protocol.DatabaseRequest, database, statement string) ([][]*string, error) {
	request := base
	request.Action, request.SQL, request.ReadOnly, request.Database = databaseservice.SQLAction, statement, true, database
	response, _, err := h.service.Execute(ctx, actor, hostID, request)
	if err != nil {
		return nil, err
	}
	if !response.Success {
		return nil, errors.New(firstNonEmptyString(response.Error, "query failed"))
	}
	return response.Records, nil
}

func cellText(row []*string, index int) string {
	if index < len(row) && row[index] != nil {
		return *row[index]
	}
	return ""
}

func sqlString(value string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), "'", "''") + "'"
}

// databaseSize estimates a database's size in bytes (-1 when unknown).
func (h *DatabaseHandler) databaseSize(ctx context.Context, actor hosts.User, hostID string, base protocol.DatabaseRequest, database string) int64 {
	statement := "SELECT COALESCE(SUM(data_length+index_length),0) FROM information_schema.tables WHERE table_schema=" + sqlString(database)
	target := ""
	if databaseservice.NormalizeEngine(base.Engine) == "postgresql" {
		statement, target = "SELECT pg_database_size("+sqlString(database)+")", "postgres"
	}
	rows, err := h.readSQL(ctx, actor, hostID, base, target, statement)
	if err != nil || len(rows) == 0 {
		return -1
	}
	size, err := strconv.ParseInt(strings.TrimSpace(cellText(rows[0], 0)), 10, 64)
	if err != nil {
		return -1
	}
	return size
}

// tableCounts counts the rows of every table of a database exactly (at
// most 200 tables).
func (h *DatabaseHandler) tableCounts(ctx context.Context, actor hosts.User, hostID string, base protocol.DatabaseRequest, database string) (map[string]int64, error) {
	postgres := databaseservice.NormalizeEngine(base.Engine) == "postgresql"
	list := "SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_TYPE='BASE TABLE' AND TABLE_SCHEMA=" + sqlString(database) + " ORDER BY TABLE_NAME LIMIT 200"
	if postgres {
		list = "SELECT schemaname || '.' || tablename FROM pg_tables WHERE schemaname NOT IN ('pg_catalog','information_schema') ORDER BY 1 LIMIT 200"
	}
	rows, err := h.readSQL(ctx, actor, hostID, base, database, list)
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	parts := []string{}
	for _, row := range rows {
		name := cellText(row, 0)
		if name == "" {
			continue
		}
		quoted := "`" + strings.ReplaceAll(database, "`", "``") + "`.`" + strings.ReplaceAll(name, "`", "``") + "`"
		if postgres {
			schema, table, _ := strings.Cut(name, ".")
			quoted = `"` + strings.ReplaceAll(schema, `"`, `""`) + `"."` + strings.ReplaceAll(table, `"`, `""`) + `"`
		}
		parts = append(parts, "SELECT "+sqlString(name)+", COUNT(*) FROM "+quoted)
	}
	for start := 0; start < len(parts); start += 40 {
		end := min(start+40, len(parts))
		result, err := h.readSQL(ctx, actor, hostID, base, database, strings.Join(parts[start:end], " UNION ALL "))
		if err != nil {
			return nil, err
		}
		for _, row := range result {
			count, _ := strconv.ParseInt(cellText(row, 1), 10, 64)
			counts[cellText(row, 0)] = count
		}
	}
	return counts, nil
}

// userStatements are the statements that create a user as it is now,
// password hash and grants included.
func (h *DatabaseHandler) userStatements(ctx context.Context, actor hosts.User, hostID string, base protocol.DatabaseRequest) ([]string, error) {
	user := base.User
	var queries []string
	target := ""
	if databaseservice.NormalizeEngine(base.Engine) == "postgresql" {
		target = "postgres"
		queries = []string{
			"SELECT 'CREATE ROLE ' || quote_ident(rolname) || CASE WHEN rolcanlogin THEN ' LOGIN' ELSE '' END || COALESCE(' PASSWORD ' || quote_literal(rolpassword), '') FROM pg_authid WHERE rolname=" + sqlString(user),
			"SELECT 'GRANT ALL PRIVILEGES ON DATABASE ' || quote_ident(datname) || ' TO ' || quote_ident(" + sqlString(user) + ") FROM pg_database WHERE datistemplate=false AND has_database_privilege(" + sqlString(user) + ", datname, 'CREATE')",
		}
	} else {
		account := sqlString(user) + "@'%'"
		queries = []string{"SHOW CREATE USER " + account, "SHOW GRANTS FOR " + account}
	}
	statements := []string{}
	for _, query := range queries {
		rows, err := h.readSQL(ctx, actor, hostID, base, target, query)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if statement := strings.TrimSpace(cellText(row, 0)); statement != "" {
				statements = append(statements, statement)
			}
		}
	}
	if len(statements) == 0 {
		return nil, errors.New("the user's definition could not be read")
	}
	return statements, nil
}

// requestFor rebuilds a database request for a recovery point.
func (h *DatabaseHandler) requestFor(ctx context.Context, actor hosts.User, point recovery.Point, action string) (protocol.DatabaseRequest, error) {
	port, _ := strconv.Atoi(point.Meta["port"])
	if point.Meta["credentialId"] == "" {
		return protocol.DatabaseRequest{}, errors.New("the recovery point does not name the database credential")
	}
	request, _, err := h.requestFromInput(ctx, actor, generatedDatabaseRequest(point.Meta["engine"], port, point.Meta["credentialId"]), action, "")
	return request, err
}

type databaseRestorer struct{ h *DatabaseHandler }

func (r databaseRestorer) newName(point recovery.Point, at time.Time) string {
	name := point.Meta["database"] + "_restored_" + at.UTC().Format("20060102_1504")
	if len(name) > 63 {
		name = name[:63]
	}
	return name
}

func (r databaseRestorer) exists(ctx context.Context, actor hosts.User, point recovery.Point, name string) (bool, error) {
	request, err := r.h.requestFor(ctx, actor, point, "list_databases")
	if err != nil {
		return false, err
	}
	response, _, err := r.h.service.Execute(ctx, actor, point.HostID, request)
	if err != nil {
		return false, err
	}
	for _, entry := range response.Databases {
		if entry.Name == name {
			return true, nil
		}
	}
	for _, line := range strings.Split(response.Output, "\n") {
		if strings.TrimSpace(line) == name {
			return true, nil
		}
	}
	return false, nil
}

func (r databaseRestorer) Preview(ctx context.Context, actor hosts.User, point recovery.Point, _ []byte) (recovery.Preview, error) {
	exists, err := r.exists(ctx, actor, point, point.Meta["database"])
	if err != nil {
		return recovery.Preview{}, err
	}
	state := "missing"
	if exists {
		state = "exists"
	}
	preview := recovery.Preview{DefaultMode: recovery.ModeSide, Modes: []string{recovery.ModeSide, recovery.ModeOverwrite}, NewName: r.newName(point, time.Now())}
	preview.Items = append(preview.Items, recovery.PreviewItem{Name: point.Meta["database"], State: state, Size: point.Size, Detail: fmt.Sprintf("%d tables", len(point.Manifest.Tables))})
	if table := point.Meta["table"]; table != "" {
		count, ok := point.Manifest.Tables[table]
		if !ok {
			for name, rows := range point.Manifest.Tables {
				if strings.HasSuffix(name, "."+table) {
					count, ok = rows, true
				}
			}
		}
		detail := "table"
		if ok {
			detail = fmt.Sprintf("%d rows", count)
		}
		preview.Items = append(preview.Items, recovery.PreviewItem{Name: point.Meta["database"] + "." + table, State: "missing", Detail: detail})
		preview.Notes = append(preview.Notes, "table")
	}
	return preview, nil
}

var databaseName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_$-]{0,63}$`)

func (r databaseRestorer) Restore(ctx context.Context, actor hosts.User, point *recovery.Point, _ []byte, options recovery.Options) (recovery.Restoration, error) {
	if point.Location == "" || point.Meta["sha256"] == "" {
		return recovery.Restoration{}, recovery.ErrGone
	}
	target := point.Meta["database"]
	if options.Mode != recovery.ModeOverwrite {
		target = firstNonEmptyString(options.Name, r.newName(*point, time.Now()))
	}
	if !databaseName.MatchString(target) {
		return recovery.Restoration{}, fmt.Errorf("%w: database name %q", recovery.ErrInvalid, target)
	}
	exists, err := r.exists(ctx, actor, *point, target)
	if err != nil {
		return recovery.Restoration{}, err
	}
	if exists && options.Mode != recovery.ModeOverwrite {
		return recovery.Restoration{}, fmt.Errorf("%w: database %s exists; pick another name", recovery.ErrInvalid, target)
	}
	created := false
	if !exists {
		create, err := r.h.requestFor(ctx, actor, *point, "create_database")
		if err != nil {
			return recovery.Restoration{}, err
		}
		create.Database = target
		if response, _, err := r.h.service.Execute(ctx, actor, point.HostID, create); err != nil || !response.Success {
			return recovery.Restoration{}, firstError(err, response.Error, "the database could not be created")
		}
		created = true
	}
	restore, err := r.h.requestFor(ctx, actor, *point, "restore")
	if err != nil {
		return recovery.Restoration{}, err
	}
	restore.Database, restore.RestoreDatabase, restore.BackupPath, restore.ExpectedSHA256, restore.Confirm = target, target, point.Location, point.Meta["sha256"], true
	restoration := recovery.Restoration{Mode: options.Mode, Target: target, Undo: map[string]string{"database": target, "created": map[bool]string{true: "1", false: "0"}[created]}}
	response, _, err := r.h.service.Execute(ctx, actor, point.HostID, restore)
	if err != nil || !response.Success {
		if created {
			_ = r.Revert(context.WithoutCancel(ctx), actor, point, restoration)
		}
		return recovery.Restoration{}, firstError(err, response.Error, "the dump could not be imported")
	}
	base, _ := r.h.requestFor(ctx, actor, *point, databaseservice.SQLAction)
	got, countErr := r.h.tableCounts(ctx, actor, point.HostID, base, target)
	restoration.Verified, restoration.Detail = compareTables(point.Manifest.Tables, got, countErr)
	if table := point.Meta["table"]; table != "" {
		restoration.Detail += "; table " + table + " is in database " + target
	}
	return restoration, nil
}

func compareTables(want, got map[string]int64, err error) (bool, string) {
	if err != nil {
		return false, "tables could not be counted: " + err.Error()
	}
	if len(want) == 0 {
		return len(got) == 0, fmt.Sprintf("%d tables (none were counted before the delete)", len(got))
	}
	var differ []string
	rows := int64(0)
	for name, count := range want {
		rows += count
		if got[name] != count {
			differ = append(differ, fmt.Sprintf("%s %d≠%d", name, got[name], count))
		}
	}
	if len(differ) > 0 {
		return false, "row counts differ: " + strings.Join(differ, ", ")
	}
	return true, fmt.Sprintf("%d tables, %d rows match", len(want), rows)
}

func firstError(err error, message, fallback string) error {
	if err != nil {
		return err
	}
	return errors.New(firstNonEmptyString(message, fallback))
}

func (r databaseRestorer) Revert(ctx context.Context, actor hosts.User, point *recovery.Point, restoration recovery.Restoration) error {
	if restoration.Undo["created"] != "1" {
		return errors.New("the database was overwritten in place; the copy taken before the import is next to the dump (pre-restore-*.sql)")
	}
	drop, err := r.h.requestFor(ctx, actor, *point, "delete_database")
	if err != nil {
		return err
	}
	drop.Database, drop.Confirm = restoration.Undo["database"], true
	response, _, err := r.h.service.Execute(ctx, actor, point.HostID, drop)
	if err != nil || !response.Success {
		return firstError(err, response.Error, "the restored database could not be dropped")
	}
	return nil
}

func (r databaseRestorer) Discard(ctx context.Context, point recovery.Point) error {
	return r.h.recovery.RemoveHostFile(ctx, point.HostID, point.Location, databaseRecoveryDir)
}

type databaseUserRestorer struct{ h *DatabaseHandler }

func (r databaseUserRestorer) statements(payload []byte) ([]string, error) {
	var statements []string
	if len(payload) == 0 {
		return nil, recovery.ErrGone
	}
	return statements, json.Unmarshal(payload, &statements)
}

func (r databaseUserRestorer) exists(ctx context.Context, actor hosts.User, point recovery.Point) (bool, error) {
	request, err := r.h.requestFor(ctx, actor, point, "list_users")
	if err != nil {
		return false, err
	}
	response, _, err := r.h.service.Execute(ctx, actor, point.HostID, request)
	if err != nil {
		return false, err
	}
	for _, user := range response.Users {
		if user.Name == point.Meta["user"] {
			return true, nil
		}
	}
	return false, nil
}

func (r databaseUserRestorer) Preview(ctx context.Context, actor hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	statements, err := r.statements(payload)
	if err != nil {
		return recovery.Preview{}, err
	}
	exists, err := r.exists(ctx, actor, point)
	if err != nil {
		return recovery.Preview{}, err
	}
	state := "missing"
	if exists {
		state = "exists"
	}
	preview := recovery.Preview{Modes: []string{recovery.ModeAuto}, Items: []recovery.PreviewItem{{Name: point.Meta["user"], State: state, Detail: fmt.Sprintf("%d statements", len(statements))}}}
	lines := make([]string, len(statements))
	for i, statement := range statements {
		lines[i] = redactPassword(statement)
	}
	preview.Diff = strings.Join(lines, "\n")
	return preview, nil
}

var passwordClause = regexp.MustCompile(`(?i)(IDENTIFIED\s+(?:WITH\s+\S+\s+)?(?:AS|BY)\s+|PASSWORD\s+)'[^']*'`)

func redactPassword(statement string) string {
	return passwordClause.ReplaceAllString(statement, "${1}'***'")
}

func (r databaseUserRestorer) Restore(ctx context.Context, actor hosts.User, point *recovery.Point, payload []byte, _ recovery.Options) (recovery.Restoration, error) {
	statements, err := r.statements(payload)
	if err != nil {
		return recovery.Restoration{}, err
	}
	if exists, err := r.exists(ctx, actor, *point); err != nil {
		return recovery.Restoration{}, err
	} else if exists {
		return recovery.Restoration{}, fmt.Errorf("%w: user %s exists again", recovery.ErrInvalid, point.Meta["user"])
	}
	restoration := recovery.Restoration{Mode: recovery.ModeAuto, Target: point.Meta["user"], Undo: map[string]string{"user": point.Meta["user"]}}
	ran := 0
	for _, statement := range statements {
		request, err := r.h.requestFor(ctx, actor, *point, databaseservice.SQLAction)
		if err != nil {
			return recovery.Restoration{}, err
		}
		target := ""
		if databaseservice.NormalizeEngine(request.Engine) == "postgresql" {
			target = "postgres"
		}
		request.SQL, request.ReadOnly, request.Confirm, request.Database = statement, false, true, target
		response, _, err := r.h.service.Execute(ctx, actor, point.HostID, request)
		if err != nil || !response.Success {
			if ran > 0 {
				_ = r.Revert(context.WithoutCancel(ctx), actor, point, restoration)
			}
			return recovery.Restoration{}, firstError(err, response.Error, "a statement was refused")
		}
		ran++
	}
	exists, _ := r.exists(ctx, actor, *point)
	restoration.Verified = exists && ran == point.Manifest.Items
	restoration.Detail = fmt.Sprintf("%d of %d statements run", ran, point.Manifest.Items)
	return restoration, nil
}

func (r databaseUserRestorer) Revert(ctx context.Context, actor hosts.User, point *recovery.Point, restoration recovery.Restoration) error {
	request, err := r.h.requestFor(ctx, actor, *point, "delete_user")
	if err != nil {
		return err
	}
	request.User, request.Confirm = restoration.Undo["user"], true
	response, _, err := r.h.service.Execute(ctx, actor, point.HostID, request)
	if err != nil || !response.Success {
		return firstError(err, response.Error, "the restored user could not be dropped")
	}
	return nil
}

func (r databaseUserRestorer) Discard(context.Context, recovery.Point) error { return nil }

func generatedDatabaseRequest(engine string, port int, credentialID string) generated.V8DatabaseRequest {
	return generated.V8DatabaseRequest{Engine: engine, Port: port, CredentialId: credentialID}
}
