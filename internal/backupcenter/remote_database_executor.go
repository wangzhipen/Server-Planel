package backupcenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/google/uuid"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const defaultRemoteDatabaseBackupRoot = "/var/lib/server-panel/data/backups"

// RemoteDatabaseExecutorOptions contains only server-side transport seams.
// Database credentials are resolved per operation and are never retained in
// this object.
type RemoteDatabaseExecutorOptions struct {
	Hosts       *hosts.AccessResolver
	Agents      *agent.Repository
	Credentials *credentials.Resolver
	Direct      *remote.DirectResolver
	SSH         *remote.SSHClient
	HostKey     ssh.HostKeyCallback
	Sessions    *agentsession.Manager
	Tunnel      *agenttunnel.Manager
}

// RemoteDatabaseExecutor is the production adapter for typed database backup
// and restore. It supports either an authorized Agent tunnel or Direct SSH;
// the selected channel is derived from persisted Host state, not the request.
type RemoteDatabaseExecutor struct {
	Hosts       *hosts.AccessResolver
	Agents      *agent.Repository
	Credentials *credentials.Resolver
	Direct      *remote.DirectResolver
	SSH         *remote.SSHClient
	HostKey     ssh.HostKeyCallback
	Sessions    *agentsession.Manager
	Tunnel      *agenttunnel.Manager
}

func NewRemoteDatabaseExecutor(options RemoteDatabaseExecutorOptions) *RemoteDatabaseExecutor {
	return &RemoteDatabaseExecutor{
		Hosts: options.Hosts, Agents: options.Agents, Credentials: options.Credentials,
		Direct: options.Direct, SSH: options.SSH, HostKey: options.HostKey,
		Sessions: options.Sessions, Tunnel: options.Tunnel,
	}
}

type remoteDatabaseSource struct {
	source   Source
	engine   string
	port     int
	username string
	password string
}

func (e *RemoteDatabaseExecutor) sourceConfig(source Source) (remoteDatabaseSource, error) {
	if e == nil || e.Credentials == nil || source.Kind != SourceDatabase || strings.TrimSpace(source.HostID) == "" || strings.TrimSpace(source.CredentialID) == "" {
		return remoteDatabaseSource{}, ErrUnavailable
	}
	engine := strings.ToLower(strings.TrimSpace(source.Engine))
	if engine == "postgres" || engine == "postgresql" {
		engine = "postgresql"
	} else if engine != "mysql" && engine != "mariadb" {
		return remoteDatabaseSource{}, ErrInvalid
	}
	if !validDatabaseIdentifier(source.Database) {
		return remoteDatabaseSource{}, ErrInvalid
	}
	port := source.Port
	if port == 0 {
		if engine == "postgresql" {
			port = 5432
		} else {
			port = 3306
		}
	}
	if port < 1 || port > 65535 {
		return remoteDatabaseSource{}, ErrInvalid
	}
	secret, err := e.Credentials.Resolve(strings.TrimSpace(source.CredentialID))
	if err != nil || !validDatabaseIdentifier(secret.Username) || !validDatabasePassword(secret.Password) {
		return remoteDatabaseSource{}, ErrInvalid
	}
	source.Engine = engine
	source.Port = port
	return remoteDatabaseSource{source: source, engine: engine, port: port, username: secret.Username, password: secret.Password}, nil
}

func validDatabasePassword(value string) bool {
	if value == "" || len(value) > 256 {
		return false
	}
	return !strings.ContainsAny(value, "\x00\r\n")
}

func (e *RemoteDatabaseExecutor) authorizedMode(ctx context.Context, actor hosts.User, hostID string) (hosts.Host, string, error) {
	if e == nil || e.Hosts == nil {
		return hosts.Host{}, "", ErrUnavailable
	}
	host, err := e.Hosts.AuthorizeHost(actor, hostID)
	if err != nil {
		return hosts.Host{}, "", ErrRestoreNotAllowed
	}
	if host.ConnectionMode == "agent" {
		if e.Agents == nil {
			return hosts.Host{}, "", ErrUnavailable
		}
		record, recordErr := e.Agents.ByHost(ctx, host.ID)
		if recordErr != nil || record.Status != "online" || !hasCapability(record.Identity.Capabilities, "database_management") {
			return hosts.Host{}, "", ErrUnsupported
		}
		return host, "agent", nil
	}
	if host.ConnectionMode == "direct" {
		return host, "direct", nil
	}
	return hosts.Host{}, "", ErrUnsupported
}

func hasCapability(capabilities []string, expected string) bool {
	for _, capability := range capabilities {
		if strings.EqualFold(strings.TrimSpace(capability), expected) {
			return true
		}
	}
	return false
}

func (e *RemoteDatabaseExecutor) Preflight(ctx context.Context, actor hosts.User, source Source) (map[string]string, error) {
	cfg, err := e.sourceConfig(source)
	if err != nil {
		return nil, err
	}
	_, mode, err := e.authorizedMode(ctx, actor, source.HostID)
	if err != nil {
		return nil, err
	}
	if mode == "agent" {
		_, err = e.agentDatabaseRequest(ctx, actor, cfg, protocol.DatabaseRequest{Action: "status", Engine: cfg.engine, Port: cfg.port, AdminUsername: cfg.username, AdminPassword: cfg.password, Database: cfg.source.Database})
	} else {
		_, err = e.directDatabaseRequest(ctx, actor, cfg, protocol.DatabaseRequest{Action: "status", Engine: cfg.engine, Port: cfg.port, AdminUsername: cfg.username, AdminPassword: cfg.password, Database: cfg.source.Database})
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"engine": cfg.engine, "port": strconv.Itoa(cfg.port), "detail": "数据库连接与版本探测通过"}, nil
}

func (e *RemoteDatabaseExecutor) Backup(ctx context.Context, actor hosts.User, source Source, destination string) (result DatabaseBackupResult, resultErr error) {
	cfg, err := e.sourceConfig(source)
	if err != nil {
		return DatabaseBackupResult{}, err
	}
	if strings.TrimSpace(destination) == "" {
		return DatabaseBackupResult{}, ErrInvalid
	}
	_, mode, err := e.authorizedMode(ctx, actor, source.HostID)
	if err != nil {
		return DatabaseBackupResult{}, err
	}
	remotePath, err := e.prepareRemotePath(ctx, actor, cfg, mode, "backup")
	defer func() {
		if remotePath == "" {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if cleanupErr := e.removeRemote(cleanupCtx, actor, cfg, mode, remotePath); cleanupErr != nil {
			resultErr = errors.Join(resultErr, errors.New("database operation may have completed but private staging cleanup failed; verify before retry"))
		}
	}()
	if err != nil {
		return DatabaseBackupResult{}, err
	}
	request := protocol.DatabaseRequest{Action: "backup", Engine: cfg.engine, Port: cfg.port, AdminUsername: cfg.username, AdminPassword: cfg.password, Database: cfg.source.Database, BackupPath: remotePath}
	if mode == "agent" {
		if _, err = e.agentDatabaseRequest(ctx, actor, cfg, request); err != nil {
			return DatabaseBackupResult{}, err
		}
		if err = e.downloadAgentFile(ctx, actor, source.HostID, remotePath, destination); err != nil {
			return DatabaseBackupResult{}, err
		}
	} else {
		if _, err = e.directDatabaseRequest(ctx, actor, cfg, request); err != nil {
			return DatabaseBackupResult{}, err
		}
		if err = e.downloadDirectFile(ctx, actor, cfg, remotePath, destination); err != nil {
			return DatabaseBackupResult{}, err
		}
	}
	checksum, size, err := sha256FileContext(ctx, destination)
	if err != nil || size <= 0 {
		if err == nil {
			err = ErrChecksum
		}
		return DatabaseBackupResult{}, err
	}
	return DatabaseBackupResult{Size: size, Checksum: checksum, Format: "sql", Metadata: map[string]string{"engine": cfg.engine, "port": strconv.Itoa(cfg.port), "remoteMode": mode}}, nil
}

func (e *RemoteDatabaseExecutor) Restore(ctx context.Context, actor hosts.User, source Source, artifactPath, targetDatabase string) (resultErr error) {
	cfg, err := e.sourceConfig(source)
	if err != nil {
		return err
	}
	if !validDatabaseIdentifier(targetDatabase) || strings.TrimSpace(artifactPath) == "" {
		return ErrInvalid
	}
	_, size, err := sha256FileContext(ctx, artifactPath)
	if err != nil || size <= 0 {
		// The service verifies the persisted artifact checksum before this seam.
		// Re-checking size/readability here is still required for a remote call.
		if err == nil {
			err = ErrChecksum
		}
		return err
	}
	_, mode, err := e.authorizedMode(ctx, actor, source.HostID)
	if err != nil {
		return err
	}
	remotePath, err := e.prepareRemotePath(ctx, actor, cfg, mode, "restore")
	defer func() {
		if remotePath == "" {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if cleanupErr := e.removeRemote(cleanupCtx, actor, cfg, mode, remotePath); cleanupErr != nil {
			resultErr = errors.Join(resultErr, errors.New("database operation may have completed but private staging cleanup failed; verify before retry"))
		}
	}()
	if err != nil {
		return err
	}
	if mode == "agent" {
		if err = e.uploadAgentFile(ctx, actor, source.HostID, remotePath, artifactPath); err != nil {
			return err
		}
	} else {
		if err = e.uploadDirectFile(ctx, actor, cfg, remotePath, artifactPath); err != nil {
			return err
		}
	}
	request := protocol.DatabaseRequest{Action: "restore", Engine: cfg.engine, Port: cfg.port, AdminUsername: cfg.username, AdminPassword: cfg.password, Database: cfg.source.Database, RestoreDatabase: targetDatabase, BackupPath: remotePath, ExpectedSHA256: mustFileSHA256(ctx, artifactPath), Confirm: true}
	if mode == "agent" {
		_, err = e.agentDatabaseRequest(ctx, actor, cfg, request)
	} else {
		_, err = e.directDatabaseRequest(ctx, actor, cfg, request)
	}
	return err
}

func (e *RemoteDatabaseExecutor) VerifyRestore(ctx context.Context, actor hosts.User, source Source, targetDatabase string) error {
	if !validDatabaseIdentifier(targetDatabase) {
		return ErrInvalid
	}
	cfg, err := e.sourceConfig(source)
	if err != nil {
		return err
	}
	_, mode, err := e.authorizedMode(ctx, actor, source.HostID)
	if err != nil {
		return err
	}
	request := protocol.DatabaseRequest{Action: "list_databases", Engine: cfg.engine, Port: cfg.port, AdminUsername: cfg.username, AdminPassword: cfg.password, Database: targetDatabase}
	invoke := func(r protocol.DatabaseRequest) (protocol.DatabaseResponse, error) {
		if mode == "agent" {
			return e.agentDatabaseRequest(ctx, actor, cfg, r)
		}
		return e.directDatabaseRequest(ctx, actor, cfg, r)
	}
	listed, err := invoke(request)
	if err != nil {
		return err
	}
	if !restoreDatabaseListed(listed, targetDatabase) {
		return errors.New("restored target database is missing or inaccessible")
	}
	// A target-bound connection also fails if it vanished after the listing.
	request.Action = "size"
	_, err = invoke(request)
	return err
}

func restoreDatabaseListed(response protocol.DatabaseResponse, target string) bool {
	for _, name := range response.Databases {
		if name.Name == target {
			return true
		}
	}
	for _, name := range strings.Split(strings.TrimSpace(response.Output), "\n") {
		if strings.TrimSpace(name) == target {
			return true
		}
	}
	return false
}

// Direct SSH staging belongs to the authenticated login user. Do not require
// root access to /var/lib or grant a guest extra privileges for backup files.
func (e *RemoteDatabaseExecutor) prepareRemotePath(ctx context.Context, actor hosts.User, cfg remoteDatabaseSource, mode, operation string) (string, error) {
	if mode == "agent" {
		return path.Join(defaultRemoteDatabaseBackupRoot, "v88-"+operation+"-"+uuid.NewString()+".sql"), nil
	}
	if e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return "", ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, actor, cfg.source.HostID)
	if err != nil {
		return "", err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return "", err
	}
	defer closeDatabaseConnectionOnCancel(ctx, client)()
	files, err := client.OpenSFTP()
	if err != nil {
		return "", err
	}
	defer files.Close()
	home, err := files.Getwd()
	if err != nil {
		return "", err
	}
	remote, err := privateDatabaseStagePath(home, uuid.NewString())
	if err != nil {
		return "", err
	}
	// mkdir without -p fails on collisions; umask protects the directory from
	// its first creation, before a dump or credential-bearing SQL is written.
	if _, statErr := files.Lstat(path.Dir(remote)); !os.IsNotExist(statErr) {
		return "", ErrInvalid
	}
	if _, err = client.Run(ctx, "umask 077; mkdir -- "+shellQuote(path.Dir(remote))); err != nil {
		// Return the known identity even if the mkdir response was lost so the
		// caller performs bounded cleanup after its failure.
		return remote, err
	}
	return remote, nil
}

func privateDatabaseStagePath(home, identity string) (string, error) {
	if !path.IsAbs(home) || path.Clean(home) != home || home == "/" || len(home) > 1024 || strings.ContainsAny(home, "\x00\r\n") {
		return "", ErrInvalid
	}
	id, err := uuid.Parse(identity)
	if err != nil || id.String() != identity {
		return "", ErrInvalid
	}
	return path.Join(home, ".server-panel-db-"+identity, "database.sql"), nil
}

func ownedPrivateDatabaseStage(remotePath string) bool {
	if path.Base(remotePath) != "database.sql" {
		return false
	}
	parent := path.Base(path.Dir(remotePath))
	if !strings.HasPrefix(parent, ".server-panel-db-") {
		return false
	}
	id := strings.TrimPrefix(parent, ".server-panel-db-")
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

func (e *RemoteDatabaseExecutor) agentDatabaseRequest(ctx context.Context, actor hosts.User, cfg remoteDatabaseSource, request protocol.DatabaseRequest) (protocol.DatabaseResponse, error) {
	if e == nil || e.Sessions == nil || e.Tunnel == nil {
		return protocol.DatabaseResponse{}, ErrUnavailable
	}
	session, err := e.Sessions.Open(ctx, actor, cfg.source.HostID, agentsession.Database)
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
	if err = channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Database), Payload: payload}); err != nil {
		return protocol.DatabaseResponse{}, err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return protocol.DatabaseResponse{}, receiveErr
		}
		if frame.Type == "error" {
			return protocol.DatabaseResponse{}, errors.New("database operation failed")
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.DatabaseResponse
		if json.Unmarshal(frame.Payload, &response) != nil {
			return protocol.DatabaseResponse{}, errors.New("database response is invalid")
		}
		if !response.Success {
			if response.Error != "" {
				return response, errors.New(response.Error)
			}
			return response, errors.New("database operation failed")
		}
		return response, nil
	}
}

func (e *RemoteDatabaseExecutor) directDatabaseRequest(ctx context.Context, actor hosts.User, cfg remoteDatabaseSource, request protocol.DatabaseRequest) (protocol.DatabaseResponse, error) {
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return protocol.DatabaseResponse{}, ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, actor, cfg.source.HostID)
	if err != nil {
		return protocol.DatabaseResponse{}, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return protocol.DatabaseResponse{}, err
	}
	defer closeDatabaseConnectionOnCancel(ctx, client)()
	command, err := remoteDatabaseCommand(request)
	if err != nil {
		return protocol.DatabaseResponse{}, err
	}
	environmentName := "MYSQL_PWD"
	if cfg.engine == "postgresql" {
		environmentName = "PGPASSWORD"
	}
	output, runErr := client.RunWithEnv(ctx, command, map[string]string{environmentName: cfg.password})
	if runErr != nil && strings.Contains(strings.ToLower(runErr.Error()), "set environment") {
		output, runErr = client.Run(ctx, "export "+environmentName+"="+shellQuote(cfg.password)+"; "+command)
	}
	if runErr != nil {
		return protocol.DatabaseResponse{}, fmt.Errorf("database operation failed: %w", runErr)
	}
	return protocol.DatabaseResponse{Success: true, Output: strings.TrimSpace(output)}, nil
}

func remoteDatabaseCommand(request protocol.DatabaseRequest) (string, error) {
	if request.Port == 0 {
		if request.Engine == "postgresql" {
			request.Port = 5432
		} else {
			request.Port = 3306
		}
	}
	if !validDatabaseIdentifier(request.AdminUsername) || !validDatabaseIdentifier(request.Database) || request.Port < 1 || request.Port > 65535 {
		return "", ErrInvalid
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if request.Engine == "postgresql" {
		client := "psql --no-password --host=127.0.0.1 --port=" + strconv.Itoa(request.Port) + " --username=" + shellQuote(request.AdminUsername)
		dump := "pg_dump --no-password --host=127.0.0.1 --port=" + strconv.Itoa(request.Port) + " --username=" + shellQuote(request.AdminUsername)
		database := request.Database
		base := client + " --dbname=" + shellQuote(database)
		switch action {
		case "size":
			return base + " --tuples-only --no-align --command=" + shellQuote("SELECT pg_database_size(current_database())"), nil
		case "list_databases":
			return client + " --dbname=postgres --tuples-only --no-align --command=" + shellQuote("SELECT datname FROM pg_database WHERE datistemplate=false ORDER BY datname"), nil
		case "status":
			return base + " --tuples-only --no-align --command=" + shellQuote("SELECT version()"), nil
		case "backup":
			return "mkdir -p " + shellQuote(path.Dir(request.BackupPath)) + " && " + databaseservice.AtomicDump(dump+" --format=p "+shellQuote(database), request.BackupPath), nil
		case "restore":
			if !validDatabaseIdentifier(request.RestoreDatabase) || !safeSHA256(request.ExpectedSHA256) {
				return "", ErrInvalid
			}
			return databaseservice.PreRestoreSnapshot(dump+" --format=p", request.BackupPath, request.RestoreDatabase) + "test \"$(sha256sum " + shellQuote(request.BackupPath) + " | cut -d ' ' -f1)\" = " + shellQuote(request.ExpectedSHA256) + " && " + client + " " + strings.Join(databaseservice.PostgresRestoreOptions(), " ") + " --dbname=" + shellQuote(request.RestoreDatabase) + " --file=" + shellQuote(request.BackupPath), nil
		default:
			return "", ErrInvalid
		}
	}
	clientName, dumpName := "mariadb", "mariadb-dump"
	if request.Engine == "mysql" {
		clientName, dumpName = "mysql", "mysqldump"
	}
	client := clientName + " --protocol=tcp --host=127.0.0.1 --port=" + strconv.Itoa(request.Port) + " --user=" + shellQuote(request.AdminUsername)
	dump := dumpName + " --protocol=tcp --host=127.0.0.1 --port=" + strconv.Itoa(request.Port) + " --user=" + shellQuote(request.AdminUsername)
	switch action {
	case "list_databases":
		return client + " --batch --raw --skip-column-names --execute=" + shellQuote("SHOW DATABASES"), nil
	case "size":
		return client + " --database=" + shellQuote(request.Database) + " --batch --raw --skip-column-names --execute=" + shellQuote("SELECT COALESCE(SUM(data_length+index_length),0) FROM information_schema.tables WHERE table_schema=DATABASE()"), nil
	case "status":
		return client + " --batch --raw --skip-column-names --execute=" + shellQuote("SELECT VERSION()"), nil
	case "backup":
		return "mkdir -p " + shellQuote(path.Dir(request.BackupPath)) + " && " + databaseservice.AtomicDump(dump+" --single-transaction --routines --triggers --events "+shellQuote(request.Database), request.BackupPath), nil
	case "restore":
		if !validDatabaseIdentifier(request.RestoreDatabase) || !safeSHA256(request.ExpectedSHA256) {
			return "", ErrInvalid
		}
		return databaseservice.PreRestoreSnapshot(dump, request.BackupPath, request.RestoreDatabase) + "test \"$(sha256sum " + shellQuote(request.BackupPath) + " | cut -d ' ' -f1)\" = " + shellQuote(request.ExpectedSHA256) + " && " + client + " " + shellQuote(request.RestoreDatabase) + " < " + shellQuote(request.BackupPath), nil
	default:
		return "", ErrInvalid
	}
}

func (e *RemoteDatabaseExecutor) downloadDirectFile(ctx context.Context, actor hosts.User, cfg remoteDatabaseSource, remotePath, destination string) error {
	connection, err := e.Direct.Resolve(ctx, actor, cfg.source.HostID)
	if err != nil {
		return err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return err
	}
	defer closeDatabaseConnectionOnCancel(ctx, client)()
	sftpClient, err := client.OpenSFTP()
	if err != nil {
		return err
	}
	defer sftpClient.Close()
	return copySFTPToLocal(ctx, sftpClient, remotePath, destination)
}

func (e *RemoteDatabaseExecutor) uploadDirectFile(ctx context.Context, actor hosts.User, cfg remoteDatabaseSource, remotePath, source string) error {
	connection, err := e.Direct.Resolve(ctx, actor, cfg.source.HostID)
	if err != nil {
		return err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return err
	}
	defer closeDatabaseConnectionOnCancel(ctx, client)()
	sftpClient, err := client.OpenSFTP()
	if err != nil {
		return err
	}
	defer sftpClient.Close()
	return copyLocalToSFTP(ctx, sftpClient, source, remotePath)
}

func copySFTPToLocal(ctx context.Context, client *sftp.Client, remotePath, destination string) error {
	remoteFile, err := client.Open(remotePath)
	if err != nil {
		return err
	}
	defer remoteFile.Close()
	localFile, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer localFile.Close()
	buffer := make([]byte, 64*1024)
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		n, readErr := remoteFile.Read(buffer)
		if n > 0 {
			if _, err = localFile.Write(buffer[:n]); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return localFile.Sync()
		}
		if readErr != nil {
			return readErr
		}
	}
}

func copyLocalToSFTP(ctx context.Context, client *sftp.Client, source, remotePath string) error {
	localFile, err := os.Open(source)
	if err != nil {
		return err
	}
	defer localFile.Close()
	remoteFile, err := client.OpenFile(remotePath, os.O_CREATE|os.O_WRONLY|os.O_EXCL)
	if err != nil {
		return err
	}
	defer remoteFile.Close()
	buffer := make([]byte, 64*1024)
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		n, readErr := localFile.Read(buffer)
		if n > 0 {
			if _, err = remoteFile.Write(buffer[:n]); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return remoteFile.Sync()
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (e *RemoteDatabaseExecutor) downloadAgentFile(ctx context.Context, actor hosts.User, hostID, remotePath, destination string) error {
	return e.withAgentFileChannel(ctx, actor, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		payload, _ := json.Marshal(protocol.FileRequest{Action: "download", Path: remotePath, Offset: 0, Length: 64 * 1024})
		if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: sessionID, Purpose: string(agentsession.File), Payload: payload}); err != nil {
			return err
		}
		file, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return err
		}
		defer file.Close()
		var expectedSequence uint64
		var expectedOffset int64
		for {
			frame, receiveErr := channel.Receive(ctx)
			if receiveErr != nil {
				return receiveErr
			}
			if frame.Type == "error" {
				return errors.New("database backup download failed")
			}
			if frame.Type != "data" {
				continue
			}
			var message struct {
				Action   string          `json:"action"`
				Sequence uint64          `json:"sequence"`
				Offset   int64           `json:"offset"`
				Data     json.RawMessage `json:"data"`
			}
			if json.Unmarshal(frame.Payload, &message) != nil {
				return errors.New("database backup download response is invalid")
			}
			if message.Action == "download.finalize" {
				return file.Sync()
			}
			if message.Action != "download.chunk" || message.Sequence != expectedSequence || message.Offset != expectedOffset {
				return errors.New("database backup download sequence is invalid")
			}
			var data []byte
			if json.Unmarshal(message.Data, &data) != nil || len(data) == 0 || len(data) > 64*1024 {
				return errors.New("database backup download chunk is invalid")
			}
			if _, err = file.Write(data); err != nil {
				return err
			}
			expectedSequence++
			expectedOffset += int64(len(data))
		}
	})
}

func (e *RemoteDatabaseExecutor) uploadAgentFile(ctx context.Context, actor hosts.User, hostID, remotePath, source string) error {
	return e.withAgentFileChannel(ctx, actor, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		file, err := os.Open(source)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || info.Size() <= 0 {
			return ErrInvalid
		}
		if err = sendAgentFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.begin", Path: remotePath, Size: info.Size()}); err != nil {
			return err
		}
		buffer := make([]byte, 64*1024)
		var offset int64
		var sequence uint64
		hash := sha256.New()
		for {
			n, readErr := file.Read(buffer)
			if n > 0 {
				chunk := append([]byte(nil), buffer[:n]...)
				encoded, marshalErr := json.Marshal(chunk)
				if marshalErr != nil {
					return marshalErr
				}
				if _, writeErr := hash.Write(chunk); writeErr != nil {
					return writeErr
				}
				if err = sendAgentFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.chunk", Offset: offset, Sequence: sequence, Data: encoded}); err != nil {
					return err
				}
				offset += int64(n)
				sequence++
			}
			if errors.Is(readErr, io.EOF) {
				return sendAgentFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.finalize", Checksum: hex.EncodeToString(hash.Sum(nil)), Size: offset})
			}
			if readErr != nil {
				return readErr
			}
		}
	})
}

func (e *RemoteDatabaseExecutor) withAgentFileChannel(ctx context.Context, actor hosts.User, hostID string, fn func(*agenttunnel.Channel, string) error) error {
	if e == nil || e.Sessions == nil || e.Tunnel == nil {
		return ErrUnavailable
	}
	session, err := e.Sessions.Open(ctx, actor, hostID, agentsession.File)
	if err != nil {
		return err
	}
	defer e.Sessions.Close(session.ID)
	channel, err := e.Tunnel.Open(session)
	if err != nil {
		return err
	}
	defer e.Tunnel.Close(session.ID)
	return fn(channel, session.ID)
}

func sendAgentFileRequest(ctx context.Context, channel *agenttunnel.Channel, sessionID string, request protocol.FileRequest) error {
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if err = channel.Send(protocol.TunnelFrame{Type: "data", SessionID: sessionID, Purpose: string(agentsession.File), Payload: payload}); err != nil {
		return err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return receiveErr
		}
		if frame.Type == "error" {
			return errors.New("database file operation failed")
		}
		if frame.Type != "data" {
			continue
		}
		var result struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(frame.Payload, &result) != nil {
			return errors.New("database file response is invalid")
		}
		if result.Error != "" {
			return errors.New("database file operation failed")
		}
		return nil
	}
}

type databaseStageRemover interface {
	Remove(string) error
	RemoveDirectory(string) error
}

func cleanupDatabaseStage(files databaseStageRemover, remotePath string) error {
	fileErr := files.Remove(remotePath)
	if os.IsNotExist(fileErr) {
		fileErr = nil
	}
	var dirErr error
	if ownedPrivateDatabaseStage(remotePath) {
		dirErr = files.RemoveDirectory(path.Dir(remotePath))
		if os.IsNotExist(dirErr) {
			dirErr = nil
		}
	}
	return errors.Join(fileErr, dirErr)
}

func (e *RemoteDatabaseExecutor) removeRemote(ctx context.Context, actor hosts.User, cfg remoteDatabaseSource, mode, remotePath string) error {
	if remotePath == "" {
		return nil
	}
	if mode == "agent" {
		return e.withAgentFileChannel(ctx, actor, cfg.source.HostID, func(channel *agenttunnel.Channel, sessionID string) error {
			return sendAgentFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "delete", Path: remotePath})
		})
	}
	if e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, actor, cfg.source.HostID)
	if err != nil {
		return err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return err
	}
	defer closeDatabaseConnectionOnCancel(ctx, client)()
	files, err := client.OpenSFTP()
	if err != nil {
		return err
	}
	defer files.Close()
	return cleanupDatabaseStage(files, remotePath)
}

var shellQuote = shellquote.Quote

func safeSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range strings.ToLower(value) {
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
			return false
		}
	}
	return true
}
func mustFileSHA256(ctx context.Context, filePath string) string {
	digest, _, err := sha256FileContext(ctx, filePath)
	if err != nil {
		return ""
	}
	return digest
}

var _ DatabaseExecutor = (*RemoteDatabaseExecutor)(nil)

// Each caller owns this SSH transport. The same once guard handles cancellation
// and normal return, waiting for an in-progress Close instead of racing Close.
func closeDatabaseConnectionOnCancel(ctx context.Context, client io.Closer) func() {
	var once sync.Once
	close := func() { once.Do(func() { _ = client.Close() }) }
	stop := context.AfterFunc(ctx, close)
	return func() { stop(); close() }
}
