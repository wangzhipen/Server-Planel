package hosts

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestServiceCreatesValidatedDirectAndAgentHosts(t *testing.T) {
	store := NewMemoryRepository()
	service := NewService(store)
	if _, err := service.Create(context.Background(), Host{ID: "direct-a", Name: "Direct", Address: "192.0.2.10", ConnectionMode: "direct"}); !errors.Is(err, ErrInvalidHost) {
		t.Fatalf("direct host without credential = %v", err)
	}
	host, err := service.Create(context.Background(), Host{Name: "Agent", Address: "192.0.2.11", ConnectionMode: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	if host.ID == "" || !validID(host.ID) || !strings.HasPrefix(host.ID, "host-") || !host.Enabled || host.SSHPort != 22 || host.RDPPort != 3389 || host.OS != "unknown" || host.CreatedAt.IsZero() {
		t.Fatalf("normalized agent host = %#v", host)
	}
	direct, err := service.Create(context.Background(), Host{ID: "direct-a", Name: "Direct", Address: "192.0.2.10", ConnectionMode: "direct", CredentialID: "credential-a"})
	if err != nil || direct.CredentialID != "credential-a" {
		t.Fatalf("direct host = %#v, %v", direct, err)
	}
}

func TestServiceUpdateAndDeletePreserveStableID(t *testing.T) {
	store := NewMemoryRepository(Host{ID: "agent-a", Name: "Old", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true})
	service := NewService(store)
	updated, err := service.Update(context.Background(), "agent-a", Host{Name: "New", Address: "192.0.2.11", ConnectionMode: "agent", Enabled: false})
	if err != nil || updated.ID != "agent-a" || updated.Enabled || updated.SSHPort != 22 {
		t.Fatalf("updated = %#v, %v", updated, err)
	}
	if err := service.Delete(context.Background(), "agent-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("agent-a"); !errors.Is(err, ErrDenied) {
		t.Fatalf("deleted host = %v", err)
	}
}

func TestServiceProtectsVMLabManagedHostRecords(t *testing.T) {
	const managedHostID = "host-vm-11111111-1111-4111-8111-111111111111"
	store := NewMemoryRepository(Host{ID: managedHostID, Name: "VM workspace", Address: "192.0.2.50", ConnectionMode: "agent", Enabled: true})
	service := NewService(store)

	if _, err := service.Update(context.Background(), managedHostID, Host{Name: "changed", Address: "192.0.2.51", ConnectionMode: "agent"}); !errors.Is(err, ErrManagedHost) {
		t.Fatalf("managed VM host update error = %v, want ErrManagedHost", err)
	}
	if err := service.Delete(context.Background(), managedHostID); !errors.Is(err, ErrManagedHost) {
		t.Fatalf("managed VM host delete error = %v, want ErrManagedHost", err)
	}
	if _, err := store.Get(managedHostID); err != nil {
		t.Fatalf("generic host operations changed the VM-owned host record: %v", err)
	}
}

func TestServiceRejectsDuplicateExplicitID(t *testing.T) {
	store := NewMemoryRepository(Host{ID: "explicit-id", Name: "Existing", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true})
	service := NewService(store)
	_, err := service.Create(context.Background(), Host{ID: "explicit-id", Name: "Duplicate", Address: "192.0.2.11", ConnectionMode: "agent"})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate explicit id error=%v", err)
	}
}

func TestAccessResolverCountsCredentialReferencesIncludingDisabledHosts(t *testing.T) {
	resolver := NewAccessResolver(NewMemoryRepository(
		Host{ID: "active", CredentialID: "credential-1", Enabled: true},
		Host{ID: "disabled", CredentialID: "credential-1", Enabled: false},
		Host{ID: "other", CredentialID: "credential-2", Enabled: true},
	), nil)
	count, err := resolver.CredentialUsage(" credential-1 ")
	if err != nil || count != 2 {
		t.Fatalf("credential usage = %d, %v", count, err)
	}
}
