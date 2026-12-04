package web

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	dockerv8service "github.com/dapenginfo/server-panel-v4/internal/service/docker"
)

// agentLikeDocker answers like an Agent host: the container list is there,
// but inspect by name is refused.
type agentLikeDocker struct{ names []string }

func (agentLikeDocker) ValidateRequest(protocol.DockerRequest) error { return nil }
func (agentLikeDocker) Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error) {
	return protocol.DockerResponse{Success: false, Error: "container not in the host's list"}, nil
}
func (d agentLikeDocker) Refresh(context.Context, hosts.User, string) (core.Snapshot, error) {
	snapshot := core.Snapshot{}
	for _, name := range d.names {
		snapshot.Containers = append(snapshot.Containers, core.Container{ContainerID: "id-" + name, Name: "/" + name})
	}
	return snapshot, nil
}
func (d agentLikeDocker) ExecuteWithMode(ctx context.Context, user hosts.User, hostID, _ string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	return d.Execute(ctx, user, hostID, request)
}
func (d agentLikeDocker) RefreshWithMode(ctx context.Context, user hosts.User, hostID, _ string) (core.Snapshot, error) {
	return d.Refresh(ctx, user, hostID)
}

type allowAllHosts struct{}

func (allowAllHosts) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "h1"}, nil
}

func TestContainerRestorerFindsContainersByNameOnAgentHosts(t *testing.T) {
	service := dockerv8service.NewService(agentLikeDocker{names: []string{"web"}}, allowAllHosts{}, nil, nil)
	restorer := containerRestorer{docker: service}
	user := hosts.User{ID: "u1", Role: "admin"}
	if !restorer.exists(context.Background(), user, "h1", "web") {
		t.Fatal("a listed container was reported missing")
	}
	if restorer.exists(context.Background(), user, "h1", "other") {
		t.Fatal("an unlisted container was reported present")
	}
}
