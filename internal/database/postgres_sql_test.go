package database

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestPostgresManagement(t *testing.T) {
	base := protocol.DatabaseRequest{Engine: "postgresql", Port: 5432, AdminUsername: "postgres", AdminPassword: "secret", Confirm: true}
	create := base
	create.Action, create.User, create.Password = "create_user", "app", "it's"
	if err := ValidateRequest(create, nil); err != nil {
		t.Fatalf("create_user rejected: %v", err)
	}
	if sql := PostgresSQL(create); sql != `CREATE ROLE "app" LOGIN PASSWORD 'it''s'` {
		t.Fatalf("sql = %s", sql)
	}
	grant := base
	grant.Action, grant.User, grant.Database = "grant", "app", "shop"
	if err := ValidateRequest(grant, nil); err != nil || !strings.Contains(PostgresSQL(grant), `OWNER TO "app"`) {
		t.Fatalf("grant = %v %s", err, PostgresSQL(grant))
	}
	grant.Permission = "SELECT"
	if ValidateRequest(grant, nil) == nil {
		t.Fatal("table-level permission accepted for PostgreSQL")
	}
	command, err := commandFor(protocol.DatabaseRequest{Engine: "postgresql", Action: "list_users", Port: 5432, AdminUsername: "postgres"})
	if err != nil || !strings.Contains(command, "--dbname='postgres'") || !strings.Contains(command, "pg_roles") {
		t.Fatalf("command = %v %s", err, command)
	}
	parsed := ParseResponse(protocol.DatabaseRequest{Action: "list_users"}, "app\tlogin\npostgres\tsuperuser\n")
	if len(parsed.Users) != 2 || parsed.Users[0].Name != "app" {
		t.Fatalf("users = %+v", parsed.Users)
	}
}
