package web

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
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
	if cluster.EventLog == nil && services.OpLogs != nil {
		store := services.OpLogs
		cluster.EventLog = func(ctx context.Context, hostID, clusterID string, events []k8s.EventLine) {
			lines := make([]oplog.PanelLine, 0, len(events))
			for _, event := range events {
				lines = append(lines, oplog.PanelLine{At: event.At, Level: event.Level, Message: event.Message})
			}
			if _, err := store.AppendPanel(ctx, hostID, oplog.KindK8sEvents, clusterID, lines); err != nil {
				log.Printf("k8s events to operational logs: %v", err)
			}
		}
	}
	if cluster.OutsideChanges == nil && services.LogAudit != nil {
		audits := services.LogAudit
		cluster.OutsideChanges = func(ctx context.Context, hostIDs []string, target string, since time.Time) []k8s.Change {
			return outsideK8sChanges(ctx, audits, hostIDs, target, since)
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

// outsideK8sChanges reads the API audit events of one object made outside
// the panel (kubectl, CI, another tool) from the cluster's server hosts.
func outsideK8sChanges(ctx context.Context, audits *logaudit.Service, hostIDs []string, target string, since time.Time) []k8s.Change {
	if audits == nil || audits.Store == nil || len(hostIDs) == 0 {
		return nil
	}
	events, _, err := audits.Store.List(ctx, logaudit.Filter{HostIDs: hostIDs, Kinds: []string{logaudit.KindK8sWrite, logaudit.KindK8sDelete, logaudit.KindK8sRBAC}, Outcome: "success", Query: target, From: since, Limit: 50})
	if err != nil {
		return nil
	}
	out := []k8s.Change{}
	for _, event := range events {
		// The search matches substrings: keep this object only.
		if event.Target != target || !logaudit.K8sOutside(event.Kind, event.Fields) {
			continue
		}
		verb := event.Fields["verb"]
		// The client that made it (kubectl/v1.34…, a CI tool, …).
		summary := event.Fields["userAgent"]
		out = append(out, k8s.Change{ID: event.ID, User: event.Actor, Verb: verb, Summary: summary, At: event.At})
	}
	return out
}
