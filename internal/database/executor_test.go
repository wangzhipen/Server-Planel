package database

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestCommandForUsesClosedDatabaseActions(t *testing.T) {
	request := protocol.DatabaseRequest{Action: "create_database", Engine: "mariadb", Port: 13306, AdminUsername: "root", Database: "panel_test", Confirm: true}
	command, err := commandFor(request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, "CREATE DATABASE `panel_test`") || strings.Contains(command, "sh -c") {
		t.Fatalf("unexpected fixed command: %s", command)
	}
	request.Action = "arbitrary_shell"
	if _, err = commandFor(request); err == nil {
		t.Fatal("arbitrary action was accepted")
	}
	grant, err := commandFor(protocol.DatabaseRequest{Action: "grant", Engine: "mariadb", Port: 13306, AdminUsername: "dapeng", Database: "v7_accept_db", User: "v7_accept_user", Confirm: true})
	if err != nil || !strings.Contains(grant, "--execute='GRANT ALL PRIVILEGES ON `v7_accept_db`.* TO") || strings.Contains(grant, "--execute=\"GRANT") {
		t.Fatalf("grant command=%q err=%v", grant, err)
	}
	size, err := commandFor(protocol.DatabaseRequest{Action: "size", Engine: "mariadb", Port: 13306, AdminUsername: "dapeng", Database: "v7_accept_db"})
	if err != nil || !strings.Contains(size, "information_schema.tables") || !strings.Contains(size, "v7_accept_db") {
		t.Fatalf("size command=%q err=%v", size, err)
	}
}

func TestParseResponseListsDatabasesAndUsers(t *testing.T) {
	databases := ParseResponse(protocol.DatabaseRequest{Action: "list_databases"}, "mysql\napp\n")
	if len(databases.Databases) != 2 || databases.Databases[1].Name != "app" {
		t.Fatalf("databases=%#v", databases.Databases)
	}
	users := ParseResponse(protocol.DatabaseRequest{Action: "list_users"}, "alice\t%\n")
	if len(users.Users) != 1 || users.Users[0].Name != "alice" || users.Users[0].Host != "%" {
		t.Fatalf("users=%#v", users.Users)
	}
}
