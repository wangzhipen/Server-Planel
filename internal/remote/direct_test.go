package remote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestResolveDirectConnectionUsesAuthorizedHostAndServerCredential(t *testing.T) {
	credentialKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
	credentialResolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), credentialKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = credentialResolver.Store("credential-1", "root", "secret", ""); err != nil {
		t.Fatal(err)
	}
	resolver := NewDirectResolver(
		hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "Linux", Address: "192.0.2.10", SSHPort: 2222, ConnectionMode: "direct", CredentialID: "credential-1", Enabled: true}), nil),
		credentialResolver,
	)
	connection, err := resolver.Resolve(context.Background(), hosts.User{ID: "admin-1", Role: "admin"}, "host-1")
	if err != nil {
		t.Fatal(err)
	}
	if connection.HostID != "host-1" || connection.Address != "192.0.2.10" || connection.Port != 2222 || connection.Username != "root" || connection.password != "secret" {
		t.Fatal("connection metadata or server-resolved credential is invalid")
	}
}

func TestDirectConnectionDoesNotSerializeCredentialSecrets(t *testing.T) {
	connection := Connection{HostID: "host-1", Address: "192.0.2.10", Port: 22, Username: "root", password: "password", privateKey: "private-key"}
	payload, err := json.Marshal(connection)
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != `{"HostID":"host-1","Address":"192.0.2.10","Username":"root","Port":22}` {
		t.Fatalf("connection payload exposed an unexpected field")
	}
}

func TestResolveDirectConnectionRejectsUnauthorizedAndAgentHosts(t *testing.T) {
	credentialKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
	credentialResolver, _ := credentials.NewResolver(credentials.NewMemoryRepository(), credentialKey)
	_, _ = credentialResolver.Store("credential-1", "root", "secret", "")
	resolver := NewDirectResolver(
		hosts.NewAccessResolver(hosts.NewMemoryRepository(
			hosts.Host{ID: "direct", Address: "192.0.2.10", SSHPort: 22, ConnectionMode: "direct", CredentialID: "credential-1", Enabled: true},
			hosts.Host{ID: "agent", Address: "192.0.2.11", SSHPort: 22, ConnectionMode: "agent", CredentialID: "credential-1", Enabled: true},
		), map[string][]string{"member": {"agent"}}),
		credentialResolver,
	)
	if _, err := resolver.Resolve(context.Background(), hosts.User{ID: "member", Role: "member"}, "direct"); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("unauthorized direct host error = %v", err)
	}
	if _, err := resolver.Resolve(context.Background(), hosts.User{ID: "member", Role: "member"}, "agent"); !errors.Is(err, ErrAgentChannelRequired) {
		t.Fatalf("agent host error = %v", err)
	}
}

func TestResolveDirectConnectionRejectsMissingCredential(t *testing.T) {
	credentialResolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewDirectResolver(hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Address: "192.0.2.10", SSHPort: 22, ConnectionMode: "direct", Enabled: true}), nil), credentialResolver)
	_, err = resolver.Resolve(context.Background(), hosts.User{ID: "admin-1", Role: "admin"}, "host-1")
	if !errors.Is(err, ErrCredentialMissing) {
		t.Fatalf("error = %v, want ErrCredentialMissing", err)
	}
}

func TestResolveRescueReachesOnlyAgentHostsWithACredential(t *testing.T) {
	credentialKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
	credentialResolver, _ := credentials.NewResolver(credentials.NewMemoryRepository(), credentialKey)
	_, _ = credentialResolver.Store("credential-1", "root", "secret", "")
	resolver := NewDirectResolver(
		hosts.NewAccessResolver(hosts.NewMemoryRepository(
			hosts.Host{ID: "direct", Address: "192.0.2.10", SSHPort: 22, ConnectionMode: "direct", CredentialID: "credential-1", Enabled: true},
			hosts.Host{ID: "agent", Address: "192.0.2.11", ConnectionMode: "agent", CredentialID: "credential-1", Enabled: true},
			hosts.Host{ID: "bare", Address: "192.0.2.12", ConnectionMode: "agent", Enabled: true},
		), nil),
		credentialResolver,
	)
	admin := hosts.User{ID: "admin-1", Role: "admin"}
	connection, err := resolver.ResolveRescue(context.Background(), admin, "agent")
	if err != nil || connection.Port != 22 || connection.Username != "root" || connection.password != "secret" {
		t.Fatalf("rescue connection = %+v, %v", connection, err)
	}
	if _, err := resolver.ResolveRescue(context.Background(), admin, "direct"); !errors.Is(err, ErrDirectModeInvalid) {
		t.Fatalf("direct host error = %v", err)
	}
	if _, err := resolver.ResolveRescue(context.Background(), admin, "bare"); !errors.Is(err, ErrNoRescueCredential) {
		t.Fatalf("agent host without credential error = %v", err)
	}
}
