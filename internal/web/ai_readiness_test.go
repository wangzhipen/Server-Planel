package web

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type dockerReadinessProbeFake struct {
	snapshot docker.Snapshot
	err      error
	actor    hosts.User
	hostID   string
}

func (f *dockerReadinessProbeFake) Refresh(_ context.Context, actor hosts.User, hostID string) (docker.Snapshot, error) {
	f.actor, f.hostID = actor, hostID
	return f.snapshot, f.err
}

func TestApplyDockerReadinessUsesLiveSnapshotAndActor(t *testing.T) {
	probe := &dockerReadinessProbeFake{snapshot: docker.Snapshot{Host: docker.Host{Installed: true, Running: true, WriteReady: true, ComposeVersion: "2.27.1"}}}
	available := map[string]bool{"docker": true, "compose": true, "services": true}
	actor := hosts.User{ID: "admin-1", Role: "admin"}

	applyDockerReadiness(context.Background(), probe, actor, "host-direct-1", available)

	if !available["docker"] || !available["compose"] || !available["docker.write"] || !available["services"] {
		t.Fatalf("live Docker capabilities were not ready: %#v", available)
	}
	if probe.actor.ID != actor.ID || probe.actor.Role != actor.Role || probe.hostID != "host-direct-1" {
		t.Fatalf("Docker readiness lost authorization context: actor=%#v host=%q", probe.actor, probe.hostID)
	}
}

func TestApplyDockerReadinessDoesNotTrustStaleAgentCapability(t *testing.T) {
	for name, probe := range map[string]dockerReadinessSnapshotter{
		"daemon stopped": &dockerReadinessProbeFake{snapshot: docker.Snapshot{Host: docker.Host{Installed: true, Running: false, ComposeVersion: "2.27.1"}}},
		"probe failed":   &dockerReadinessProbeFake{err: errors.New("unavailable")},
		"probe missing":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			available := map[string]bool{"docker": true, "compose": true, "services": true}
			applyDockerReadiness(context.Background(), probe, hosts.User{ID: "admin-1", Role: "admin"}, "host-1", available)
			if available["docker"] || available["compose"] || available["docker.write"] || !available["services"] {
				t.Fatalf("stale Docker/Compose capability survived failed runtime verification: %#v", available)
			}
		})
	}
}
