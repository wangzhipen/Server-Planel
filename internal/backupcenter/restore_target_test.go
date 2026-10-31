package backupcenter

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The archive holds the directory itself, so choosing that directory as the
// target restores it in place instead of nesting /opt/x/x.
func TestRestoreTargetOfTheSourceDirectoryIsInPlace(t *testing.T) {
	host := hosts.Host{ID: "agent-host", ConnectionMode: "agent", Enabled: true}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(host), nil)
	executor := &RemoteFilesExecutor{Hosts: access, AgentFiles: &fakeAgentFiles{}, JobPoll: time.Millisecond, Shell: fakeAgentJob(func(string) (string, int) { return "exists\nunwritable=0\n", 0 })}
	admin := hosts.User{ID: "admin", Role: "admin"}
	source := Source{Kind: SourceFiles, HostID: host.ID, Path: "/opt/site"}
	for requested, want := range map[string]string{"": "/opt", "/opt/site": "/opt", "/srv/restore": "/srv/restore"} {
		got, _, err := executor.RestoreTarget(context.Background(), admin, source, requested)
		if err != nil || got != want {
			t.Fatalf("target for %q = %q, %v; want %q", requested, got, err, want)
		}
	}
}
