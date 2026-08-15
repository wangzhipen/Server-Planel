package monitoring

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
	"testing"
	"time"
)

func TestAgentCollectorUsesLastAgentSampleWithoutDirectFallback(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	repository := agent.NewRepository(database)
	host := hosts.Host{ID: "agent-host", ConnectionMode: "agent", Enabled: true}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(host), nil)
	_, id, token, err := repository.Issue(context.Background(), host, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	envelope := protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "1", AgentID: id, HostID: host.ID, Timestamp: "2026-08-15T00:00:00Z"}
	if _, err = repository.Register(context.Background(), protocol.RegisterRequest{Envelope: envelope, RegistrationToken: token}, host); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(Sample{Hostname: "agent-vm"})
	if _, err = repository.SaveMetrics(context.Background(), protocol.MetricsRequest{Envelope: envelope, Sample: raw}); err != nil {
		t.Fatal(err)
	}
	sample, err := (&RoutingCollector{Hosts: access, Agent: &AgentCollector{Hosts: access, Agents: repository}}).Collect(context.Background(), hosts.User{ID: "admin", Role: "admin"}, host.ID)
	if err != nil || sample.Source != "agent" || sample.Hostname != "agent-vm" {
		t.Fatalf("sample=%#v err=%v", sample, err)
	}
}
