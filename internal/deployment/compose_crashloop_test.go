package deployment

import (
	"context"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type crashLoopDocker struct {
	composeDockerFake
	looks int
}

func (d *crashLoopDocker) Execute(ctx context.Context, user hosts.User, hostID string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if request.Action == "compose_ps" {
		d.looks++
		if d.looks > 1 {
			return protocol.DockerResponse{Success: true, Output: "demo-1 Restarting (1) 3 seconds ago"}, nil
		}
	}
	return d.composeDockerFake.Execute(ctx, user, hostID, request)
}

// A crash-looping container is up for a moment; that first look must not count.
func TestComposeHealthRejectsAServiceThatDoesNotStayUp(t *testing.T) {
	manifest, _ := Find("compose-demo-agent")
	docker := &crashLoopDocker{composeDockerFake: composeDockerFake{composeAvailable: true}}
	executor := &AgentExecutor{Docker: docker, Files: &composeFilesFake{}, ComposeRoots: []string{"/opt/server-panel/compose"}}
	admin := hosts.User{ID: "admin", Role: "admin"}
	host := hosts.Host{ID: "host-1", ConnectionMode: "agent"}
	if err := executor.Install(context.Background(), admin, host, manifest, "task-crash", nil); err != nil {
		t.Fatal(err)
	}
	err := executor.Health(context.Background(), admin, host, manifest, "task-crash", nil)
	if err == nil || !strings.Contains(err.Error(), "没有保持运行") {
		t.Fatalf("err = %v", err)
	}
}
