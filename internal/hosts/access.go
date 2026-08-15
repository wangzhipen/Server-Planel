// Package hosts owns Host metadata and the single authorization seam used by every Host operation.
package hosts

import (
	"database/sql"
	"errors"
)

var ErrDenied = errors.New("host access denied")

type Host struct {
	ID, Name, Address, ConnectionMode string
	SSHPort                           int
	CredentialID                      string
	Enabled                           bool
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
	if user.Role == "admin" {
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
	if user.Role == "admin" {
		return host, nil
	}
	allowed, err := r.allowed(user.ID, hostID)
	if err != nil || !allowed {
		return Host{}, ErrDenied
	}
	return host, nil
}
func (r *AccessResolver) allowed(userID, hostID string) (bool, error) {
	if r.access != nil {
		return r.access(userID, hostID)
	}
	_, ok := r.assignments[userID][hostID]
	return ok, nil
}

type memoryRepository struct{ hosts map[string]Host }

func NewMemoryRepository(items ...Host) *memoryRepository {
	rows := map[string]Host{}
	for _, item := range items {
		rows[item.ID] = item
	}
	return &memoryRepository{hosts: rows}
}
func (r *memoryRepository) List() ([]Host, error) {
	output := make([]Host, 0, len(r.hosts))
	for _, host := range r.hosts {
		output = append(output, host)
	}
	return output, nil
}
func (r *memoryRepository) Get(id string) (Host, error) {
	host, ok := r.hosts[id]
	if !ok {
		return Host{}, ErrDenied
	}
	return host, nil
}

type sqliteRepository struct{ database *sql.DB }

func NewSQLiteRepository(database *sql.DB) Repository { return &sqliteRepository{database: database} }
func (r *sqliteRepository) List() ([]Host, error) {
	rows, err := r.database.Query("SELECT id,name,address,ssh_port,connection_mode,credential_id,enabled FROM hosts ORDER BY name COLLATE NOCASE,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	output := []Host{}
	for rows.Next() {
		var host Host
		var credentialID sql.NullString
		var enabled int
		if err = rows.Scan(&host.ID, &host.Name, &host.Address, &host.SSHPort, &host.ConnectionMode, &credentialID, &enabled); err != nil {
			return nil, err
		}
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
	err := r.database.QueryRow("SELECT id,name,address,ssh_port,connection_mode,credential_id,enabled FROM hosts WHERE id=?", id).Scan(&host.ID, &host.Name, &host.Address, &host.SSHPort, &host.ConnectionMode, &credentialID, &enabled)
	if err != nil {
		return Host{}, err
	}
	host.CredentialID = credentialID.String
	host.Enabled = enabled != 0
	return host, nil
}
func NewSQLiteAccessResolver(database *sql.DB) *AccessResolver {
	return &AccessResolver{repository: NewSQLiteRepository(database), access: func(userID, hostID string) (bool, error) {
		var value int
		err := database.QueryRow("SELECT 1 FROM user_host_access WHERE user_id=? AND host_id=?", userID, hostID).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil, err
	}}
}
