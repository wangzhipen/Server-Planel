package web

import "testing"

func TestDatabaseCredentialNames(t *testing.T) {
	cases := []struct {
		id, engine, host string
		ok               bool
	}{
		{"db-mysql-host-6f8db80c-77ac-45cd-a427-19755db8ec68", "mysql", "host-6f8db80c-77ac-45cd-a427-19755db8ec68", true},
		{"db-postgresql-host-1", "postgresql", "host-1", true},
		{"credential-4795667c", "", "", false},
		{"db-mysql", "", "", false},
		{"db--host-1", "", "", false},
	}
	for _, c := range cases {
		engine, host, ok := databaseCredential(c.id)
		if ok != c.ok || ok && (engine != c.engine || host != c.host) {
			t.Errorf("databaseCredential(%q) = %q %q %v", c.id, engine, host, ok)
		}
	}
}
