package web

import (
	"context"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
)

// wireReleases connects K8s releases (design KA4) to the duty card and to
// the probes of the sites they serve.
func wireReleases(services *Services) {
	cluster := services.K8s
	if cluster == nil {
		return
	}
	if cluster.ReleaseChanged == nil {
		cluster.ReleaseChanged = func(context.Context, k8s.Release) {
			if feed := services.Duty; feed != nil {
				feed.Invalidate()
			}
		}
	}
	if cluster.ReleaseProbe == nil && services.Probe != nil {
		probes := services.Probe
		cluster.ReleaseProbe = func(ctx context.Context, hosts []string, since time.Time) (float64, bool) {
			return releaseProbe(ctx, probes, hosts, since)
		}
	}
}

// releaseProbe is 1 when the newest result since a time of every enabled
// probe of the hosts passed, 0 when one failed; false when no probe watches
// them or none ran yet.
func releaseProbe(ctx context.Context, probes *probe.Service, hosts []string, since time.Time) (float64, bool) {
	if probes == nil || probes.Store == nil {
		return 0, false
	}
	wanted := map[string]bool{}
	for _, host := range hosts {
		wanted[strings.ToLower(host)] = true
	}
	checks, err := probes.List(ctx)
	if err != nil {
		return 0, false
	}
	seen, value := false, 1.0
	for _, check := range checks {
		if !check.Enabled || !wanted[strings.ToLower(check.Site)] {
			continue
		}
		results, err := probes.Store.Results(ctx, check.ID, since, 200)
		if err != nil {
			continue
		}
		var newest *probe.Result
		for index := range results {
			result := results[index]
			if result.Skipped || result.Node == probe.RunNode || result.At.Before(since) {
				continue
			}
			if newest == nil || result.At.After(newest.At) {
				newest = &results[index]
			}
		}
		if newest == nil {
			continue
		}
		seen = true
		if !newest.OK {
			value = 0
		}
	}
	return value, seen
}
