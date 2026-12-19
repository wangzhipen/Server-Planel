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
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/jackc/pgx/v5/pgxpool"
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

// StatusTransition describes one persisted Agent liveness state change.
// Repository methods only return transitions when the database value actually
// changes, which keeps event publishers from emitting duplicate notifications.
type StatusTransition struct {
	HostID string
	From   string
	To     string
	At     time.Time
}

type Repository struct {
	database *sql.DB
	pool     *pgxpool.Pool
	now      func() time.Time
}

// Enrollment is a short-lived, single-use capability for zero-config Agent onboarding.
// Only its hash is persisted; the plaintext is returned once to the administrator.
type Enrollment struct{ ExpiresAt time.Time }

func NewRepository(database *sql.DB) *Repository {
	return &Repository{database: database, now: time.Now}
}

func (r *Repository) IssueEnrollment(ctx context.Context, createdBy string, ttl time.Duration) (string, Enrollment, error) {
	if strings.TrimSpace(createdBy) == "" {
		return "", Enrollment{}, errors.New("enrollment owner is required")
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	token, err := secret()
	if err != nil {
		return "", Enrollment{}, err
	}
	now := r.now().UTC()
	expiry := now.Add(ttl)
	_, err = r.database.ExecContext(ctx, "INSERT INTO agent_enrollments (token_hash,expires_at,created_by,created_at) VALUES (?,?,?,?)", hash(token), expiry.Format(time.RFC3339Nano), createdBy, now.Format(time.RFC3339Nano))
	if err != nil {
		return "", Enrollment{}, err
	}
	return token, Enrollment{ExpiresAt: expiry}, nil
}

// RegisterEnrollment atomically consumes an enrollment token and creates (or reuses)
// a Host identified by the Agent machine identity. The observed address comes from
// the Panel request, never from Agent-supplied metadata.
func (r *Repository) RegisterEnrollment(ctx context.Context, request protocol.RegisterRequest, observedAddress string) (protocol.RegisterResponse, hosts.Host, error) {
	if !validEnrollmentEnvelope(request.Envelope) || request.RegistrationToken == "" || request.Identity.MachineID == "" {
		return protocol.RegisterResponse{}, hosts.Host{}, ErrRegistration
	}
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return protocol.RegisterResponse{}, hosts.Host{}, err
	}
	defer tx.Rollback()
	var expiry string
	var used sql.NullString
	if err = tx.QueryRowContext(ctx, "SELECT expires_at,used_at FROM agent_enrollments WHERE token_hash=?", hash(request.RegistrationToken)).Scan(&expiry, &used); err != nil {
		return protocol.RegisterResponse{}, hosts.Host{}, ErrRegistration
	}
	expires, parseErr := time.Parse(time.RFC3339Nano, expiry)
	if parseErr != nil || used.Valid || expires.Before(r.now()) {
		return protocol.RegisterResponse{}, hosts.Host{}, ErrRegistration
	}
	// Reuse an existing Agent/Host when the stable machine identity is seen again.
	var hostID, agentID string
	rows, queryErr := tx.QueryContext(ctx, "SELECT agent_id,host_id,identity_json FROM agents")
	if queryErr != nil {
		return protocol.RegisterResponse{}, hosts.Host{}, queryErr
	}
	defer rows.Close()
	for rows.Next() {
		var id, hid string
		var raw sql.NullString
		if err = rows.Scan(&id, &hid, &raw); err != nil {
			rows.Close()
			return protocol.RegisterResponse{}, hosts.Host{}, err
		}
		var identity protocol.Identity
		if raw.Valid && json.Unmarshal([]byte(raw.String), &identity) == nil && identity.MachineID == request.Identity.MachineID {
			// A new enrollment capability may add a machine but may never replace
			// control of an existing Agent Host based on self-reported identity.
			return protocol.RegisterResponse{}, hosts.Host{}, ErrRegistration
		}
	}
	rows.Close()
	now := r.now().UTC()
	address := strings.TrimSpace(observedAddress)
	if address == "" {
		address = "unknown"
	}
	if hostID == "" {
		hostID, err = secret()
		if err != nil {
			return protocol.RegisterResponse{}, hosts.Host{}, err
		}
		agentID, err = secret()
		if err != nil {
			return protocol.RegisterResponse{}, hosts.Host{}, err
		}
		name := request.Identity.Hostname
		if strings.TrimSpace(name) == "" {
			name = "Agent " + hostID[:8]
		}
		osName := request.Identity.OS
		if osName == "" {
			osName = "unknown"
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, hostID, name, address, 22, 3389, osName, "agent", "agent", "agent", nil, 1, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
		if err != nil {
			return protocol.RegisterResponse{}, hosts.Host{}, err
		}
	}
	credential, err := secret()
	if err != nil {
		return protocol.RegisterResponse{}, hosts.Host{}, err
	}
	identity, _ := json.Marshal(request.Identity)
	if hostID != "" {
		_, err = tx.ExecContext(ctx, "UPDATE hosts SET address=?,os=?,updated_at=? WHERE id=?", address, request.Identity.OS, now.Format(time.RFC3339Nano), hostID)
		if err != nil {
			return protocol.RegisterResponse{}, hosts.Host{}, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO agents (agent_id,host_id,credential_hash,version,last_heartbeat_at,status,identity_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT(host_id) DO UPDATE SET agent_id=excluded.agent_id,credential_hash=excluded.credential_hash,version=excluded.version,last_heartbeat_at=excluded.last_heartbeat_at,status='online',identity_json=excluded.identity_json,updated_at=excluded.updated_at`, agentID, hostID, hash(credential), request.AgentVersion, now.Format(time.RFC3339Nano), "online", identity, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
		if err != nil {
			return protocol.RegisterResponse{}, hosts.Host{}, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO agent_assets (agent_id,machine_id,reported_ips_json,observed_remote_ip,updated_at) VALUES (?,?,?,?,?) ON CONFLICT(machine_id) DO UPDATE SET agent_id=excluded.agent_id,reported_ips_json=excluded.reported_ips_json,observed_remote_ip=excluded.observed_remote_ip,updated_at=excluded.updated_at`, agentID, request.Identity.MachineID, reportedIPs(request.Identity), address, now.Format(time.RFC3339Nano))
		if err != nil {
			return protocol.RegisterResponse{}, hosts.Host{}, err
		}
	}
	res, err := tx.ExecContext(ctx, "UPDATE agent_enrollments SET used_at=? WHERE token_hash=? AND used_at IS NULL", now.Format(time.RFC3339Nano), hash(request.RegistrationToken))
	if err != nil {
		return protocol.RegisterResponse{}, hosts.Host{}, err
	}
	if affected, affErr := res.RowsAffected(); affErr != nil || affected != 1 {
		return protocol.RegisterResponse{}, hosts.Host{}, ErrRegistration
	}
	if err = tx.Commit(); err != nil {
		return protocol.RegisterResponse{}, hosts.Host{}, err
	}
	return protocol.RegisterResponse{AgentID: agentID, HostID: hostID, Credential: credential}, hosts.Host{ID: hostID, Name: request.Identity.Hostname, Address: address, ConnectionMode: "agent", SSHPort: 22, Enabled: true}, nil
}

func reportedIPs(identity protocol.Identity) string {
	values, _ := json.Marshal(identity.IPs)
	return string(values)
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
	token, err := secret()
	if err != nil {
		return Record{}, "", "", err
	}
	now := r.now().UTC()
	// Re-enrollment must preserve the existing Agent primary key. Replacing it
	// through an UPSERT would violate the agent_assets foreign key and would
	// discard the durable machine inventory. The host-bound token still rotates
	// the credential, while the stable Agent identity remains unchanged.
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return Record{}, "", "", err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, "SELECT agent_id FROM agents WHERE host_id=?", host.ID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id, err = secret()
	}
	if err != nil {
		return Record{}, "", "", err
	}
	values := []any{hash(token), now.Add(ttl).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)}
	if err = tx.QueryRowContext(ctx, "SELECT agent_id FROM agents WHERE host_id=?", host.ID).Scan(&id); err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE agents SET registration_hash=?,registration_expires_at=?,registration_used_at=NULL,credential_hash=NULL,status='waiting_registration',updated_at=? WHERE host_id=?`, values[0], values[1], values[2], host.ID)
	} else if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, `INSERT INTO agents (agent_id,host_id,registration_hash,registration_expires_at,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?)`, id, host.ID, values[0], values[1], "waiting_registration", values[2], values[2])
	}
	if err != nil {
		return Record{}, "", "", err
	}
	if err = tx.Commit(); err != nil {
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
	res, err := tx.ExecContext(ctx, "UPDATE agents SET credential_hash=?,registration_hash=NULL,registration_expires_at=NULL,registration_used_at=?,version=?,identity_json=?,status='online',last_heartbeat_at=?,updated_at=? WHERE agent_id=? AND registration_used_at IS NULL AND registration_hash=?", hash(credential), now, request.AgentVersion, identity, now, now, request.AgentID, storedHash)
	if err != nil {
		return protocol.RegisterResponse{}, err
	}
	if affected, affErr := res.RowsAffected(); affErr != nil || affected != 1 {
		return protocol.RegisterResponse{}, ErrRegistration
	}
	if err = tx.Commit(); err != nil {
		return protocol.RegisterResponse{}, err
	}
	return protocol.RegisterResponse{AgentID: request.AgentID, HostID: host.ID, Credential: credential}, nil
}
func (r *Repository) Authenticate(ctx context.Context, agentID, credential, hostID string) (Record, error) {
	if r.pool != nil {
		return r.pgxAuthenticate(ctx, agentID, credential, hostID)
	}
	record, err := r.byAgent(ctx, agentID)
	if err != nil || record.HostID != hostID {
		return Record{}, ErrUnauthorized
	}
	var stored sql.NullString
	err = r.database.QueryRowContext(ctx, "SELECT credential_hash FROM agents WHERE agent_id=?", agentID).Scan(&stored)
	if err != nil || !stored.Valid || stored.String == "" || stored.String != hash(credential) {
		return Record{}, ErrUnauthorized
	}
	return record, nil
}

// RotateCredential replaces an Agent device credential atomically and returns
// the new secret exactly once. The previous credential becomes invalid before
// the method returns; callers must deliver the result through a secure Agent
// channel and never persist it in audit or task logs.
func (r *Repository) RotateCredential(ctx context.Context, agentID, hostID string) (string, error) {
	if r == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(hostID) == "" {
		return "", ErrUnauthorized
	}
	credential, err := secret()
	if err != nil {
		return "", err
	}
	result, err := r.database.ExecContext(ctx, "UPDATE agents SET credential_hash=?,status='online',updated_at=? WHERE agent_id=? AND host_id=? AND status <> 'revoked'", hash(credential), r.now().UTC().Format(time.RFC3339Nano), agentID, hostID)
	if err != nil {
		return "", err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return "", ErrUnauthorized
	}
	return credential, nil
}

// RevokeCredential makes all existing sessions fail authentication. It keeps
// the Agent row for audit/re-enrollment and does not delete device history.
func (r *Repository) RevokeCredential(ctx context.Context, agentID, hostID string) error {
	if r == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(hostID) == "" {
		return ErrUnauthorized
	}
	result, err := r.database.ExecContext(ctx, "UPDATE agents SET credential_hash='',status='revoked',updated_at=? WHERE agent_id=? AND host_id=?", r.now().UTC().Format(time.RFC3339Nano), agentID, hostID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return ErrUnauthorized
	}
	return nil
}
func (r *Repository) Heartbeat(ctx context.Context, request protocol.HeartbeatRequest) (Record, error) {
	if r.pool != nil {
		return r.pgxHeartbeat(ctx, request)
	}
	if !validEnvelope(request.Envelope) {
		return Record{}, ErrUnauthorized
	}
	identity, _ := json.Marshal(request.Identity)
	now := r.now().UTC()
	_, err := r.database.ExecContext(ctx, "UPDATE agents SET version=?,identity_json=?,last_heartbeat_at=?,status='online',updated_at=? WHERE agent_id=? AND host_id=?", request.AgentVersion, identity, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), request.AgentID, request.HostID)
	if err != nil {
		return Record{}, err
	}
	// Hosts created before their Agent reported an OS stay "unknown";
	// panel features that differ by OS (Windows upgrades, probes, backups)
	// read the host record, so fill it from the Agent's identity.
	if osName := strings.TrimSpace(request.Identity.OS); osName != "" {
		_, _ = r.database.ExecContext(ctx, "UPDATE hosts SET os=?,updated_at=? WHERE id=? AND (os IS NULL OR os='' OR os='unknown')", osName, now.Format(time.RFC3339Nano), request.HostID)
	}
	return r.byAgent(ctx, request.AgentID)
}
func (r *Repository) SaveMetrics(ctx context.Context, request protocol.MetricsRequest) (Record, error) {
	if r.pool != nil {
		return r.pgxSaveMetrics(ctx, request)
	}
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

func validEnrollmentEnvelope(value protocol.Envelope) bool {
	if value.ProtocolVersion != protocol.Version || value.AgentID == "" || value.HostID != "" || value.AgentVersion == "" || value.Timestamp == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value.Timestamp)
	return err == nil
}
func (r *Repository) ByHost(ctx context.Context, hostID string) (Record, error) {
	if r.pool != nil {
		return r.pgxByHost(ctx, hostID)
	}
	var id string
	err := r.database.QueryRowContext(ctx, "SELECT agent_id FROM agents WHERE host_id=?", hostID).Scan(&id)
	if err != nil {
		return Record{}, err
	}
	return r.byAgent(ctx, id)
}

// MarkOffline persists online Agents whose last heartbeat is older than the
// liveness threshold and returns only the online -> offline transitions. The
// compare-and-update guard makes repeated monitor ticks idempotent and avoids
// racing a concurrent heartbeat that has already refreshed the Agent.
func (r *Repository) MarkOffline(ctx context.Context) ([]StatusTransition, error) {
	if r.pool != nil {
		return r.pgxMarkOffline(ctx)
	}
	now := r.now().UTC()
	cutoff := now.Add(-OfflineAfter).Format(time.RFC3339Nano)
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT agent_id,host_id FROM agents WHERE status='online' AND last_heartbeat_at IS NOT NULL AND last_heartbeat_at < ?", cutoff)
	if err != nil {
		return nil, err
	}
	type candidate struct{ agentID, hostID string }
	candidates := make([]candidate, 0)
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.agentID, &item.hostID); err != nil {
			rows.Close()
			return nil, err
		}
		candidates = append(candidates, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	transitions := make([]StatusTransition, 0, len(candidates))
	for _, item := range candidates {
		result, updateErr := tx.ExecContext(ctx, "UPDATE agents SET status='offline',updated_at=? WHERE agent_id=? AND status='online' AND last_heartbeat_at IS NOT NULL AND last_heartbeat_at < ?", now.Format(time.RFC3339Nano), item.agentID, cutoff)
		if updateErr != nil {
			return nil, updateErr
		}
		changed, changedErr := result.RowsAffected()
		if changedErr != nil {
			return nil, changedErr
		}
		if changed == 1 {
			transitions = append(transitions, StatusTransition{HostID: item.hostID, From: "online", To: "offline", At: now})
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return transitions, nil
}

func (r *Repository) byAgent(ctx context.Context, id string) (Record, error) {
	if r.pool != nil {
		return r.pgxByAgent(ctx, id)
	}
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

// CredentialDigest is the SHA-256 of a host's current Agent credential (what
// the panel stores in place of the credential). The Agent signs its command
// ledger with the same digest (cmdledger.Key).
func (r *Repository) CredentialDigest(ctx context.Context, hostID string) ([]byte, error) {
	if r == nil {
		return nil, ErrUnauthorized
	}
	if r.pool != nil {
		return r.pgxCredentialDigest(ctx, hostID)
	}
	var stored sql.NullString
	if err := r.database.QueryRowContext(ctx, "SELECT credential_hash FROM agents WHERE host_id=?", hostID).Scan(&stored); err != nil {
		return nil, err
	}
	if !stored.Valid || stored.String == "" {
		return nil, ErrUnauthorized
	}
	return base64.RawURLEncoding.DecodeString(stored.String)
}
