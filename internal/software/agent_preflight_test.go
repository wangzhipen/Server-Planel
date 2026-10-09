package software

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"testing"
)

type deniedSoftwareHost struct{}

func (deniedSoftwareHost) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{}, hosts.ErrDenied
}

func TestAgentArtifactPreflightDoesNotStageBeforeAuthorization(t *testing.T) {
	sessions := agentsession.New(deniedSoftwareHost{}, nil)
	executor := &AgentExecutor{Sessions: sessions, Tunnel: agenttunnel.New(nil, sessions)}
	// No cache or file stager: a read-only preflight must still reach the
	// authorized live capability channel, without downloading or transferring.
	err := executor.Preflight(context.Background(), hosts.User{ID: "other"}, hosts.Host{ID: "h", OS: "centos", ConnectionMode: "agent"}, "docker-compose", ManagedComposeVersion, DefaultTargetDir)
	if !errors.Is(err, agentsession.ErrDenied) {
		t.Fatalf("expected authorization rejection without artifact staging, got %v", err)
	}
}
