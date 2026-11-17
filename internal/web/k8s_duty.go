package web

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
)

// k8sItems are the clusters' duty lines (design KC1): releases, failed
// builds and credentials close to expiry. A node that is not ready already
// reaches the card as a critical alert.
func k8sItems(ctx context.Context, service *k8s.Service, now time.Time) ([]duty.Item, error) {
	facts, err := service.DutyFacts(ctx, now.Add(-72*time.Hour))
	if err != nil {
		return nil, err
	}
	out := []duty.Item{}
	ref := func(cluster k8s.Cluster, kind, id, section string) duty.Ref {
		return duty.Ref{Type: kind, ID: id, HostID: firstNonEmpty(cluster.HostID, cluster.RelayHostID), Path: "/k8s/" + url.PathEscape(cluster.ID) + "/" + section}
	}
	// A cluster reached directly (no Agent host) is shown to administrators only.
	hostless := func(cluster k8s.Cluster) bool { return cluster.HostID == "" && cluster.RelayHostID == "" }
	for _, release := range facts.Releases {
		cluster, ok := facts.Clusters[release.ClusterID]
		if !ok {
			continue
		}
		params := map[string]string{"workload": release.Namespace + "/" + release.Workload, "cluster": cluster.Name, "image": release.Image,
			"weight": strconv.Itoa(release.Weight), "reason": release.Reason, "reasonEn": release.ReasonEN, "clusterId": cluster.ID}
		base := "/api/v8/k8s/clusters/" + url.PathEscape(cluster.ID) + "/releases/" + url.PathEscape(release.ID)
		revert := &duty.Undo{Method: "POST", Path: base + "/revert"}
		finished := release.UpdatedAt
		if release.FinishedAt != nil {
			finished = *release.FinishedAt
		}
		var item duty.Item
		switch release.State {
		case k8s.ReleasePreparing, k8s.ReleaseWatching, k8s.ReleasePromoting:
			item = duty.New(duty.GroupWatching, duty.KindK8sReleaseWatching, "k8s-release:"+release.ID, params)
			item.At = release.StartedAt
			if release.State != k8s.ReleasePromoting {
				item.Undo = revert
			}
		case k8s.ReleaseUndecided:
			item = duty.New(duty.GroupDecide, duty.KindK8sReleaseUndecided, "k8s-release-undecided:"+release.ID, params)
			item.Level, item.At, item.Undo = "warning", release.UpdatedAt, revert
		case k8s.ReleaseReverted:
			if release.DecidedBy != "system" {
				continue
			}
			item = duty.New(duty.GroupDecide, duty.KindK8sReleaseReverted, "k8s-release-reverted:"+release.ID, params)
			item.Level, item.At, item.Actor = "warning", finished, duty.ActorSystem
		case k8s.ReleaseFailed:
			item = duty.New(duty.GroupDecide, duty.KindK8sReleaseFailed, "k8s-release-failed:"+release.ID, params)
			item.Level, item.At, item.Actor = "critical", finished, duty.ActorSystem
		case k8s.ReleasePromoted:
			if now.Sub(finished) > 24*time.Hour {
				continue
			}
			item = duty.New(duty.GroupHandled, duty.KindK8sReleasePromoted, "k8s-release-promoted:"+release.ID, params)
			item.At = finished
			if release.DecidedBy == "" || release.DecidedBy == "system" {
				item.Actor = duty.ActorSystem
			}
		default:
			continue
		}
		item.Ref = ref(cluster, "k8s_release", release.ID, "delivery")
		item.AdminOnly = hostless(cluster)
		if item.Undo != nil {
			item.Actions = []string{duty.ActionUndo}
		}
		out = append(out, item)
	}
	for _, build := range facts.FailedBuilds {
		cluster := facts.Clusters[build.ClusterID]
		item := duty.New(duty.GroupDecide, duty.KindK8sBuildFailed, "k8s-build-failed:"+build.ID, map[string]string{"repo": build.Repo, "ref": build.Ref, "cluster": cluster.Name, "error": build.Error})
		item.Level, item.At, item.Ref = "warning", build.StartedAt, ref(cluster, "k8s_build", build.ID, "delivery")
		item.AdminOnly = true // builds are an administrator's page
		if build.Trigger == "webhook" {
			item.Actor = duty.ActorSystem
		}
		out = append(out, item)
	}
	for _, cluster := range facts.Clusters {
		for _, credential := range cluster.Credentials() {
			days := int(credential.NotAfter.Sub(now).Hours() / 24)
			// The panel renews its own token; one this close has failed to.
			limit := 30
			if credential.Kind == "token" {
				limit = 7
			}
			if days > limit {
				continue
			}
			item := duty.New(duty.GroupDecide, duty.KindK8sCertExpiring, "k8s-cert:"+cluster.ID+":"+credential.Kind+":"+credential.NotAfter.Format("20060102"),
				map[string]string{"what": credential.Zh, "whatEn": credential.En, "days": strconv.Itoa(max(days, 0)), "cluster": cluster.Name})
			item.Level, item.At, item.Ref = "warning", now, ref(cluster, "k8s_cluster", cluster.ID, "overview")
			if days <= 7 {
				item.Level = "critical"
			}
			item.AdminOnly = true // renewing is an administrator's action
			out = append(out, item)
		}
	}
	return out, nil
}
