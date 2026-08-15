// Package agent owns one-time registration, credential authentication, liveness, and the latest Agent sample.
package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var (
	ErrRegistration    = errors.New("agent registration is invalid")
	ErrUnauthorized    = errors.New("agent credential is invalid")
	ErrHostUnavailable = errors.New("agent host is unavailable")
)

const OfflineAfter = 60 * time.Second

type Record struct {
	AgentID, HostID, Version, Status string
	LastHeartbeat                    time.Time
	Identity                         protocol.Identity
	LatestSample                     json.RawMessage
}
type Repository struct {
	database *sql.DB
	now      func() time.Time
}

func NewRepository(database *sql.DB) *Repository {
	return &Repository{database: database, now: time.Now}
}
func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func secret() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}
func (r *Repository) Issue(ctx context.Context, host hosts.Host, ttl time.Duration) (Record, string, string, error) {
	if host.ConnectionMode != "agent" || !host.Enabled {
		return Record{}, "", "", ErrHostUnavailable
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	id, err := secret()
	if err != nil {
		return Record{}, "", "", err
	}
	token, err := secret()
	if err != nil {
		return Record{}, "", "", err
	}
	now := r.now().UTC()
	_, err = r.database.ExecContext(ctx, `INSERT INTO agents (agent_id,host_id,registration_hash,registration_expires_at,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?) ON CONFLICT(host_id) DO UPDATE SET agent_id=excluded.agent_id,registration_hash=excluded.registration_hash,registration_expires_at=excluded.registration_expires_at,registration_used_at=NULL,credential_hash=NULL,status='waiting_registration',updated_at=excluded.updated_at`, id, host.ID, hash(token), now.Add(ttl).Format(time.RFC3339Nano), "waiting_registration", now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return Record{}, "", "", err
	}
	return Record{AgentID: id, HostID: host.ID, Status: "waiting_registration"}, id, token, nil
}
func (r *Repository) Register(ctx context.Context, request protocol.RegisterRequest, host hosts.Host) (protocol.RegisterResponse, error) {
	if host.ConnectionMode != "agent" || !host.Enabled {
		return protocol.RegisterResponse{}, ErrHostUnavailable
	}
	if !validEnvelope(request.Envelope) || request.HostID != host.ID || request.RegistrationToken == "" {
		return protocol.RegisterResponse{}, ErrRegistration
	}
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return protocol.RegisterResponse{}, err
	}
	defer tx.Rollback()
	var storedHash, expiry string
	var used sql.NullString
	err = tx.QueryRowContext(ctx, "SELECT registration_hash,registration_expires_at,registration_used_at FROM agents WHERE agent_id=? AND host_id=?", request.AgentID, host.ID).Scan(&storedHash, &expiry, &used)
	if err != nil {
		return protocol.RegisterResponse{}, ErrRegistration
	}
	expires, err := time.Parse(time.RFC3339Nano, expiry)
	if err != nil || used.Valid || expires.Before(r.now()) || storedHash != hash(request.RegistrationToken) {
		return protocol.RegisterResponse{}, ErrRegistration
	}
	credential, err := secret()
	if err != nil {
		return protocol.RegisterResponse{}, err
	}
	identity, _ := json.Marshal(request.Identity)
	now := r.now().UTC().Format(time.RFC3339Nano)
	_, err = tx.ExecContext(ctx, "UPDATE agents SET credential_hash=?,registration_hash=NULL,registration_expires_at=NULL,registration_used_at=?,version=?,identity_json=?,status='online',last_heartbeat_at=?,updated_at=? WHERE agent_id=?", hash(credential), now, request.AgentVersion, identity, now, now, request.AgentID)
	if err != nil {
		return protocol.RegisterResponse{}, err
	}
	if err = tx.Commit(); err != nil {
		return protocol.RegisterResponse{}, err
	}
	return protocol.RegisterResponse{AgentID: request.AgentID, HostID: host.ID, Credential: credential}, nil
}
func (r *Repository) Authenticate(ctx context.Context, agentID, credential, hostID string) (Record, error) {
	record, err := r.byAgent(ctx, agentID)
	if err != nil || record.HostID != hostID {
		return Record{}, ErrUnauthorized
	}
	var stored string
	err = r.database.QueryRowContext(ctx, "SELECT credential_hash FROM agents WHERE agent_id=?", agentID).Scan(&stored)
	if err != nil || stored == "" || stored != hash(credential) {
		return Record{}, ErrUnauthorized
	}
	return record, nil
}
func (r *Repository) Heartbeat(ctx context.Context, request protocol.HeartbeatRequest) (Record, error) {
	if !validEnvelope(request.Envelope) {
		return Record{}, ErrUnauthorized
	}
	identity, _ := json.Marshal(request.Identity)
	now := r.now().UTC()
	_, err := r.database.ExecContext(ctx, "UPDATE agents SET version=?,identity_json=?,last_heartbeat_at=?,status='online',updated_at=? WHERE agent_id=? AND host_id=?", request.AgentVersion, identity, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), request.AgentID, request.HostID)
	if err != nil {
		return Record{}, err
	}
	return r.byAgent(ctx, request.AgentID)
}
func (r *Repository) SaveMetrics(ctx context.Context, request protocol.MetricsRequest) (Record, error) {
	if !validEnvelope(request.Envelope) {
		return Record{}, ErrUnauthorized
	}
	if len(request.Sample) == 0 || !json.Valid(request.Sample) {
		return Record{}, errors.New("agent metrics are invalid")
	}
	now := r.now().UTC()
	_, err := r.database.ExecContext(ctx, "UPDATE agents SET latest_sample_json=?,last_heartbeat_at=?,status='online',version=?,updated_at=? WHERE agent_id=? AND host_id=?", request.Sample, now.Format(time.RFC3339Nano), request.AgentVersion, now.Format(time.RFC3339Nano), request.AgentID, request.HostID)
	if err != nil {
		return Record{}, err
	}
	return r.byAgent(ctx, request.AgentID)
}
func validEnvelope(value protocol.Envelope) bool {
	if value.ProtocolVersion != protocol.Version || value.AgentID == "" || value.HostID == "" || value.AgentVersion == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value.Timestamp)
	return err == nil
}
func (r *Repository) ByHost(ctx context.Context, hostID string) (Record, error) {
	var id string
	err := r.database.QueryRowContext(ctx, "SELECT agent_id FROM agents WHERE host_id=?", hostID).Scan(&id)
	if err != nil {
		return Record{}, err
	}
	return r.byAgent(ctx, id)
}
func (r *Repository) byAgent(ctx context.Context, id string) (Record, error) {
	var record Record
	var heartbeat, identity, raw sql.NullString
	err := r.database.QueryRowContext(ctx, "SELECT agent_id,host_id,version,status,last_heartbeat_at,identity_json,latest_sample_json FROM agents WHERE agent_id=?", id).Scan(&record.AgentID, &record.HostID, &record.Version, &record.Status, &heartbeat, &identity, &raw)
	if err != nil {
		return Record{}, err
	}
	if heartbeat.Valid {
		record.LastHeartbeat, _ = time.Parse(time.RFC3339Nano, heartbeat.String)
		if r.now().Sub(record.LastHeartbeat) > OfflineAfter {
			record.Status = "offline"
		}
	}
	if identity.Valid {
		_ = json.Unmarshal([]byte(identity.String), &record.Identity)
	}
	if raw.Valid && json.Valid([]byte(raw.String)) {
		record.LatestSample = json.RawMessage(raw.String)
	}
	return record, nil
}
