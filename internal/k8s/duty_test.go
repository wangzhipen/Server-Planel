package k8s

import (
	"context"
	"testing"
	"time"
)

func TestDutyFactsListReleasesAndFailedBuilds(t *testing.T) {
	service, _, clock := releaseCluster(t)
	ctx := context.Background()
	release := startRelease(t, service, ReleaseInput{Namespace: "shop", Name: "web", Container: "web", Image: "shop:1.1", Strategy: StrategyCanary})
	build := Build{ID: "b1", ClusterID: "c1", Repo: "git.example/shop", Ref: "main", State: BuildFailed, StartedAt: clock.Now()}
	if err := service.Store.saveBuild(ctx, build); err != nil {
		t.Fatal(err)
	}
	facts, err := service.DutyFacts(ctx, clock.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := facts.Clusters["c1"]; !ok || len(facts.Releases) != 1 || facts.Releases[0].ID != release.ID || len(facts.FailedBuilds) != 1 {
		t.Fatalf("facts %+v", facts)
	}
	later, _ := service.DutyFacts(ctx, clock.Now().Add(time.Hour))
	if len(later.Releases) != 0 || len(later.FailedBuilds) != 0 {
		t.Fatalf("old facts kept: %+v", later)
	}
}
