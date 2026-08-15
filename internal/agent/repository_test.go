package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func newTestRepository(t *testing.T) (*Repository, *sql.DB, *time.Time) {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	repository := NewRepository(database)
	repository.now = func() time.Time { return now }
	return repository, database, &now
}
func agentHost() hosts.Host {
	return hosts.Host{ID: "agent-host", ConnectionMode: "agent", Enabled: true}
}
func registration(id, host, token string) protocol.RegisterRequest {
	return protocol.RegisterRequest{Envelope: protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "1.0.0", AgentID: id, HostID: host, Timestamp: "2026-08-15T00:00:00Z"}, RegistrationToken: token, Identity: protocol.Identity{Hostname: "vmware"}}
}
func TestRegistrationTokenIsOneTimeBoundAndHasTTL(t *testing.T) {
	repository, database, now := newTestRepository(t)
	defer database.Close()
	record, id, token, err := repository.Issue(context.Background(), agentHost(), time.Minute)
	if err != nil || record.Status != "waiting_registration" {
		t.Fatalf("issue=%#v %v", record, err)
	}
	var stored string
	if err := database.QueryRow("SELECT registration_hash FROM agents WHERE agent_id=?", id).Scan(&stored); err != nil || stored == token || stored == "" {
		t.Fatalf("registration token must only be stored as a hash: %q %v", stored, err)
	}
	response, err := repository.Register(context.Background(), registration(id, "agent-host", token), agentHost())
	if err != nil || response.Credential == "" {
		t.Fatalf("register=%#v %v", response, err)
	}
	if _, err = repository.Register(context.Background(), registration(id, "agent-host", token), agentHost()); !errors.Is(err, ErrRegistration) {
		t.Fatalf("replay=%v", err)
	}
	_, id, token, err = repository.Issue(context.Background(), agentHost(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.Register(context.Background(), registration(id, "other-host", token), agentHost()); !errors.Is(err, ErrRegistration) {
		t.Fatalf("wrong host=%v", err)
	}
	*now = now.Add(2 * time.Minute)
	if _, err = repository.Register(context.Background(), registration(id, "agent-host", token), agentHost()); !errors.Is(err, ErrRegistration) {
		t.Fatalf("expired=%v", err)
	}
}
func TestAgentCredentialHeartbeatMetricsAndOfflineRecovery(t *testing.T) {
	repository, database, now := newTestRepository(t)
	defer database.Close()
	_, id, token, err := repository.Issue(context.Background(), agentHost(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	registered, err := repository.Register(context.Background(), registration(id, "agent-host", token), agentHost())
	if err != nil {
		t.Fatal(err)
	}
	envelope := protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "1.0.0", AgentID: id, HostID: "agent-host", Timestamp: "2026-08-15T00:00:00Z"}
	if _, err = repository.Authenticate(context.Background(), id, "invalid", "agent-host"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("invalid credential=%v", err)
	}
	if _, err = repository.Heartbeat(context.Background(), protocol.HeartbeatRequest{Envelope: envelope}); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"capturedAt":"2026-08-15T00:00:00Z","hostname":"vmware","cpu":{"usage":12}}`)
	if _, err = repository.SaveMetrics(context.Background(), protocol.MetricsRequest{Envelope: envelope, Sample: raw}); err != nil {
		t.Fatal(err)
	}
	record, err := repository.Authenticate(context.Background(), id, registered.Credential, "agent-host")
	if err != nil || len(record.LatestSample) == 0 {
		t.Fatalf("record=%#v %v", record, err)
	}
	*now = now.Add(OfflineAfter + time.Second)
	record, err = repository.ByHost(context.Background(), "agent-host")
	if err != nil || record.Status != "offline" || len(record.LatestSample) == 0 {
		t.Fatalf("offline=%#v %v", record, err)
	}
	if _, err = repository.Heartbeat(context.Background(), protocol.HeartbeatRequest{Envelope: envelope}); err != nil {
		t.Fatal(err)
	}
	record, err = repository.ByHost(context.Background(), "agent-host")
	if err != nil || record.Status != "online" {
		t.Fatalf("reconnect=%#v %v", record, err)
	}
}
