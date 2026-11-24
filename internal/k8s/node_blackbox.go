package k8s

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Node blackbox & K8s probation link (design KC5): maps Kubernetes nodes to
// panel-managed hosts, flags NotReady nodes, and lets operators (or automatic
// monitors) request an immediate Agent blackbox seal on the underlying host.

type NodeHealthLink struct {
	NodeName          string `json:"nodeName"`
	Ready             bool   `json:"ready"`
	Reason            string `json:"reason,omitempty"`
	Message           string `json:"message,omitempty"`
	InternalIP        string `json:"internalIp,omitempty"`
	HostID            string `json:"hostId,omitempty"`
	BlackboxAvailable bool   `json:"blackboxAvailable"`
}

type NodeHealthLinksReport struct {
	ClusterID     string           `json:"clusterId"`
	CheckedAt     time.Time        `json:"checkedAt"`
	NotReadyCount int              `json:"notReadyCount"`
	Nodes         []NodeHealthLink `json:"nodes"`
}

// NodeHealthLinks inspects all cluster nodes and correlates them with the
// cluster's panel-managed hosts so blackbox snapshots can be sealed on failure.
func (s *Service) NodeHealthLinks(ctx context.Context, user hosts.User, clusterID string) (NodeHealthLinksReport, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return NodeHealthLinksReport{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return NodeHealthLinksReport{}, err
	}
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := client.Do(ctx, Request{Path: "/api/v1/nodes", Query: url.Values{"limit": {"500"}}, As: s.Identity(ctx, user)}, &list); err != nil {
		return NodeHealthLinksReport{}, err
	}

	report := NodeHealthLinksReport{
		ClusterID: cluster.ID,
		CheckedAt: time.Now().UTC(),
		Nodes:     []NodeHealthLink{},
	}
	for _, node := range list.Items {
		name := stringAt(node, "metadata", "name")
		ready, reason, msg := nodeReadyCondition(node)
		ip := nodeInternalIP(node)
		hostID := matchClusterHostID(cluster, name, ip)
		link := NodeHealthLink{
			NodeName:          name,
			Ready:             ready,
			Reason:            reason,
			Message:           msg,
			InternalIP:        ip,
			HostID:            hostID,
			BlackboxAvailable: hostID != "" && s.SealBlackbox != nil,
		}
		if !ready {
			report.NotReadyCount++
		}
		report.Nodes = append(report.Nodes, link)
	}
	sort.Slice(report.Nodes, func(i, j int) bool {
		if report.Nodes[i].Ready != report.Nodes[j].Ready {
			return !report.Nodes[i].Ready
		}
		return report.Nodes[i].NodeName < report.Nodes[j].NodeName
	})
	return report, nil
}

// SealNodeBlackbox requests an immediate blackbox seal on the managed host
// backing nodeName (KC5).
func (s *Service) SealNodeBlackbox(ctx context.Context, user hosts.User, clusterID, nodeName string) (string, error) {
	if user.Role == "readonly" {
		return "", ErrDenied
	}
	nodeName = strings.TrimSpace(nodeName)
	if nodeName == "" {
		return "", fmt.Errorf("%w: node name is required", ErrInvalid)
	}
	report, err := s.NodeHealthLinks(ctx, user, clusterID)
	if err != nil {
		return "", err
	}
	var matched *NodeHealthLink
	for i := range report.Nodes {
		if report.Nodes[i].NodeName == nodeName {
			matched = &report.Nodes[i]
			break
		}
	}
	if matched == nil {
		return "", fmt.Errorf("%w: node %q not found", ErrInvalid, nodeName)
	}
	if matched.HostID == "" {
		return "", fmt.Errorf("%w: node %q is not linked to a panel-managed host", ErrInvalid, nodeName)
	}
	if s.SealBlackbox == nil {
		return "", fmt.Errorf("%w: blackbox service is not configured", ErrNotReady)
	}
	detail := fmt.Sprintf("k8s cluster %s node %s (ready=%t %s)", clusterID, nodeName, matched.Ready, matched.Reason)
	if err := s.SealBlackbox(ctx, matched.HostID, detail); err != nil {
		return "", err
	}
	return matched.HostID, nil
}

func nodeReadyCondition(node map[string]any) (bool, string, string) {
	status, _ := node["status"].(map[string]any)
	conds, _ := status["conditions"].([]any)
	for _, raw := range conds {
		c, _ := raw.(map[string]any)
		if t, _ := c["type"].(string); t == "Ready" {
			st, _ := c["status"].(string)
			reason, _ := c["reason"].(string)
			msg, _ := c["message"].(string)
			return st == "True", reason, msg
		}
	}
	return false, "Unknown", "Ready condition missing"
}

func nodeInternalIP(node map[string]any) string {
	status, _ := node["status"].(map[string]any)
	addrs, _ := status["addresses"].([]any)
	for _, raw := range addrs {
		a, _ := raw.(map[string]any)
		if t, _ := a["type"].(string); t == "InternalIP" {
			addr, _ := a["address"].(string)
			return addr
		}
	}
	return ""
}

func matchClusterHostID(cluster Cluster, nodeName, internalIP string) string {
	for _, hostID := range cluster.ServerHosts {
		if hostID != "" && (strings.EqualFold(hostID, nodeName) || strings.EqualFold(hostID, internalIP)) {
			return hostID
		}
	}
	if cluster.HostID != "" {
		return cluster.HostID
	}
	if len(cluster.ServerHosts) > 0 {
		return cluster.ServerHosts[0]
	}
	return ""
}
