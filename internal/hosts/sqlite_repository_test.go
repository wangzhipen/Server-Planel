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
	if _, err = database.Exec(`CREATE TABLE hosts (id TEXT PRIMARY KEY, name TEXT, address TEXT, ssh_port INTEGER, connection_mode TEXT, credential_id TEXT, enabled INTEGER);
		INSERT INTO hosts VALUES ('agent-1', 'Agent', '192.0.2.20', 22, 'agent', NULL, 1);`); err != nil {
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
