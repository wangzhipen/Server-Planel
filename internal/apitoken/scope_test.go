package apitoken

import (
	"context"
	"errors"
	"testing"
)

func TestScopeAllows(t *testing.T) {
	cases := []struct {
		name  string
		token Token
		path  string
		ok    bool
	}{
		{"no scope reaches anything", Token{}, "/api/v8/users", true},
		{"host list", Token{Hosts: []string{"h1"}}, "/api/v8/hosts", true},
		{"own host", Token{Hosts: []string{"h1"}}, "/api/v8/hosts/h1/docker/containers", true},
		{"own host summary", Token{Hosts: []string{"h1"}}, "/api/v8/hosts/h1", true},
		{"other host", Token{Hosts: []string{"h1"}}, "/api/v8/hosts/h2/docker/containers", false},
		{"not about a host", Token{Hosts: []string{"h1"}}, "/api/v8/port-mappings", false},
		{"users while host limited", Token{Hosts: []string{"h1"}}, "/api/v8/users", false},
		{"module on host", Token{Modules: []string{"docker"}}, "/api/v8/hosts/h2/docker/containers", true},
		{"other module on host", Token{Modules: []string{"docker"}}, "/api/v8/hosts/h2/files/list", false},
		{"operation area counts as module", Token{Modules: []string{"cron"}}, "/api/v8/hosts/h2/operations/cron", true},
		{"other operation area", Token{Modules: []string{"cron"}}, "/api/v8/hosts/h2/operations/services", false},
		{"module covers its sub pages", Token{Modules: []string{"database"}}, "/api/v8/hosts/h2/database-pitr/status", true},
		{"prefix is not a module", Token{Modules: []string{"file"}}, "/api/v8/hosts/h2/files/list", false},
		{"top level module", Token{Modules: []string{"alerts"}}, "/api/v8/alerts/rules", true},
		{"top level other", Token{Modules: []string{"alerts"}}, "/api/v8/users", false},
		{"module limited still lists hosts", Token{Modules: []string{"docker"}}, "/api/v8/hosts", true},
		{"both", Token{Hosts: []string{"h1"}, Modules: []string{"docker"}}, "/api/v8/hosts/h1/docker/containers", true},
		{"both, wrong module", Token{Hosts: []string{"h1"}, Modules: []string{"docker"}}, "/api/v8/hosts/h1/files/list", false},
		{"both, wrong host", Token{Hosts: []string{"h1"}, Modules: []string{"docker"}}, "/api/v8/hosts/h2/docker/containers", false},
		{"dot segments", Token{Hosts: []string{"h1"}}, "/api/v8/hosts/h1/../h2/docker", false},
		{"empty segment", Token{Hosts: []string{"h1"}}, "/api/v8/hosts//h2", false},
		{"outside v8", Token{Hosts: []string{"h1"}}, "/api/v7/hosts/h1", false},
	}
	for _, c := range cases {
		err := c.token.Allows(c.path)
		if (err == nil) != c.ok {
			t.Errorf("%s: Allows(%q) = %v, want ok=%v", c.name, c.path, err, c.ok)
		}
	}
}

func TestCreateKeepsAndChecksScope(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	token, _, err := service.Create(ctx, "u1", "joan", "deploy", false, 30, Scope{Hosts: []string{" h2", "h1", "h1", ""}, Modules: []string{"docker"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(token.Hosts) != 2 || token.Hosts[0] != "h1" || token.Hosts[1] != "h2" || len(token.Modules) != 1 {
		t.Fatalf("scope = %v %v", token.Hosts, token.Modules)
	}
	if _, _, err := service.Create(ctx, "u1", "joan", "bad", false, 30, Scope{Hosts: []string{"h1/../h2"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a host id with a slash was accepted: %v", err)
	}
	if _, _, err := service.Create(ctx, "u1", "joan", "bad", false, 30, Scope{Modules: []string{"Docker!"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad module was accepted: %v", err)
	}
	unscoped, _, err := service.Create(ctx, "u1", "joan", "all", false, 30)
	if err != nil || unscoped.Hosts != nil || unscoped.Modules != nil {
		t.Fatalf("unscoped token = %+v, %v", unscoped, err)
	}
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	return &Service{Store: &memoryStore{values: map[string]string{}}}
}
