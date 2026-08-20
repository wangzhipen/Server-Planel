package agent

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

// Recovery: after registration, a panel restart (a fresh Repository on the same
// DB) must still authenticate the agent with its stored credential, and a
// heartbeat must bring it back online without re-enrollment.
func TestAgentRecoveryAfterPanelRestartWithoutReEnrollment(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	db := migrations.Database()
	repo := NewRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()

	token, _, err := repo.IssueEnrollment(ctx, "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	envelope := protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "4.0.0", AgentID: "agent-rec-1", HostID: "", Timestamp: now.Format(time.RFC3339Nano)}
	identity := protocol.Identity{Hostname: "vm", MachineID: "mach-1", OS: "Linux"}
	result, _, err := repo.RegisterEnrollment(ctx, protocol.RegisterRequest{Envelope: envelope, RegistrationToken: token, Identity: identity}, "127.0.0.1")
	if err != nil {
		t.Fatalf("register enrollment: %v", err)
	}
	if result.Credential == "" || result.AgentID == "" || result.HostID == "" {
		t.Fatalf("incomplete registration: %+v", result)
	}

	// Simulate a panel restart: a brand-new Repository on the same database.
	restarted := NewRepository(db)

	// The stored credential must authenticate without re-enrollment.
	if _, err := restarted.Authenticate(ctx, result.AgentID, result.Credential, result.HostID); err != nil {
		t.Fatalf("post-restart authenticate: %v", err)
	}

	// A heartbeat brings the agent back online.
	hbEnv := protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "4.0.0", AgentID: result.AgentID, HostID: result.HostID, Timestamp: now.Format(time.RFC3339Nano)}
	record, err := restarted.Heartbeat(ctx, protocol.HeartbeatRequest{Envelope: hbEnv, Identity: identity})
	if err != nil {
		t.Fatalf("post-restart heartbeat: %v", err)
	}
	if record.Status != "online" {
		t.Fatalf("status=%q want online", record.Status)
	}

	// A wrong credential must be rejected (no fake online).
	if _, err := restarted.Authenticate(ctx, result.AgentID, "wrong-credential", result.HostID); err == nil {
		t.Fatalf("wrong credential must be rejected")
	}
}
