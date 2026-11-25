// Package hosts owns Host metadata and the single authorization seam used by every Host operation.
package hosts

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
)

var ErrDenied = errors.New("host access denied")

type Host struct {
	ID, Name, Address, ConnectionMode string
	OS, Environment, MonitorType      string
	SSHPort, RDPPort                  int
	CredentialID                      string
	Enabled                           bool
	CreatedAt, UpdatedAt              time.Time
}
type User struct{ ID, Role string }
type Repository interface {
	List() ([]Host, error)
	Get(string) (Host, error)
}
type AccessResolver struct {
	repository  Repository
	assignments map[string]map[string]struct{}
	access      func(string, string) (bool, error)
	levels      GrantLevelFunc
}

func NewAccessResolver(repository Repository, assignments map[string][]string) *AccessResolver {
	resolved := map[string]map[string]struct{}{}
	for user, ids := range assignments {
		resolved[user] = map[string]struct{}{}
		for _, id := range ids {
			resolved[user][id] = struct{}{}
		}
	}
	return &AccessResolver{repository: repository, assignments: resolved}
}
func (r *AccessResolver) AccessibleHosts(user User) ([]Host, error) {
	hosts, err := r.repository.List()
	if err != nil {
		return nil, err
	}
	if user.Role == "admin" || user.Role == RoleAuditor {
		return enabledHosts(hosts), nil
	}
	output := make([]Host, 0)
	for _, host := range hosts {
		allowed, err := r.allowed(user.ID, host.ID)
		if err != nil {
			return nil, err
		}
		if allowed && host.Enabled {
			output = append(output, host)
		}
	}
	return output, nil
}
func enabledHosts(hosts []Host) []Host {
	output := make([]Host, 0, len(hosts))
	for _, host := range hosts {
		if host.Enabled {
			output = append(output, host)
		}
	}
	return output
}
func (r *AccessResolver) AuthorizeHost(user User, hostID string) (Host, error) {
	host, err := r.repository.Get(hostID)
	if err != nil || !host.Enabled {
		return Host{}, ErrDenied
	}
	if user.Role == "admin" || user.Role == RoleAuditor {
		return host, nil
	}
	allowed, err := r.allowed(user.ID, hostID)
	if err != nil || !allowed {
		return Host{}, ErrDenied
	}
	return host, nil
}

// Management metadata does not grant access to a disabled host's services.
func (r *AccessResolver) ManagedHosts(user User) ([]Host, error) {
	if user.Role != "admin" {
		return r.AccessibleHosts(user)
	}
	return r.repository.List()
}
func (r *AccessResolver) ManagedHost(user User, id string) (Host, error) {
	if user.Role != "admin" {
		return r.AuthorizeHost(user, id)
	}
	host, err := r.repository.Get(id)
	if errors.Is(err, sql.ErrNoRows) {
		return Host{}, ErrHostNotFound
	}
	return host, err
}

// CredentialUsage reports how many hosts retain a reference to a credential.
// It includes disabled hosts because re-enabling one after an unsafe delete
// would still leave a broken persisted reference.
func (r *AccessResolver) CredentialUsage(credentialID string) (int, error) {
	if r == nil || r.repository == nil {
		return 0, errors.New("host repository unavailable")
	}
	credentialID = strings.TrimSpace(credentialID)
	if credentialID == "" {
		return 0, nil
	}
	items, err := r.repository.List()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, item := range items {
		if strings.TrimSpace(item.CredentialID) == credentialID {
			count++
		}
	}
	return count, nil
}
func (r *AccessResolver) allowed(userID, hostID string) (bool, error) {
	if r.levels != nil {
		level, err := r.levels(userID, hostID)
		return level > LevelNone, err
	}
	if r.access != nil {
		return r.access(userID, hostID)
	}
	_, ok := r.assignments[userID][hostID]
	return ok, nil
}

type memoryRepository struct {
	mu    sync.RWMutex
	hosts map[string]Host
}

func NewMemoryRepository(items ...Host) *memoryRepository {
	rows := map[string]Host{}
	for _, item := range items {
		rows[item.ID] = item
	}
	return &memoryRepository{hosts: rows}
}
func (r *memoryRepository) List() ([]Host, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	output := make([]Host, 0, len(r.hosts))
	for _, host := range r.hosts {
		output = append(output, host)
	}
	return output, nil
}
func (r *memoryRepository) Get(id string) (Host, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	host, ok := r.hosts[id]
	if !ok {
		return Host{}, ErrDenied
	}
	return host, nil
}
func (r *memoryRepository) Create(_ context.Context, host Host) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.hosts[host.ID]; exists {
		return errors.New("host already exists")
	}
	r.hosts[host.ID] = host
	return nil
}
func (r *memoryRepository) Update(_ context.Context, host Host) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.hosts[host.ID]; !exists {
		return ErrDenied
	}
	r.hosts[host.ID] = host
	return nil
}
func (r *memoryRepository) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.hosts[id]; !exists {
		return ErrDenied
	}
	delete(r.hosts, id)
	return nil
}

type sqliteRepository struct{ database *sql.DB }

func NewSQLiteRepository(database *sql.DB) Repository { return &sqliteRepository{database: database} }
func (r *sqliteRepository) List() ([]Host, error) {
	rows, err := r.database.Query("SELECT id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at FROM hosts ORDER BY name COLLATE NOCASE,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	output := []Host{}
	for rows.Next() {
		var host Host
		var credentialID sql.NullString
		var enabled int
		var createdAt, updatedAt string
		if err = rows.Scan(&host.ID, &host.Name, &host.Address, &host.SSHPort, &host.RDPPort, &host.OS, &host.Environment, &host.MonitorType, &host.ConnectionMode, &credentialID, &enabled, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		host.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		host.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		host.CredentialID = credentialID.String
		host.Enabled = enabled != 0
		output = append(output, host)
	}
	return output, rows.Err()
}
func (r *sqliteRepository) Get(id string) (Host, error) {
	var host Host
	var credentialID sql.NullString
	var enabled int
	var createdAt, updatedAt string
	err := r.database.QueryRow("SELECT id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at FROM hosts WHERE id=?", id).Scan(&host.ID, &host.Name, &host.Address, &host.SSHPort, &host.RDPPort, &host.OS, &host.Environment, &host.MonitorType, &host.ConnectionMode, &credentialID, &enabled, &createdAt, &updatedAt)
	if err != nil {
		return Host{}, err
	}
	host.CredentialID = credentialID.String
	host.Enabled = enabled != 0
	host.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	host.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return host, nil
}
func (r *sqliteRepository) Create(ctx context.Context, host Host) error {
	_, err := r.database.ExecContext(ctx, `INSERT INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, host.ID, host.Name, host.Address, host.SSHPort, host.RDPPort, host.OS, host.Environment, host.MonitorType, host.ConnectionMode, nullIfEmpty(host.CredentialID), boolValue(host.Enabled), host.CreatedAt.Format(time.RFC3339Nano), host.UpdatedAt.Format(time.RFC3339Nano))
	return err
}
func (r *sqliteRepository) Update(ctx context.Context, host Host) error {
	result, err := r.database.ExecContext(ctx, `UPDATE hosts SET name=?,address=?,ssh_port=?,rdp_port=?,os=?,environment=?,monitor_type=?,connection_mode=?,credential_id=?,enabled=?,updated_at=? WHERE id=?`, host.Name, host.Address, host.SSHPort, host.RDPPort, host.OS, host.Environment, host.MonitorType, host.ConnectionMode, nullIfEmpty(host.CredentialID), boolValue(host.Enabled), host.UpdatedAt.Format(time.RFC3339Nano), host.ID)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		return ErrDenied
	}
	return nil
}
func (r *sqliteRepository) Delete(ctx context.Context, id string) error {
	if r == nil || r.database == nil {
		return ErrDenied
	}
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A host can own an Agent record and user grants. These tables predate the
	// host repository and their foreign keys intentionally remain compatible with
	// existing databases, so clean the dependants in the same transaction before
	// removing the host. Optional deletes keep the small repository test fixture
	// (which only creates hosts) valid while production migrations always create
	// all three tables.
	for _, statement := range []string{
		"DELETE FROM agent_assets WHERE agent_id IN (SELECT agent_id FROM agents WHERE host_id=?)",
		"DELETE FROM agents WHERE host_id=?",
		"DELETE FROM user_host_access WHERE host_id=?",
		"DELETE FROM user_host_permissions WHERE host_id=?",
	} {
		if _, err = tx.ExecContext(ctx, statement, id); err != nil && !isMissingSQLiteTable(err) {
			return err
		}
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM hosts WHERE id=?", id)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		return ErrDenied
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return nil
}

func isMissingSQLiteTable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}
func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func boolValue(value bool) int {
	if value {
		return 1
	}
	return 0
}

// NewSQLiteService builds the host write service over the same durable store
// used by the access resolver.
func NewSQLiteService(database *sql.DB) *Service {
	return NewService(&sqliteRepository{database: database})
}

func NewSQLiteAccessResolver(database *sql.DB) *AccessResolver {
	return &AccessResolver{repository: NewSQLiteRepository(database), levels: sqlGrantLevel(database, func(int) string { return "?" }), access: func(userID, hostID string) (bool, error) {
		var value int
		err := database.QueryRow("SELECT 1 FROM user_host_permissions WHERE user_id=? AND host_id=?", userID, hostID).Scan(&value)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		err = database.QueryRow("SELECT 1 FROM user_host_access WHERE user_id=? AND host_id=?", userID, hostID).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil, err
	}}
}
