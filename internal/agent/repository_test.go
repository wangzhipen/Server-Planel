package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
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
	if _, err = database.Exec("PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`CREATE TABLE hosts (id TEXT PRIMARY KEY,name TEXT NOT NULL,address TEXT NOT NULL,ssh_port INTEGER NOT NULL,rdp_port INTEGER NOT NULL,os TEXT NOT NULL,environment TEXT NOT NULL,monitor_type TEXT NOT NULL,connection_mode TEXT NOT NULL,credential_id TEXT,enabled INTEGER NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
		CREATE TABLE agent_enrollments (token_hash TEXT PRIMARY KEY,expires_at TEXT NOT NULL,used_at TEXT,created_by TEXT NOT NULL,created_at TEXT NOT NULL);
		CREATE TABLE agent_assets (agent_id TEXT PRIMARY KEY,machine_id TEXT NOT NULL UNIQUE,reported_ips_json TEXT NOT NULL,observed_remote_ip TEXT NOT NULL,updated_at TEXT NOT NULL,FOREIGN KEY (agent_id) REFERENCES agents(agent_id))`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	repository := NewRepository(database)
	repository.now = func() time.Time { return now }
	return repository, database, &now
}

func TestEnrollmentCreatesAndDeduplicatesHostByMachineIdentity(t *testing.T) {
	repository, database, _ := newTestRepository(t)
	defer database.Close()
	identity := protocol.Identity{Hostname: "windows-lab", MachineID: "machine-123", OS: "Windows 11", IPs: []protocol.NetworkAddress{{Interface: "Ethernet", Address: "10.0.0.15"}}}
	token, _, err := repository.IssueEnrollment(context.Background(), "admin", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.RegisterRequest{Envelope: protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "1.0", AgentID: "local-agent", Timestamp: "2026-08-15T00:00:00Z"}, RegistrationToken: token, Identity: identity}
	first, host, err := repository.RegisterEnrollment(context.Background(), request, "198.51.100.8")
	if err != nil || first.HostID == "" || host.Address != "198.51.100.8" {
		t.Fatalf("first enrollment=%#v %#v %v", first, host, err)
	}
	if _, _, err = repository.RegisterEnrollment(context.Background(), request, "198.51.100.9"); !errors.Is(err, ErrRegistration) {
		t.Fatalf("replayed enrollment=%v", err)
	}
	secondToken, _, err := repository.IssueEnrollment(context.Background(), "admin", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	request.RegistrationToken = secondToken
	if _, _, err = repository.RegisterEnrollment(context.Background(), request, "198.51.100.9"); !errors.Is(err, ErrRegistration) {
		t.Fatalf("existing machine must not be replaced: %v", err)
	}
	var count int
	var observed string
	if err = database.QueryRow("SELECT COUNT(*), MAX(address) FROM hosts").Scan(&count, &observed); err != nil || count != 1 || observed != "198.51.100.8" {
		t.Fatalf("hosts count=%d address=%s err=%v", count, observed, err)
	}
	var assetObserved, reported string
	if err = database.QueryRow("SELECT observed_remote_ip,reported_ips_json FROM agent_assets WHERE machine_id='machine-123'").Scan(&assetObserved, &reported); err != nil || assetObserved != "198.51.100.8" || !strings.Contains(reported, "10.0.0.15") {
		t.Fatalf("asset observed=%s reported=%s err=%v", assetObserved, reported, err)
	}
}
func TestZeroConfigEnrollmentExpiresAndCannotReplay(t *testing.T) {
	repository, database, now := newTestRepository(t)
	defer database.Close()
	token, enrollment, err := repository.IssueEnrollment(context.Background(), "panelctl", 0)
	if err != nil || enrollment.ExpiresAt.Sub(*now) != 15*time.Minute {
		t.Fatalf("enrollment=%#v err=%v", enrollment, err)
	}
	request := protocol.RegisterRequest{Envelope: protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "1.0", AgentID: "console-agent", Timestamp: now.Format(time.RFC3339Nano)}, RegistrationToken: token, Identity: protocol.Identity{Hostname: "test", MachineID: "machine-cli"}}
	if _, _, err = repository.RegisterEnrollment(context.Background(), request, "127.0.0.1"); err != nil {
		t.Fatalf("first use=%v", err)
	}
	if _, _, err = repository.RegisterEnrollment(context.Background(), request, "127.0.0.1"); !errors.Is(err, ErrRegistration) {
		t.Fatalf("replay=%v", err)
	}
	expiredToken, _, err := repository.IssueEnrollment(context.Background(), "panelctl", 0)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(16 * time.Minute)
	request.RegistrationToken = expiredToken
	request.Identity.MachineID = "machine-expired"
	if _, _, err = repository.RegisterEnrollment(context.Background(), request, "127.0.0.1"); !errors.Is(err, ErrRegistration) {
		t.Fatalf("expired token=%v", err)
	}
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

func TestIssueReenrollmentPreservesAgentIdentityAndAssets(t *testing.T) {
	repository, database, now := newTestRepository(t)
	defer database.Close()
	created := now.Format(time.RFC3339Nano)
	if _, err := database.Exec(`INSERT INTO agents (agent_id,host_id,version,status,created_at,updated_at) VALUES ('stable-agent','agent-host','v7','offline',?,?)`, created, created); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO agent_assets (agent_id,machine_id,reported_ips_json,observed_remote_ip,updated_at) VALUES ('stable-agent','machine-123','[]','192.0.2.1',?)`, created); err != nil {
		t.Fatal(err)
	}
	record, id, token, err := repository.Issue(context.Background(), agentHost(), time.Minute)
	if err != nil || id != "stable-agent" || record.AgentID != "stable-agent" || token == "" {
		t.Fatalf("reenrollment=%#v id=%q tokenPresent=%v err=%v", record, id, token != "", err)
	}
	var machine string
	if err := database.QueryRow("SELECT machine_id FROM agent_assets WHERE agent_id='stable-agent'").Scan(&machine); err != nil || machine != "machine-123" {
		t.Fatalf("asset identity=%q err=%v", machine, err)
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

func TestAgentCredentialRotationAndRevocation(t *testing.T) {
	repository, database, _ := newTestRepository(t)
	defer database.Close()
	_, id, token, err := repository.Issue(context.Background(), agentHost(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	registered, err := repository.Register(context.Background(), registration(id, "agent-host", token), agentHost())
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := repository.RotateCredential(context.Background(), id, "agent-host")
	if err != nil || rotated == registered.Credential || rotated == "" {
		t.Fatalf("rotated=%q err=%v", rotated, err)
	}
	if _, err := repository.Authenticate(context.Background(), id, registered.Credential, "agent-host"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old credential accepted: %v", err)
	}
	if _, err := repository.Authenticate(context.Background(), id, rotated, "agent-host"); err != nil {
		t.Fatalf("rotated credential rejected: %v", err)
	}
	if err := repository.RevokeCredential(context.Background(), id, "agent-host"); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Authenticate(context.Background(), id, rotated, "agent-host"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked credential accepted: %v", err)
	}
	if _, err := repository.RotateCredential(context.Background(), id, "agent-host"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked agent credential rotated: %v", err)
	}
}

func TestMarkOfflineTransitionsOnceAndPersistsStatus(t *testing.T) {
	repository, database, now := newTestRepository(t)
	defer database.Close()
	_, id, token, err := repository.Issue(context.Background(), agentHost(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.Register(context.Background(), registration(id, "agent-host", token), agentHost()); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(OfflineAfter + time.Second)

	transitions, err := repository.MarkOffline(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(transitions) != 1 || transitions[0].HostID != "agent-host" || transitions[0].From != "online" || transitions[0].To != "offline" {
		t.Fatalf("transitions=%#v", transitions)
	}
	var persisted string
	if err = database.QueryRow("SELECT status FROM agents WHERE host_id=?", "agent-host").Scan(&persisted); err != nil || persisted != "offline" {
		t.Fatalf("persisted status=%q err=%v", persisted, err)
	}
	transitions, err = repository.MarkOffline(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(transitions) != 0 {
		t.Fatalf("duplicate offline transitions=%#v", transitions)
	}
}
