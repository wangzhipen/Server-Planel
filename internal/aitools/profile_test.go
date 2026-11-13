package aitools

import (
	"context"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func profileDeps(access string) *Deps {
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(
		hosts.Host{ID: "h1", Name: "web01", Address: "10.0.0.5", OS: "ubuntu", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "h2", Name: "db01", Enabled: true},
	), map[string][]string{"u1": {"h1"}})
	return &Deps{Hosts: resolver, HostAccess: func(context.Context, string) string { return access }}
}

func TestHostProfileReadsThePanelsRecords(t *testing.T) {
	result, err := profileDeps(ai.HostAIFull).hostProfile(context.Background(), ai.LocalCall{UserID: "u1", Role: hosts.RoleMember, HostID: "h1"})
	if err != nil {
		t.Fatal(err)
	}
	profile := result.(map[string]any)
	if profile["name"] != "web01" || profile["os"] != "ubuntu" || profile["aiAccess"] != ai.HostAIFull {
		t.Fatalf("profile: %v", profile)
	}
	if _, ok := profile["changes"]; ok {
		t.Fatal("a non-administrator saw the audit trail")
	}
	if !strings.Contains(profile["note"].(string), "不是实时状态") {
		t.Fatal("the profile does not say it is not live")
	}
}

func TestHostProfileRefusesOtherHostsAndAIOff(t *testing.T) {
	// A host the user cannot reach.
	if _, err := profileDeps(ai.HostAIFull).hostProfile(context.Background(), ai.LocalCall{UserID: "u1", Role: hosts.RoleMember, Arguments: map[string]any{"hostId": "h2"}}); err == nil {
		t.Fatal("profile of another user's host")
	}
	// A host whose AI access is off.
	if _, err := profileDeps(ai.HostAIOff).hostProfile(context.Background(), ai.LocalCall{UserID: "u1", Role: hosts.RoleMember, HostID: "h1"}); err == nil {
		t.Fatal("profile of a host with AI access off")
	}
	// A read-only host still has a profile: it only reads.
	if _, err := profileDeps(ai.HostAIReadOnly).hostProfile(context.Background(), ai.LocalCall{UserID: "u1", Role: hosts.RoleMember, HostID: "h1"}); err != nil {
		t.Fatalf("read-only host: %v", err)
	}
	if _, err := profileDeps(ai.HostAIFull).hostProfile(context.Background(), ai.LocalCall{UserID: "u1", Role: hosts.RoleMember}); err == nil {
		t.Fatal("profile without a host")
	}
}
