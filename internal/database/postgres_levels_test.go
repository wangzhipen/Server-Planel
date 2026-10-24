package database

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestPostgresPrivilegeLevels(t *testing.T) {
	base := protocol.DatabaseRequest{Engine: "postgresql", Port: 5432, AdminUsername: "postgres", Confirm: true, Action: "grant", User: "app", Database: "shop"}
	for level, want := range map[string]string{
		"READ":      `GRANT SELECT ON ALL TABLES IN SCHEMA public TO "app"`,
		"READWRITE": `GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO "app"`,
		"connect":   `GRANT CONNECT, TEMPORARY ON DATABASE "shop" TO "app"`,
	} {
		request := base
		request.Permission = level
		if err := ValidateRequest(request, nil); err != nil {
			t.Fatalf("%s rejected: %v", level, err)
		}
		sql := PostgresSQL(request)
		if !strings.Contains(sql, want) || !strings.HasPrefix(sql, `REVOKE ALL ON ALL TABLES IN SCHEMA public FROM "app"`) {
			t.Fatalf("%s sql = %s", level, sql)
		}
		command, err := commandFor(request)
		if err != nil || !strings.Contains(command, "--dbname='shop'") || !strings.Contains(command, "ON_ERROR_STOP=1") {
			t.Fatalf("%s command = %v %s", level, err, command)
		}
	}
	read := base
	read.Permission = "READ"
	if sql := PostgresSQL(read); !strings.Contains(sql, `ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public GRANT SELECT ON TABLES TO %I', o, 'app')`) {
		t.Fatalf("default privileges missing: %s", sql)
	}
	owner := base
	if command, _ := commandFor(owner); !strings.Contains(command, "--dbname='postgres'") || !strings.Contains(PostgresSQL(owner), `OWNER TO "app"`) {
		t.Fatalf("ownership grant = %s", command)
	}
	revoke := base
	revoke.Action = "revoke"
	if command, _ := commandFor(revoke); !strings.Contains(command, "--dbname='shop'") || !strings.Contains(PostgresSQL(revoke), `REVOKE ALL PRIVILEGES ON DATABASE "shop" FROM "app"`) {
		t.Fatalf("revoke = %s", command)
	}
	bad := base
	bad.Permission = "SUPERUSER"
	if ValidateRequest(bad, nil) == nil {
		t.Fatal("unknown level accepted")
	}
}
