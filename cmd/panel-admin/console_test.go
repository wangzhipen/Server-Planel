package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

type memoryStore map[string]string

func (m memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m memoryStore) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

type brokenStore struct{ memoryStore }

func (brokenStore) SetMany(context.Context, map[string]string) error { return errors.New("disk full") }

func TestParseCommand(t *testing.T) {
	cases := []struct {
		args         []string
		action, user string
		ok           bool
	}{
		{[]string{"reset-password", "admin"}, "reset-password", "admin", true},
		{[]string{"reset-mfa", "ops"}, "reset-mfa", "ops", true},
		{[]string{"allow-all-addresses"}, "allow-all-addresses", "", true},
		{[]string{"reset-password"}, "", "", false},
		{[]string{"reset-password", " "}, "", "", false},
		{[]string{"allow-all-addresses", "extra"}, "", "", false},
		{[]string{"create-first-admin"}, "create-first-admin", "admin", true},
		{[]string{"create-first-admin", "root"}, "create-first-admin", "root", true},
		{[]string{"create-first-admin", " "}, "", "", false},
		{[]string{"create-first-admin", "a", "b"}, "", "", false},
		{[]string{"drop-database"}, "", "", false},
		{nil, "", "", false},
	}
	for _, c := range cases {
		action, user, ok := parseCommand(c.args)
		if action != c.action || user != c.user || ok != c.ok {
			t.Errorf("parseCommand(%q) = %q %q %v", c.args, action, user, ok)
		}
	}
}

func TestEnvFileValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server-panel.env")
	body := "# comment\nPANEL_DATABASE_URL=postgres://old\nOTHER=1\nPANEL_DATABASE_URL=\"postgres://panel@127.0.0.1/panel\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := envFileValue(path, "PANEL_DATABASE_URL"); got != "postgres://panel@127.0.0.1/panel" {
		t.Fatalf("the last value wins and quotes go: got %q", got)
	}
	if got := envFileValue(path, "MISSING"); got != "" {
		t.Fatalf("missing key: %q", got)
	}
	if got := envFileValue(filepath.Join(t.TempDir(), "none"), "PANEL_DATABASE_URL"); got != "" {
		t.Fatalf("missing file: %q", got)
	}
}

func TestClearAllowlistKeepsTheRestOfThePolicy(t *testing.T) {
	ctx := context.Background()
	service := settings.NewService(memoryStore{})
	policy := auth.DefaultPolicy()
	policy.AllowedNetworks = []string{"10.0.0.0/8", "203.0.113.7"}
	policy.MaxFailedLogins = 3
	policy.RequireMFAForAdmins = true
	if _, err := service.SaveSecurityPolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	before, err := clearAllowlist(ctx, service)
	if err != nil || before != 2 {
		t.Fatalf("before=%d err=%v", before, err)
	}
	after, _ := service.SecurityPolicy(ctx)
	if len(after.AllowedNetworks) != 0 || !after.AddressAllowed("198.51.100.9") {
		t.Fatalf("every address must be allowed again: %+v", after)
	}
	if after.MaxFailedLogins != 3 || !after.RequireMFAForAdmins {
		t.Fatalf("the rest of the policy must stay: %+v", after)
	}
}

func TestClearAllowlistReportsAFailedSave(t *testing.T) {
	service := settings.NewService(brokenStore{memoryStore{}})
	if _, err := clearAllowlist(context.Background(), service); err == nil {
		t.Fatal("a failed save must be reported")
	}
}
