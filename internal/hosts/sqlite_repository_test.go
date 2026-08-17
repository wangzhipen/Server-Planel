package hosts

import (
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
