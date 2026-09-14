package hosts

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSQLiteRepositoryAllowsAgentHostWithoutCredential(t *testing.T) {
	database, err := sql.Open("sqlite", "file:host-repository-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE hosts (id TEXT PRIMARY KEY, name TEXT, address TEXT, ssh_port INTEGER, rdp_port INTEGER, os TEXT, environment TEXT, monitor_type TEXT, connection_mode TEXT, credential_id TEXT, enabled INTEGER, created_at TEXT, updated_at TEXT);
		INSERT INTO hosts VALUES ('agent-1', 'Agent', '192.0.2.20', 22, 3389, 'linux', 'vmware', 'auto', 'agent', NULL, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');`); err != nil {
		t.Fatal(err)
	}
	host, err := NewSQLiteRepository(database).Get("agent-1")
	if err != nil {
		t.Fatal(err)
	}
	if host.ConnectionMode != "agent" || host.CredentialID != "" || host.SSHPort != 22 {
		t.Fatalf("host = %#v", host)
	}
}

func TestSQLiteRepositoryDeleteCleansHostDependantsAtomically(t *testing.T) {
	database, err := sql.Open("sqlite", "file:host-repository-delete-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`PRAGMA foreign_keys=ON;
CREATE TABLE hosts (id TEXT PRIMARY KEY, name TEXT, address TEXT, ssh_port INTEGER, rdp_port INTEGER, os TEXT, environment TEXT, monitor_type TEXT, connection_mode TEXT, credential_id TEXT, enabled INTEGER, created_at TEXT, updated_at TEXT);
CREATE TABLE agents (agent_id TEXT PRIMARY KEY, host_id TEXT NOT NULL UNIQUE, FOREIGN KEY(host_id) REFERENCES hosts(id));
CREATE TABLE agent_assets (agent_id TEXT PRIMARY KEY, machine_id TEXT NOT NULL UNIQUE, FOREIGN KEY(agent_id) REFERENCES agents(agent_id));
CREATE TABLE user_host_access (user_id TEXT NOT NULL, host_id TEXT NOT NULL, FOREIGN KEY(host_id) REFERENCES hosts(id));
CREATE TABLE user_host_permissions (user_id TEXT NOT NULL, host_id TEXT NOT NULL, FOREIGN KEY(host_id) REFERENCES hosts(id));
INSERT INTO hosts VALUES ('agent-1', 'Agent', '192.0.2.20', 22, 3389, 'linux', 'vmware', 'auto', 'agent', NULL, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
INSERT INTO agents VALUES ('agent-record-1', 'agent-1');
INSERT INTO agent_assets VALUES ('agent-record-1', 'machine-1');
INSERT INTO user_host_access VALUES ('user-1', 'agent-1');
INSERT INTO user_host_permissions VALUES ('user-1', 'agent-1');`); err != nil {
		t.Fatal(err)
	}
	if err := (&sqliteRepository{database: database}).Delete(context.Background(), "agent-1"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"hosts", "agents", "agent_assets", "user_host_access", "user_host_permissions"} {
		var count int
		if err := database.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("%s rows=%d, want 0", table, count)
		}
	}
}
