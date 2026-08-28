package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

const Capability = "database_management"

type Service struct {
	Hosts       *hosts.AccessResolver
	Agents      *agent.Repository
	Credentials *credentials.Resolver
	Direct      *remote.DirectResolver
	SSH         *remote.SSHClient
	HostKey     ssh.HostKeyCallback
	Sessions    *agentsession.Manager
	Tunnel      *agenttunnel.Manager
	BackupRoots []string
}

func NewService(hostsResolver *hosts.AccessResolver, agents *agent.Repository, credentialResolver *credentials.Resolver, direct *remote.DirectResolver, sshClient *remote.SSHClient, hostKey ssh.HostKeyCallback, sessions *agentsession.Manager, tunnel *agenttunnel.Manager) *Service {
	return &Service{Hosts: hostsResolver, Agents: agents, Credentials: credentialResolver, Direct: direct, SSH: sshClient, HostKey: hostKey, Sessions: sessions, Tunnel: tunnel, BackupRoots: []string{"/opt/server-panel/acceptance/v7", "/var/lib/server-panel/data/backups"}}
}

func (s *Service) Execute(ctx context.Context, user hosts.User, hostID string, request protocol.DatabaseRequest) (protocol.DatabaseResponse, string, error) {
	if s == nil || s.Hosts == nil {
		return protocol.DatabaseResponse{}, "", ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return protocol.DatabaseResponse{}, "", ErrDenied
	}
	if err := ValidateRequest(request, s.BackupRoots); err != nil {
		return protocol.DatabaseResponse{}, "", err
	}
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") {
		if s.Agents == nil {
			return protocol.DatabaseResponse{}, "", ErrUnavailable
		}
		record, err := s.Agents.ByHost(ctx, hostID)
		if err != nil || !hasCapability(record.Identity.Capabilities, Capability) {
			return protocol.DatabaseResponse{}, "agent", ErrUnavailable
		}
		executor := &AgentExecutor{Sessions: s.Sessions, Tunnel: s.Tunnel, User: user, HostID: hostID, BackupRoots: s.BackupRoots}
		response, err := executor.Execute(ctx, request)
		return response, "agent", err
	}
	executor := &SSHExecutor{Direct: s.Direct, SSH: s.SSH, HostKey: s.HostKey, User: user, HostID: hostID, BackupRoots: s.BackupRoots}
	response, err := executor.Execute(ctx, request)
	return response, "ssh", err
}

func (s *Service) ResolveCredential(id string) (credentials.Secret, error) {
	if s == nil || s.Credentials == nil || strings.TrimSpace(id) == "" {
		return credentials.Secret{}, errors.New("database credential is required")
	}
	return s.Credentials.Resolve(strings.TrimSpace(id))
}

func hasCapability(capabilities []string, wanted string) bool {
	for _, item := range capabilities {
		if strings.EqualFold(strings.TrimSpace(item), wanted) {
			return true
		}
	}
	return false
}

type Backup struct {
	ID, HostID, Engine, Database, Path, SHA256 string
	CreatedAt                                  time.Time
}

type BackupStore interface {
	Create(context.Context, Backup) error
	Get(context.Context, string) (Backup, error)
	ListByHost(context.Context, string) ([]Backup, error)
	Delete(context.Context, string) error
}

type SQLiteBackupStore struct{ DB *sql.DB }

func NewSQLiteBackupStore(db *sql.DB) *SQLiteBackupStore { return &SQLiteBackupStore{DB: db} }

func (s *SQLiteBackupStore) Create(ctx context.Context, item Backup) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO database_backups (id,host_id,engine,database_name,path,sha256,created_at) VALUES (?,?,?,?,?,?,?)`, item.ID, item.HostID, item.Engine, item.Database, item.Path, item.SHA256, item.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}
func (s *SQLiteBackupStore) Get(ctx context.Context, id string) (Backup, error) {
	var item Backup
	var created string
	err := s.DB.QueryRowContext(ctx, `SELECT id,host_id,engine,database_name,path,sha256,created_at FROM database_backups WHERE id=?`, id).Scan(&item.ID, &item.HostID, &item.Engine, &item.Database, &item.Path, &item.SHA256, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Backup{}, errors.New("database backup does not exist")
	}
	if err != nil {
		return Backup{}, err
	}
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return item, nil
}
func (s *SQLiteBackupStore) ListByHost(ctx context.Context, hostID string) ([]Backup, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,host_id,engine,database_name,path,sha256,created_at FROM database_backups WHERE host_id=? ORDER BY created_at DESC`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Backup, 0)
	for rows.Next() {
		var item Backup
		var created string
		if err := rows.Scan(&item.ID, &item.HostID, &item.Engine, &item.Database, &item.Path, &item.SHA256, &created); err != nil {
			return nil, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		items = append(items, item)
	}
	return items, rows.Err()
}
func (s *SQLiteBackupStore) Delete(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM database_backups WHERE id=?`, id)
	return err
}
