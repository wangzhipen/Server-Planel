// Package agentsession owns the authorization and lifecycle boundary for Agent operations.
package agentsession

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
)

var (
	ErrOffline        = errors.New("agent is offline")
	ErrInvalidPurpose = errors.New("agent session purpose is invalid")
	ErrNotFound       = errors.New("agent session is unavailable")
	ErrDenied         = errors.New("agent session access denied")
)

type Purpose string

const (
	Shell      Purpose = "shell"
	PowerShell Purpose = "powershell"
	File       Purpose = "file"
	Transfer   Purpose = "transfer"
	Operations Purpose = "operations"
	Software   Purpose = "software"
	Inventory  Purpose = "inventory"
	Docker     Purpose = "docker"
	Database   Purpose = "database"
	RDP        Purpose = "rdp"
	VNC        Purpose = "vnc"
	TCP        Purpose = "tcp"
	HTTP       Purpose = "http"
)

type hostAuthorizer interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}
type agentReader interface {
	ByHost(context.Context, string) (agent.Record, error)
}
type Session struct {
	ID, UserID, HostID, AgentID string
	Target                      string
	TargetScheme                string
	TargetMode                  string
	RequestID                   string
	Generation                  uint64
	ChannelType                 string
	Purpose                     Purpose
	// Routine: a background engine's read-only check (cmdledger.IsRoutine).
	Routine bool
	CreatedAt, LastActivity     time.Time
}
type Manager struct {
	hosts       hostAuthorizer
	agents      agentReader
	now         func() time.Time
	timeout     time.Duration
	mu          sync.Mutex
	sessions    map[string]Session
	generations map[string]uint64
}

func New(hosts hostAuthorizer, agents agentReader) *Manager {
	return &Manager{hosts: hosts, agents: agents, now: time.Now, timeout: 10 * time.Minute, sessions: map[string]Session{}, generations: map[string]uint64{}}
}

// Authorize applies Open's purpose and host-access checks without creating a
// session, so callers can reject a forbidden host before other lookups.
func (m *Manager) Authorize(user hosts.User, hostID string, purpose Purpose) error {
	if !validPurpose(purpose) {
		return ErrInvalidPurpose
	}
	host, err := m.hosts.AuthorizeHost(user, hostID)
	if err != nil || host.ConnectionMode != "agent" {
		return ErrDenied
	}
	return nil
}

func (m *Manager) Open(ctx context.Context, user hosts.User, hostID string, purpose Purpose) (Session, error) {
	if !validPurpose(purpose) {
		return Session{}, ErrInvalidPurpose
	}
	host, err := m.hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Session{}, ErrDenied
	}
	if host.ConnectionMode != "agent" {
		return Session{}, ErrDenied
	}
	record, err := m.agents.ByHost(ctx, host.ID)
	if err != nil || record.Status != "online" {
		return Session{}, ErrOffline
	}
	id, err := identifier()
	if err != nil {
		return Session{}, err
	}
	now := m.now().UTC()
	m.mu.Lock()
	key := host.ID + "\x00" + record.AgentID
	m.generations[key]++
	// The request that opened the session names it in the Agent's log too.
	requestID := logctx.RequestID(ctx)
	if requestID == "" {
		requestID = id
	}
	session := Session{ID: id, UserID: user.ID, HostID: host.ID, AgentID: record.AgentID, RequestID: requestID, Generation: m.generations[key], ChannelType: string(purpose), Purpose: purpose, Routine: cmdledger.IsRoutine(ctx), CreatedAt: now, LastActivity: now}
	m.sessions[id] = session
	m.mu.Unlock()
	return session, nil
}
func (m *Manager) Get(userID, id string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[id]
	if !ok {
		return Session{}, ErrNotFound
	}
	if session.UserID != userID {
		return Session{}, ErrDenied
	}
	if m.now().Sub(session.LastActivity) > m.timeout {
		delete(m.sessions, id)
		return Session{}, ErrNotFound
	}
	session.LastActivity = m.now().UTC()
	m.sessions[id] = session
	return session, nil
}
func (m *Manager) Close(id string) { m.mu.Lock(); delete(m.sessions, id); m.mu.Unlock() }
func (m *Manager) CloseAgent(agentID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, session := range m.sessions {
		if session.AgentID == agentID {
			delete(m.sessions, id)
		}
	}
}
func (m *Manager) Sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, session := range m.sessions {
		if m.now().Sub(session.LastActivity) > m.timeout {
			delete(m.sessions, id)
		}
	}
}
func validPurpose(value Purpose) bool {
	switch value {
	case Shell, PowerShell, File, Transfer, Operations, Software, Inventory, Docker, Database, RDP, VNC, TCP, HTTP:
		return true
	default:
		return false
	}
}
func identifier() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
