package restoredrill

import (
	"context"
	"os"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Center gives a runner the backup center.
type Center struct{ Service *backupcenter.Service }

func (c Center) Policy(ctx context.Context, actor hosts.User, id string) (backupcenter.Policy, error) {
	return c.Service.GetPolicyForActor(ctx, actor, id)
}

func (c Center) Policies(ctx context.Context) ([]backupcenter.Policy, error) {
	return c.Service.ListPolicies(ctx)
}

func (c Center) Latest(ctx context.Context, actor hosts.User, policyID string) (backupcenter.Artifact, bool, error) {
	artifacts, err := c.Service.ListArtifactsForActor(ctx, actor, backupcenter.ArtifactFilter{Limit: 5000})
	if err != nil {
		return backupcenter.Artifact{}, false, err
	}
	var latest *backupcenter.Artifact
	for index := range artifacts {
		item := artifacts[index]
		if item.PolicyID == policyID && item.State == backupcenter.ArtifactSucceeded && (latest == nil || item.CreatedAt.After(latest.CreatedAt)) {
			latest = &artifacts[index]
		}
	}
	if latest == nil {
		return backupcenter.Artifact{}, false, nil
	}
	return *latest, true, nil
}

func (c Center) Manifest(ctx context.Context, item backupcenter.Artifact) (backupcenter.Manifest, error) {
	return c.Service.DrillManifest(ctx, item)
}

func (c Center) Open(ctx context.Context, item backupcenter.Artifact) (string, func(), error) {
	return c.Service.OpenArchive(ctx, item)
}

func (c Center) Local(item backupcenter.Artifact) bool {
	if item.Path == "" {
		return false
	}
	info, err := os.Stat(item.Path)
	return err == nil && !info.IsDir()
}

func (c Center) Save(ctx context.Context, drill backupcenter.Drill) error {
	return c.Service.SaveDrillReport(ctx, drill)
}

func (c Center) Get(ctx context.Context, id string) (backupcenter.Drill, error) {
	return c.Service.DrillReport(ctx, id)
}

func (c Center) List(ctx context.Context, policyID string, limit int) ([]backupcenter.Drill, error) {
	return c.Service.RecentDrills(ctx, policyID, limit)
}
