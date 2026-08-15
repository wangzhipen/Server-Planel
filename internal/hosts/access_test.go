package hosts

import "testing"

func TestHostAccessResolverScopesMembersAndKeepsAdminGlobal(t *testing.T) {
	repository := NewMemoryRepository(
		Host{ID: "host-a", Name: "A", Enabled: true},
		Host{ID: "host-b", Name: "B", Enabled: true},
	)
	resolver := NewAccessResolver(repository, map[string][]string{"member-1": {"host-b"}})

	adminHosts, err := resolver.AccessibleHosts(User{ID: "admin-1", Role: "admin"})
	if err != nil || len(adminHosts) != 2 {
		t.Fatalf("admin access = %#v, %v", adminHosts, err)
	}
	if _, err := resolver.AuthorizeHost(User{ID: "member-1", Role: "member"}, "host-a"); err == nil {
		t.Fatal("member must not access an unassigned host")
	}
	if host, err := resolver.AuthorizeHost(User{ID: "member-1", Role: "member"}, "host-b"); err != nil || host.ID != "host-b" {
		t.Fatalf("assigned host = %#v, %v", host, err)
	}
}

func TestAccessibleHostsExcludesDisabledHostsForEveryRole(t *testing.T) {
	repository := NewMemoryRepository(
		Host{ID: "enabled", Name: "Enabled", Enabled: true},
		Host{ID: "disabled", Name: "Disabled", Enabled: false},
	)
	resolver := NewAccessResolver(repository, map[string][]string{"member-1": {"enabled", "disabled"}})
	for _, user := range []User{{ID: "admin-1", Role: "admin"}, {ID: "member-1", Role: "member"}} {
		visible, err := resolver.AccessibleHosts(user)
		if err != nil || len(visible) != 1 || visible[0].ID != "enabled" {
			t.Fatalf("visible hosts for %#v = %#v, %v", user, visible, err)
		}
	}
}
