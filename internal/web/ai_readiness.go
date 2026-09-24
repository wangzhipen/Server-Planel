package web

import (
	"context"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type dockerReadinessSnapshotter interface {
	Refresh(context.Context, hosts.User, string) (docker.Snapshot, error)
}

// applyDockerReadiness replaces the Agent-advertised Docker capability with a
// live snapshot from the same authorized Docker controller used by V8. This
// keeps direct-SSH hosts eligible when Docker is actually healthy, and prevents
// stale Agent capability metadata from exposing tools while the daemon is down.
func applyDockerReadiness(ctx context.Context, probe dockerReadinessSnapshotter, actor hosts.User, hostID string, available map[string]bool) {
	delete(available, "docker")
	delete(available, "compose")
	delete(available, "docker.write")
	if probe == nil || strings.TrimSpace(hostID) == "" {
		return
	}
	snapshot, err := probe.Refresh(ctx, actor, hostID)
	if err != nil || !snapshot.Host.Installed || !snapshot.Host.Running {
		return
	}
	available["docker"] = true
	if snapshot.Host.WriteReady {
		available["docker.write"] = true
	}
	if strings.TrimSpace(snapshot.Host.ComposeVersion) != "" {
		available["compose"] = true
	}
}
