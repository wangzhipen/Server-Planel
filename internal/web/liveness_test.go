package web

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	_ "modernc.org/sqlite"
)

func TestHostOfflineEventIsPublishedOnce(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	stale := time.Now().UTC().Add(-agent.OfflineAfter - time.Second).Format(time.RFC3339Nano)
	_, err = database.Exec(`INSERT INTO agents (agent_id,host_id,version,last_heartbeat_at,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?)`, "agent-1", "host-1", "v7.4.0", stale, "online", stale, stale)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(NewTestServices())
	server.services.Agents = agent.NewRepository(database)
	channel, cancel := server.runtimeEvents.Subscribe()
	defer cancel()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	server.StartAgentLivenessMonitor(ctx, time.Millisecond)

	select {
	case event := <-channel:
		if event.Type != "host.offline" || event.HostID != "host-1" || event.Timestamp == "" {
			t.Fatalf("event=%#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("host.offline event was not published")
	}
	select {
	case event := <-channel:
		t.Fatalf("duplicate event=%#v", event)
	case <-time.After(25 * time.Millisecond):
	}
}
