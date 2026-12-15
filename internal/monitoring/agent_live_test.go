package monitoring

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestAgentCollectorSamplesLiveOnlyWhenRequested(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	repository := agent.NewRepository(database)
	host := hosts.Host{ID: "agent-host", ConnectionMode: "agent", Enabled: true}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(host), nil)
	_, id, token, err := repository.Issue(context.Background(), host, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	envelope := protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "1", AgentID: id, HostID: host.ID, Timestamp: time.Now().UTC().Format(time.RFC3339)}
	if _, err = repository.Register(context.Background(), protocol.RegisterRequest{Envelope: envelope, RegistrationToken: token}, host); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(Sample{Hostname: "heartbeat", OS: "CentOS Linux", OSVersion: "7"})
	if _, err = repository.SaveMetrics(context.Background(), protocol.MetricsRequest{Envelope: envelope, Sample: raw}); err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`UPDATE agents SET status='online', last_heartbeat_at=?`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	calls := 0
	live := "__V4_HOST__\r\nlive-vm\r\n__V4_UNAME__\r\nLinux 3.10 x86_64\r\n__V4_CPU__\r\n10 5 85 0\r\n"
	collector := &AgentCollector{Hosts: access, Agents: repository, Live: func(_ context.Context, _ hosts.User, _ string, command string) (string, error) {
		calls++
		if !strings.Contains(command, "__V4_HOST__") {
			return "", errors.New("unexpected command")
		}
		return live, nil
	}}
	user := hosts.User{ID: "admin", Role: "admin"}

	sample, err := collector.Collect(context.Background(), user, host.ID)
	if err != nil || sample.Hostname != "heartbeat" || calls != 0 {
		t.Fatalf("without live: sample=%q calls=%d err=%v", sample.Hostname, calls, err)
	}
	sample, err = collector.Collect(WithLive(context.Background()), user, host.ID)
	if err != nil || sample.Hostname != "live-vm" || calls != 1 || sample.Source != "agent" || sample.OS != "CentOS Linux" || sample.OSVersion != "7" || sample.CPU.Usage != 15 {
		t.Fatalf("live: sample=%#v calls=%d err=%v", sample, calls, err)
	}

	// A failing live sample falls back to the heartbeat sample.
	collector.Live = func(context.Context, hosts.User, string, string) (string, error) {
		return "", errors.New("tunnel down")
	}
	sample, err = collector.Collect(WithLive(context.Background()), user, host.ID)
	if err != nil || sample.Hostname != "heartbeat" {
		t.Fatalf("fallback: sample=%q err=%v", sample.Hostname, err)
	}
}

func TestUnixLike(t *testing.T) {
	for value, want := range map[string]bool{"CentOS Linux": true, "Ubuntu": true, "linux": true, "Windows Server 2022": false, "darwin": false, "": false} {
		if got := unixLike(value); got != want {
			t.Fatalf("unixLike(%q)=%v", value, got)
		}
	}
}
