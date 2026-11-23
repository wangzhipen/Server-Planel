//go:build linux || windows

package agentclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
)

func databaseBackupRoots() []string {
	raw := strings.TrimSpace(os.Getenv("PANEL_AGENT_DATABASE_BACKUP_ROOTS"))
	if raw == "" {
		return []string{"/opt/server-panel/acceptance/v7", "/var/lib/server-panel/data/backups"}
	}
	return strings.FieldsFunc(raw, func(value rune) bool { return value == ';' || value == '\n' || value == '\r' })
}

func validateAgentDatabaseRequest(request protocol.DatabaseRequest) error {
	return databaseservice.ValidateRequest(request, databaseBackupRoots())
}

func runDatabaseRequest(ctx context.Context, request protocol.DatabaseRequest) protocol.DatabaseResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := validateAgentDatabaseRequest(request); err != nil {
		return protocol.DatabaseResponse{Error: "database request is invalid"}
	}
	if request.Action == databaseservice.SQLAction {
		client, args := databaseservice.SQLCommand(request)
		output, err := runDatabaseCommand(ctx, request.AdminPassword, append([]string{locateDatabaseClient(client)}, args...)...)
		if err != nil {
			return protocol.DatabaseResponse{Error: databaseservice.ClassifySQLError(output + " " + err.Error()).Error()}
		}
		return databaseservice.ParseSQLOutput(request, output)
	}
	if databaseservice.RowAction(request.Action) {
		response, err := databaseservice.ExecuteRows(request, func(sql string) (string, error) {
			client := "mysql"
			if request.Engine == "mariadb" {
				client = "mariadb"
			}
			out, e := runDatabaseCommandInput(ctx, request.AdminPassword, sql, locateDatabaseClient(client), "--protocol=tcp", "--host=127.0.0.1", "--port="+strconv.Itoa(request.Port), "--user="+request.AdminUsername, "--default-character-set=utf8mb4", "--batch", "--raw", "--skip-column-names")
			if e != nil {
				return "", databaseservice.ClassifyCommandError(out + " " + e.Error())
			}
			return out, nil
		})
		if err != nil {
			return protocol.DatabaseResponse{Error: err.Error()}
		}
		return response
	}
	args := databaseArgs(request)
	if len(args) == 0 {
		return protocol.DatabaseResponse{Error: "database request is invalid"}
	}
	// Tarball and hosting-panel installs keep their clients off PATH.
	args[0] = locateDatabaseClient(args[0])
	if strings.EqualFold(strings.TrimSpace(request.Action), "backup") {
		return runDatabaseBackup(ctx, request, preferSocket(args))
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "restore") {
		return runDatabaseRestore(ctx, request, preferSocket(args))
	}
	output, err := runDatabaseCommand(ctx, request.AdminPassword, args...)
	if err != nil {
		return protocol.DatabaseResponse{Error: databaseservice.ClassifyCommandError(output + " " + err.Error()).Error()}
	}
	return databaseservice.ParseResponse(request, output)
}

func databaseArgs(request protocol.DatabaseRequest) []string {
	client := "mariadb"
	engine := databaseservice.NormalizeEngine(request.Engine)
	if engine == "mysql" {
		client = "mysql"
	}
	if engine == "postgresql" {
		client = "psql"
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "backup") {
		if engine == "postgresql" {
			client = "pg_dump"
		} else if engine == "mysql" {
			client = "mysqldump"
		} else {
			client = "mariadb-dump"
		}
	}
	if engine == "postgresql" {
		// Every operation executes args[0] as the program; include the fixed
		// PostgreSQL client selected above before passing its flags.
		base := []string{client, "--no-password", "--host=127.0.0.1", "--port=" + strconv.Itoa(request.Port), "--username=" + request.AdminUsername}
		action := strings.ToLower(strings.TrimSpace(request.Action))
		database := request.Database
		if action == "restore" {
			base = append(base, databaseservice.PostgresRestoreOptions()...)
			return append(base, "--dbname="+request.RestoreDatabase, "--file="+request.BackupPath)
		}
		if action == "backup" {
			return append(base, "--format=p", "--file="+request.BackupPath, database)
		}
		if database == "" {
			database = "postgres"
		}
		base = append(base, "--dbname="+database, "--tuples-only", "--no-align")
		switch action {
		case "status":
			return append(base, "--command=SELECT version()")
		case "size":
			return append(base, "--command=SELECT COALESCE(pg_database_size(current_database()),0)")
		case "list_databases":
			return append(base, "--command=SELECT datname FROM pg_database WHERE datistemplate=false ORDER BY datname")
		default:
			if sql := databaseservice.PostgresSQL(request); sql != "" {
				// Management statements run against the maintenance database.
				base[len(base)-3] = "--dbname=postgres"
				return append(base, "--command="+sql)
			}
			return nil
		}
	}
	args := []string{"--protocol=tcp", "--host=127.0.0.1", "--port=" + strconv.Itoa(request.Port), "--user=" + request.AdminUsername}
	queryArgs := append(append([]string{}, args...), "--batch", "--raw", "--skip-column-names")
	action := strings.ToLower(strings.TrimSpace(request.Action))
	switch action {
	case "status":
		return append([]string{client}, append(queryArgs, "--execute=SELECT VERSION()")...)
	case "list_databases":
		return append([]string{client}, append(queryArgs, "--execute=SHOW DATABASES")...)
	case "create_database":
		return append([]string{client}, append(queryArgs, "--execute=CREATE DATABASE "+quoteIdentifier(request.Database))...)
	case "delete_database":
		return append([]string{client}, append(queryArgs, "--execute=DROP DATABASE "+quoteIdentifier(request.Database))...)
	case "list_users":
		return append([]string{client}, append(queryArgs, "--execute=SELECT User,Host FROM mysql.user WHERE User NOT IN ('mariadb.sys','mysql.sys') ORDER BY User,Host")...)
	case "create_user":
		return append([]string{client}, append(queryArgs, "--execute=CREATE USER "+quoteString(request.User)+"@'%' IDENTIFIED BY "+quoteString(request.Password))...)
	case "update_user_password":
		return append([]string{client}, append(queryArgs, "--execute=ALTER USER "+quoteString(request.User)+"@'%' IDENTIFIED BY "+quoteString(request.Password))...)
	case "delete_user":
		return append([]string{client}, append(queryArgs, "--execute=DROP USER "+quoteString(request.User)+"@'%'")...)
	case "grant":
		return append([]string{client}, append(queryArgs, "--execute=GRANT ALL PRIVILEGES ON "+quoteIdentifier(request.Database)+".* TO "+quoteString(request.User)+"@'%'")...)
	case "backup", "restore":
		target := request.Database
		if action == "restore" {
			target = request.RestoreDatabase
		}
		return append([]string{client}, append(args, target)...)
	default:
		if sql := databaseservice.OpsSQL(request); sql != "" {
			return append([]string{client}, append(queryArgs, "--execute="+sql)...)
		}
		return nil
	}
}

func runDatabaseCommand(parent context.Context, password string, args ...string) (string, error) {
	return runDatabaseCommandInput(parent, password, "", args...)
}

func runDatabaseCommandInput(parent context.Context, password, input string, args ...string) (string, error) {
	output, err := runDatabaseCommandOnce(parent, password, input, args...)
	if err != nil {
		if socket, retry := retryOverSocket(args, output+" "+err.Error()); retry {
			return runDatabaseCommandOnce(parent, password, input, socketArgs(args, socket)...)
		}
	}
	return output, err
}

func runDatabaseCommandOnce(parent context.Context, password, input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, args[0], args[1:]...)
	command.Env = append(os.Environ(), databasePasswordEnvironment(args, password))
	if input != "" {
		command.Stdin = strings.NewReader(input + ";\n")
	}
	var stdout, stderr limitedDatabaseBuffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

// databaseTransferTimeout bounds a dump or an import. The old 60 seconds killed
// an import of any real database halfway.
const databaseTransferTimeout = 4 * time.Hour

// databaseFailure keeps the database's own reason, which is what the operator
// needs, without the password.
func databaseFailure(what string, ctx context.Context, request protocol.DatabaseRequest, stderr string) string {
	if ctx.Err() != nil {
		return what + ": it did not finish within " + databaseTransferTimeout.String()
	}
	reason := strings.TrimSpace(stderr)
	if request.AdminPassword != "" {
		reason = strings.ReplaceAll(reason, request.AdminPassword, "***")
	}
	if len(reason) > 400 {
		reason = strings.ToValidUTF8(reason[len(reason)-400:], "")
	}
	if reason == "" {
		return what
	}
	return what + ": " + reason
}

// runDatabaseBackup writes to a temporary file and renames it when complete, so
// a failed or killed dump never leaves a truncated file under the backup's name.
func runDatabaseBackup(parent context.Context, request protocol.DatabaseRequest, args []string) protocol.DatabaseResponse {
	target := agentBackupPath(request.BackupPath)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return protocol.DatabaseResponse{Error: backupFileError(err)}
	}
	partial := target + ".partial"
	defer os.Remove(partial)
	ctx, cancel := context.WithTimeout(parent, databaseTransferTimeout)
	defer cancel()
	args = append([]string{}, args...)
	var stderr limitedDatabaseBuffer
	var command *exec.Cmd
	var outFile *os.File
	if databaseservice.NormalizeEngine(request.Engine) == "postgresql" {
		for index, value := range args {
			if strings.HasPrefix(value, "--file=") {
				args[index] = "--file=" + partial
			}
		}
		command = exec.CommandContext(ctx, args[0], args[1:]...)
		var stdout limitedDatabaseBuffer
		command.Stdout = &stdout
	} else {
		file, err := os.OpenFile(partial, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return protocol.DatabaseResponse{Error: backupFileError(err)}
		}
		outFile = file
		defer func() {
			if outFile != nil {
				_ = outFile.Close()
			}
		}()
		command = exec.CommandContext(ctx, args[0], args[1:]...)
		command.Stdout = file
	}
	command.Env = append(os.Environ(), databasePasswordEnvironment(args, request.AdminPassword))
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return protocol.DatabaseResponse{Error: databaseFailure("database backup failed", ctx, request, stderr.String())}
	}
	if outFile != nil {
		closeErr := outFile.Close()
		outFile = nil
		if closeErr != nil {
			return protocol.DatabaseResponse{Error: backupFileError(closeErr)}
		}
	}
	digest, err := fileSHA256Context(ctx, partial)
	if err != nil {
		return protocol.DatabaseResponse{Error: "database backup checksum failed"}
	}
	if err := os.Rename(partial, target); err != nil {
		return protocol.DatabaseResponse{Error: backupFileError(err)}
	}
	return protocol.DatabaseResponse{Success: true, Output: "backup created sha256=" + digest + " path=" + target}
}

// panelBackupDir is where the panel asks for database backups by default.
// On a managed host the Agent account cannot write there, so the Agent keeps
// them in its own state directory and reports the path it used.
const panelBackupDir = "/var/lib/server-panel/data/backups"

func agentBackupPath(path string) string {
	clean := filepath.Clean(path)
	dir := strings.TrimSpace(os.Getenv("SERVER_PANEL_AGENT_STATE_DIR"))
	if dir == "" || !filepath.IsAbs(dir) || filepath.ToSlash(filepath.Dir(clean)) != panelBackupDir {
		return clean
	}
	return filepath.Join(dir, "db-backups", filepath.Base(clean))
}

// backupFileError says which file and what went wrong (a path and an OS
// error, never credentials).
func backupFileError(err error) string {
	return "database backup file unavailable: " + err.Error()
}

// preRestoreSnapshot dumps the database about to be overwritten next to the
// backup. It returns "" when the database does not exist yet. An import that
// stops halfway cannot be undone any other way.
func preRestoreSnapshot(ctx context.Context, request protocol.DatabaseRequest) (string, error) {
	dump := request
	dump.Action, dump.Database = "backup", request.RestoreDatabase
	path := filepath.Join(filepath.Dir(filepath.Clean(request.BackupPath)), fmt.Sprintf("pre-restore-%s-%d.sql", request.RestoreDatabase, time.Now().Unix()))
	dump.BackupPath = path
	args := databaseArgs(dump)
	if len(args) == 0 {
		return "", errors.New("database request is invalid")
	}
	args[0] = locateDatabaseClient(args[0])
	response := runDatabaseBackup(ctx, dump, preferSocket(args))
	if !response.Success {
		if strings.Contains(response.Error, "Unknown database") || strings.Contains(response.Error, "does not exist") {
			return "", nil
		}
		return "", errors.New(response.Error)
	}
	pruneRestoreSnapshots(filepath.Dir(path), request.RestoreDatabase)
	return path, nil
}

// pruneRestoreSnapshots keeps the three newest snapshots of a database.
func pruneRestoreSnapshots(dir, database string) {
	matches, err := filepath.Glob(filepath.Join(dir, "pre-restore-"+database+"-*.sql"))
	if err != nil {
		return
	}
	sort.Strings(matches)
	for len(matches) > 3 {
		_ = os.Remove(matches[0])
		matches = matches[1:]
	}
}

func runDatabaseRestore(parent context.Context, request protocol.DatabaseRequest, args []string) protocol.DatabaseResponse {
	if _, err := os.Stat(filepath.Clean(request.BackupPath)); err != nil {
		return protocol.DatabaseResponse{Error: "database restore file unavailable"}
	}
	digest, err := fileSHA256Context(parent, request.BackupPath)
	if err != nil || !strings.EqualFold(digest, request.ExpectedSHA256) {
		return protocol.DatabaseResponse{Error: "database backup checksum mismatch"}
	}
	snapshot, err := preRestoreSnapshot(parent, request)
	if err != nil {
		return protocol.DatabaseResponse{Error: "the current database could not be saved before restoring, so nothing was changed: " + err.Error()}
	}
	ctx, cancel := context.WithTimeout(parent, databaseTransferTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, args[0], args[1:]...)
	command.Env = append(os.Environ(), databasePasswordEnvironment(args, request.AdminPassword))
	if databaseservice.NormalizeEngine(request.Engine) != "postgresql" {
		file, openErr := os.Open(filepath.Clean(request.BackupPath))
		if openErr != nil {
			return protocol.DatabaseResponse{Error: "database restore file unavailable"}
		}
		defer file.Close()
		command.Stdin = file
	}
	var stdout, stderr limitedDatabaseBuffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		message := databaseFailure("database restore failed", ctx, request, stderr.String())
		if snapshot != "" {
			message += "; the database as it was before the restore is saved at " + snapshot
		}
		return protocol.DatabaseResponse{Error: message}
	}
	output := "restore completed"
	if snapshot != "" {
		output += "; the database as it was before the restore is saved at " + snapshot
	}
	return protocol.DatabaseResponse{Success: true, Output: output}
}

func fileSHA256(path string) (string, error) {
	return fileSHA256Context(context.Background(), path)
}

func fileSHA256Context(ctx context.Context, path string) (string, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	buffer := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		read, readErr := file.Read(buffer)
		if read > 0 {
			if _, err := hash.Write(buffer[:read]); err != nil {
				return "", err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type limitedDatabaseBuffer struct{ bytes.Buffer }

func databasePasswordEnvironment(args []string, password string) string {
	program := ""
	if len(args) > 0 {
		program = strings.TrimSuffix(strings.ToLower(filepath.Base(args[0])), ".exe")
	}
	if program == "psql" || program == "pg_dump" {
		return "PGPASSWORD=" + password
	}
	return "MYSQL_PWD=" + password
}

func (b *limitedDatabaseBuffer) Write(value []byte) (int, error) {
	const maxBytes = 768 << 10
	if b.Len() >= maxBytes {
		return len(value), nil
	}
	remaining := maxBytes - b.Len()
	if len(value) > remaining {
		value = value[:remaining]
	}
	return b.Buffer.Write(value)
}

func quoteIdentifier(value string) string { return "`" + strings.ReplaceAll(value, "`", "``") + "`" }
func quoteString(value string) string {
	return "'" + strings.NewReplacer("\\", "\\\\", "'", "''", "\x00", "").Replace(value) + "'"
}
