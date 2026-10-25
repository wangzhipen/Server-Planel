package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const configAnnotation = "server-panel.io/config-digest"

// configDigest identifies the scrape configuration the panel deploys.
func configDigest() string {
	sum := sha256.Sum256([]byte(prometheusConfig()))
	return hex.EncodeToString(sum[:8])
}

// ScrapeTarget is one Prometheus scrape target.
type ScrapeTarget struct {
	Job       string `json:"job"`
	Instance  string `json:"instance"`
	Health    string `json:"health"`
	LastError string `json:"lastError,omitempty"`
}

func monitorTargets(ctx context.Context, client *Client, config MonitorConfig) []ScrapeTarget {
	var response struct {
		Data struct {
			ActiveTargets []struct {
				Labels    map[string]string `json:"labels"`
				Health    string            `json:"health"`
				LastError string            `json:"lastError"`
			} `json:"activeTargets"`
		} `json:"data"`
	}
	if client.Do(ctx, Request{Path: promPath(config, "api/v1/targets")}, &response) != nil {
		return nil
	}
	out := []ScrapeTarget{}
	for _, item := range response.Data.ActiveTargets {
		out = append(out, ScrapeTarget{Job: item.Labels["job"], Instance: item.Labels["instance"], Health: item.Health, LastError: item.LastError})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Job != out[j].Job {
			return out[i].Job < out[j].Job
		}
		return out[i].Instance < out[j].Instance
	})
	return out
}

// monitorConfigOutdated reports whether the deployed scrape configuration
// differs from the one the panel deploys now.
func monitorConfigOutdated(ctx context.Context, client *Client) bool {
	var configMap map[string]any
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + SystemNamespace + "/configmaps/sp-prometheus-config"}, &configMap) != nil {
		return false
	}
	return str(configMap, "data", "prometheus.yml") != prometheusConfig()
}

// MonitorRefresh updates a deployed stack's scrape configuration and
// Prometheus' permissions, then restarts Prometheus to load them.
func (s *Service) MonitorRefresh(ctx context.Context, user hosts.User, clusterID string) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	config, err := s.Store.monitorConfig(ctx, clusterID)
	if err != nil {
		return err
	}
	tier, ok := TierByID(config.Tier)
	if config.Mode != "deployed" || !ok {
		return fmt.Errorf("%w: only the panel's own monitoring stack can be updated", ErrInvalid)
	}
	var objects []map[string]any
	for _, object := range MonitorObjects(tier, true, 0) {
		name := str(object, "metadata", "name")
		if (object["kind"] == "ConfigMap" && name == "sp-prometheus-config") || (object["kind"] == "ClusterRole" && name == "sp-prometheus") {
			objects = append(objects, object)
		}
	}
	// The panel's field manager owns the whole Deployment from the deploy,
	// so a partial apply would drop every field it leaves out (selector,
	// containers): send the live object with the new digest instead.
	_, _, client, err := s.resolve(ctx, user, clusterID, "deployments")
	if err != nil {
		return err
	}
	var live map[string]any
	if err := client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + SystemNamespace + "/deployments/sp-prometheus"}, &live); err != nil {
		return translate(err)
	}
	objects = append(objects, restartedCopy(live, configAnnotation, configDigest()))
	plan, err := s.plan(ctx, user, clusterID, objects, true)
	if err != nil {
		return err
	}
	if plan.Blocked {
		return fmt.Errorf("%w: the update is blocked by the cluster policy", ErrInvalid)
	}
	var confirmed []string
	for _, need := range plan.Decision.Confirmations {
		confirmed = append(confirmed, fmt.Sprintf("%d:%s", need.Index, need.Code))
	}
	if _, err := s.Apply(ctx, user, clusterID, ApplyInput{Objects: objects, Confirmed: confirmed, TakeOver: true, PanelSystem: true, Action: "k8s.monitoring.refresh"}); err != nil {
		return err
	}
	config.Events = append(config.Events, s.now().Format("01-02 15:04")+" scrape configuration updated ("+configDigest()+")")
	return s.Store.saveMonitorConfig(ctx, clusterID, config)
}

// restartedCopy is a live object ready to apply again with one pod template
// annotation set: server-owned metadata and the status are dropped.
func restartedCopy(live map[string]any, key, value string) map[string]any {
	out := map[string]any{"apiVersion": live["apiVersion"], "kind": live["kind"], "spec": live["spec"]}
	metadata, _ := live["metadata"].(map[string]any)
	meta := map[string]any{"name": metadata["name"], "namespace": metadata["namespace"]}
	for _, field := range []string{"labels", "annotations"} {
		if value, ok := metadata[field]; ok {
			meta[field] = value
		}
	}
	if annotations, ok := meta["annotations"].(map[string]any); ok {
		delete(annotations, "kubectl.kubernetes.io/last-applied-configuration")
		delete(annotations, "deployment.kubernetes.io/revision")
	}
	out["metadata"] = meta
	spec, _ := out["spec"].(map[string]any)
	if spec == nil {
		spec = map[string]any{}
		out["spec"] = spec
	}
	template, _ := spec["template"].(map[string]any)
	if template == nil {
		template = map[string]any{}
		spec["template"] = template
	}
	templateMeta, _ := template["metadata"].(map[string]any)
	if templateMeta == nil {
		templateMeta = map[string]any{}
		template["metadata"] = templateMeta
	}
	annotations, _ := templateMeta["annotations"].(map[string]any)
	if annotations == nil {
		annotations = map[string]any{}
		templateMeta["annotations"] = annotations
	}
	annotations[key] = value
	return out
}
