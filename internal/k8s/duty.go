package k8s

import (
	"context"
	"time"
)

// DutyFacts are what the duty card (design KC1) reads about clusters:
// recent releases, failed builds and credentials close to expiry.
type DutyFacts struct {
	Clusters     map[string]Cluster
	Releases     []Release
	FailedBuilds []Build
}

// DutyFacts reads every cluster's facts since a time.
func (s *Service) DutyFacts(ctx context.Context, since time.Time) (DutyFacts, error) {
	clusters, err := s.Store.List(ctx)
	if err != nil {
		return DutyFacts{}, err
	}
	facts := DutyFacts{Clusters: map[string]Cluster{}}
	for _, cluster := range clusters {
		facts.Clusters[cluster.ID] = cluster
		builds, err := s.Store.builds(ctx, cluster.ID, 20, BuildFailed)
		if err != nil {
			return DutyFacts{}, err
		}
		for _, build := range builds {
			if build.StartedAt.After(since) {
				facts.FailedBuilds = append(facts.FailedBuilds, build)
			}
		}
	}
	if facts.Releases, err = s.Store.releasesSince(ctx, since); err != nil {
		return DutyFacts{}, err
	}
	return facts, nil
}
