package database

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"path"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

type Executor interface {
	AccessMode() string
	Execute(context.Context, protocol.DatabaseRequest) (protocol.DatabaseResponse, error)
}

type AgentExecutor struct {
	Sessions    *agentsession.Manager
	Tunnel      *agenttunnel.Manager
	User        hosts.User
	HostID      string
	BackupRoots []string
}

func (e *AgentExecutor) AccessMode() string { return "agent" }

func (e *AgentExecutor) Execute(ctx context.Context, request protocol.DatabaseRequest) (protocol.DatabaseResponse, error) {
	if e == nil || e.Sessions == nil || e.Tunnel == nil {
		return protocol.DatabaseResponse{}, ErrUnavailable
	}
	if request.Port == 0 {
		if NormalizeEngine(request.Engine) == "postgresql" {
			request.Port = 5432
		} else {
			request.Port = 3306
		}
	}
	if err := ValidateRequest(request, e.BackupRoots); err != nil {
		return protocol.DatabaseResponse{}, err
	}
	session, err := e.Sessions.Open(ctx, e.User, e.HostID, agentsession.Database)
	if err != nil {
		return protocol.DatabaseResponse{}, err
	}
	defer e.Sessions.Close(session.ID)
	channel, err := e.Tunnel.Open(session)
	if err != nil {
		return protocol.DatabaseResponse{}, err
	}
	defer e.Tunnel.Close(session.ID)
	payload, _ := json.Marshal(request)
	if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Database), Payload: payload}); err != nil {
		return protocol.DatabaseResponse{}, err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return protocol.DatabaseResponse{}, receiveErr
		}
		if frame.Type == "error" {
			return protocol.DatabaseResponse{}, errors.New(frame.Error)
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.DatabaseResponse
		if err := json.Unmarshal(frame.Payload, &response); err != nil {
			return protocol.DatabaseResponse{}, errors.New("database response is invalid")
		}
		if !response.Success {
			if response.Error == "" {
				response.Error = "database operation failed"
			}
			for _, classified := range []error{ErrSQLFailed, ErrSQLRejected, ErrUnavailable, ErrAuthentication, ErrConnection, ErrNotInstalled, ErrRowsUnsupported, ErrRowConflict, ErrResultTooLarge, ErrInvalid, ErrValueRejected} {
				if response.Error == classified.Error() {
					return response, classified
				}
				// A classified error may carry the database's own reason.
				if reason, ok := strings.CutPrefix(response.Error, classified.Error()+": "); ok {
					return response, fmt.Errorf("%w: %s", classified, reason)
				}
			}
			return response, errors.New(response.Error)
		}
		return response, nil
	}
}

type SSHExecutor struct {
	Direct      *remote.DirectResolver
	SSH         remote.Connector
	HostKey     ssh.HostKeyCallback
	User        hosts.User
	HostID      string
	BackupRoots []string
}

func (e *SSHExecutor) AccessMode() string { return "ssh" }

func (e *SSHExecutor) Execute(ctx context.Context, request protocol.DatabaseRequest) (protocol.DatabaseResponse, error) {
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return protocol.DatabaseResponse{}, ErrUnavailable
	}
	if request.Port == 0 {
		if NormalizeEngine(request.Engine) == "postgresql" {
			request.Port = 5432
		} else {
			request.Port = 3306
		}
	}
	if err := ValidateRequest(request, e.BackupRoots); err != nil {
		return protocol.DatabaseResponse{}, err
	}
	connection, err := e.Direct.Resolve(ctx, e.User, e.HostID)
	if err != nil {
		return protocol.DatabaseResponse{}, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return protocol.DatabaseResponse{}, err
	}
	defer client.Close()
	if request.Action == SQLAction {
		environment := "MYSQL_PWD"
		if NormalizeEngine(request.Engine) == "postgresql" {
			environment = "PGPASSWORD"
		}
		command := SQLShellCommand(request)
		out, err := runSSHWithSecretEnv(ctx, client, environment, request.AdminPassword, command)
		if err != nil {
			return protocol.DatabaseResponse{}, ClassifySQLError(out + " " + err.Error())
		}
		return ParseSQLOutput(request, out), nil
	}
	if RowAction(request.Action) {
		return ExecuteRows(request, func(sql string) (string, error) {
			command := locateClientShell("DBC", "mysql") + `; "$DBC" --protocol=tcp --host=127.0.0.1 --port=` + fmt.Sprint(request.Port) + " --user=" + shellQuote(request.AdminUsername) + " --default-character-set=utf8mb4 --batch --raw --skip-column-names --execute=" + shellQuote(sql)
			out, err := runSSHWithSecretEnv(ctx, client, "MYSQL_PWD", request.AdminPassword, command)
			if err != nil {
				return "", ClassifyCommandError(out + " " + err.Error())
			}
			return out, nil
		})
	}
	command, err := commandForWithRoots(request, e.BackupRoots)
	if err != nil {
		return protocol.DatabaseResponse{}, err
	}
	environmentName := "MYSQL_PWD"
	if NormalizeEngine(request.Engine) == "postgresql" {
		environmentName = "PGPASSWORD"
	}
	output, err := runSSHWithSecretEnv(ctx, client, environmentName, request.AdminPassword, command)
	if err != nil {
		// SSH execution errors are deliberately classified without returning
		// remote stderr verbatim. A missing client is a normal capability state
		// on a host and must not be shown as an unexplained server failure.
		failure := strings.ToLower(err.Error() + "\n" + output)
		if strings.Contains(failure, "command not found") || strings.Contains(failure, "not found") || strings.Contains(failure, "no such file or directory") {
			return protocol.DatabaseResponse{}, fmt.Errorf("%w: selected database client is unavailable", ErrNotInstalled)
		}
		return protocol.DatabaseResponse{}, ClassifyCommandError(output + " " + err.Error())
	}
	return ParseResponse(request, output), nil
}

// runSSHWithSecretEnv passes secret through SSH Setenv when accepted by sshd.
// When sshd disables AcceptEnv, it falls back to delivering the secret over
// stdin so the password never appears in the remote shell argv or /proc/pid/cmdline.
func runSSHWithSecretEnv(ctx context.Context, client *remote.SSHConnection, envName, secret, command string) (string, error) {
	out, err := client.RunWithEnv(ctx, command, map[string]string{envName: secret})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "set environment") {
		return out, err
	}
	wrapped, payload := secretStdinFallback(envName, secret, command)
	return client.RunInput(ctx, wrapped, payload)
}

func secretStdinFallback(envName, secret, command string) (string, []byte) {
	if strings.ContainsAny(secret, "\r\n") {
		encoded := base64.StdEncoding.EncodeToString([]byte(secret))
		return envName + "=$(base64 -d); export " + envName + "; " + command, []byte(encoded)
	}
	return "IFS= read -r " + envName + "; export " + envName + "; " + command, []byte(secret + "\n")
}

func commandFor(request protocol.DatabaseRequest) (string, error) {
	return commandForWithRoots(request, []string{"/opt/server-panel/acceptance/v7", "/var/lib/server-panel/data/backups"})
}

func commandForWithRoots(request protocol.DatabaseRequest, backupRoots []string) (string, error) {
	if request.Port == 0 {
		if NormalizeEngine(request.Engine) == "postgresql" {
			request.Port = 5432
		} else {
			request.Port = 3306
		}
	}
	if len(backupRoots) == 0 {
		backupRoots = []string{"/opt/server-panel/acceptance/v7", "/var/lib/server-panel/data/backups"}
	}
	if err := ValidateRequest(request, backupRoots); err != nil {
		return "", err
	}
	clientName, dumpName := "mariadb", "mariadb-dump"
	if NormalizeEngine(request.Engine) == "mysql" {
		clientName, dumpName = "mysql", "mysqldump"
	}
	if NormalizeEngine(request.Engine) == "postgresql" {
		return postgresCommandFor(request)
	}
	command, err := mysqlCommandFor(request, `"$DBC"`, `"$DBD"`)
	if err != nil {
		return "", err
	}
	// Tarball and hosting-panel installs keep their clients off PATH.
	return locateClientShell("DBC", clientName) + "; " + locateClientShell("DBD", dumpName) + "; " + command, nil
}

// AtomicDump writes a dump to a temporary file and renames it when complete, so
// a failed dump never leaves a truncated file under the backup's name.
func AtomicDump(dump, target string) string {
	partial := shellQuote(target + ".partial")
	return "{ " + dump + " > " + partial + " && mv -f " + partial + " " + shellQuote(target) + " || { rm -f " + partial + "; false; }; }"
}

// PreRestoreSnapshot is the shell step that saves the database about to be
// overwritten next to the backup, keeping three per database. A database that
// does not exist yet needs none; any other failure stops the restore.
func PreRestoreSnapshot(dump, backupPath, database string) string {
	dir := shellQuote(path.Dir(backupPath))
	name := "pre-restore-" + database + "-"
	return "S=" + dir + "/" + shellQuote(name) + "$(date +%s).sql; E=$(" + dump + " " + shellQuote(database) + " 2>&1 >\"$S\"); if [ $? -ne 0 ]; then rm -f \"$S\"; case \"$E\" in *'Unknown database'*|*'does not exist'*) ;; *) echo \"the current database could not be saved before restoring, so nothing was changed: $E\" >&2; exit 1 ;; esac; else ls -1 " + dir + "/" + shellQuote(name) + "*.sql 2>/dev/null | sort | head -n -3 | xargs -r rm -f; echo \"pre-restore snapshot: $S\" >&2; fi; "
}

func mysqlCommandFor(request protocol.DatabaseRequest, client, dump string) (string, error) {
	baseArgs := " --protocol=tcp --host=127.0.0.1 --port=" + fmt.Sprintf("%d", request.Port) + " --user=" + shellQuote(request.AdminUsername)
	args := baseArgs + " --batch --raw --skip-column-names"
	action := strings.ToLower(strings.TrimSpace(request.Action))
	switch action {
	case "status":
		return client + args + " --execute=" + shellQuote("SELECT VERSION()"), nil
	case "size":
		return client + args + " --database=" + shellQuote(request.Database) + " --execute=" + shellQuote("SELECT COALESCE(SUM(data_length+index_length),0) FROM information_schema.tables WHERE table_schema="+quoteString(request.Database)), nil
	case "list_databases":
		return client + args + " --execute=" + shellQuote("SHOW DATABASES"), nil
	case "create_database":
		return client + args + " --execute=" + shellQuote("CREATE DATABASE "+quoteIdentifier(request.Database)+" CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"), nil
	case "delete_database":
		return client + args + " --execute=" + shellQuote("DROP DATABASE "+quoteIdentifier(request.Database)), nil
	case "list_users":
		return client + args + " --execute=" + shellQuote("SELECT User,Host FROM mysql.user WHERE User NOT IN ('mariadb.sys','mysql.sys') ORDER BY User,Host"), nil
	case "list_permissions":
		return client + args + " --execute=" + shellQuote("SHOW GRANTS FOR "+mysqlAccountSpec(request.User)), nil
	case "create_user":
		return client + args + " --execute=" + shellQuote("CREATE USER "+mysqlAccountSpec(request.User)+" IDENTIFIED BY "+quoteString(request.Password)), nil
	case "update_user_password":
		return client + args + " --execute=" + shellQuote("ALTER USER "+mysqlAccountSpec(request.User)+" IDENTIFIED BY "+quoteString(request.Password)), nil
	case "delete_user":
		return client + args + " --execute=" + shellQuote("DROP USER "+mysqlAccountSpec(request.User)), nil
	case "grant":
		return client + args + " --execute=" + shellQuote("GRANT "+normalizedPermission(request.Permission)+" ON "+quoteIdentifier(request.Database)+".* TO "+mysqlAccountSpec(request.User)), nil
	case "revoke":
		return client + args + " --execute=" + shellQuote("REVOKE "+normalizedPermission(request.Permission)+" ON "+quoteIdentifier(request.Database)+".* FROM "+mysqlAccountSpec(request.User)), nil
	case "backup":
		return AtomicDump(dump+baseArgs+" --single-transaction --routines --triggers --events "+shellQuote(request.Database), request.BackupPath) + " && sha256sum " + shellQuote(request.BackupPath), nil
	case "restore":
		return PreRestoreSnapshot(dump+baseArgs, request.BackupPath, request.RestoreDatabase) + "test \"$(sha256sum " + shellQuote(request.BackupPath) + " | cut -d ' ' -f1)\" = " + shellQuote(request.ExpectedSHA256) + " && " + client + args + " " + shellQuote(request.RestoreDatabase) + " < " + shellQuote(request.BackupPath), nil
	default:
		if sql := OpsSQL(request); sql != "" {
			return client + args + " --execute=" + shellQuote(sql), nil
		}
		return "", ErrInvalid
	}
}

func postgresCommandFor(request protocol.DatabaseRequest) (string, error) {
	client := `"$DBC" --no-password --host=127.0.0.1 --port=` + fmt.Sprintf("%d", request.Port) + " --username=" + shellQuote(request.AdminUsername)
	dump := `"$DBD" --no-password --host=127.0.0.1 --port=` + fmt.Sprintf("%d", request.Port) + " --username=" + shellQuote(request.AdminUsername)
	locate := locateClientShell("DBC", "psql") + "; " + locateClientShell("DBD", "pg_dump") + "; "
	database := request.Database
	if database == "" {
		database = "postgres"
	}
	base := client + " --dbname=" + shellQuote(database)
	action := strings.ToLower(strings.TrimSpace(request.Action))
	switch action {
	case "status":
		return locate + base + " --tuples-only --no-align --command=" + shellQuote("SELECT version()"), nil
	case "size":
		return locate + base + " --tuples-only --no-align --command=" + shellQuote("SELECT COALESCE(pg_database_size(current_database()),0)"), nil
	case "list_databases":
		return locate + client + " --dbname=" + shellQuote("postgres") + " --tuples-only --no-align --command=" + shellQuote("SELECT datname FROM pg_database WHERE datistemplate=false ORDER BY datname"), nil
	case "backup":
		return locate + "mkdir -p " + shellQuote(path.Dir(request.BackupPath)) + " && " + AtomicDump(dump+" --format=p "+shellQuote(database), request.BackupPath) + " && sha256sum " + shellQuote(request.BackupPath), nil
	case "restore":
		return locate + PreRestoreSnapshot(dump+" --format=p", request.BackupPath, request.RestoreDatabase) + "test \"$(sha256sum " + shellQuote(request.BackupPath) + " | cut -d ' ' -f1)\" = " + shellQuote(request.ExpectedSHA256) + " && " + client + " " + strings.Join(PostgresRestoreOptions(), " ") + " --dbname=" + shellQuote(request.RestoreDatabase) + " --file=" + shellQuote(request.BackupPath), nil
	default:
		if sql := PostgresSQL(request); sql != "" {
			target := "postgres"
			if PostgresInDatabase(request) {
				target = database
			}
			return locate + client + " --dbname=" + shellQuote(target) + " --tuples-only --no-align --set=ON_ERROR_STOP=1 --command=" + shellQuote(sql), nil
		}
		return "", ErrInvalid
	}
}

func ParseResponse(request protocol.DatabaseRequest, output string) protocol.DatabaseResponse {
	response := protocol.DatabaseResponse{Success: true, Output: strings.TrimSpace(output)}
	if opsAction(strings.ToLower(strings.TrimSpace(request.Action))) {
		response.Rows, response.Output = parseOpsRows(output), ""
		return response
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "status") {
		response.Version = strings.TrimSpace(strings.Split(response.Output, "\n")[0])
	}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		fields := strings.Split(line, "\t")
		if strings.EqualFold(strings.TrimSpace(request.Action), "list_databases") && len(fields) > 0 && fields[0] != "" {
			response.Databases = append(response.Databases, protocol.DatabaseEntry{Name: fields[0]})
		}
		if strings.EqualFold(strings.TrimSpace(request.Action), "list_users") && len(fields) > 0 && fields[0] != "" {
			user := protocol.DatabaseUser{Name: fields[0]}
			if len(fields) > 1 {
				user.Host = fields[1]
			}
			response.Users = append(response.Users, user)
		}
		if strings.EqualFold(strings.TrimSpace(request.Action), "list_permissions") && strings.TrimSpace(line) != "" {
			response.Permissions = append(response.Permissions, protocol.DatabasePermission{Name: strings.TrimSpace(line)})
		}
	}
	return response
}

func normalizedPermission(value string) string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.Join(strings.Fields(strings.ToUpper(item)), " "); item != "" {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return "ALL PRIVILEGES"
	}
	return strings.Join(items, ", ")
}

func mysqlAccountSpec(raw string) string {
	if user, host, ok := strings.Cut(raw, "@"); ok && strings.TrimSpace(host) != "" {
		return quoteString(user) + "@" + quoteString(strings.TrimSpace(host))
	}
	return quoteString(raw) + "@'%'"
}

func quoteIdentifier(value string) string { return "`" + strings.ReplaceAll(value, "`", "``") + "`" }
func quoteString(value string) string {
	return "'" + strings.NewReplacer("\\", "\\\\", "'", "''", "\x00", "").Replace(value) + "'"
}

var shellQuote = shellquote.Quote
