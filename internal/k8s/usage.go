package k8s

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Volume usage beyond the cluster host's Agent:
//   - Prometheus (the panel's monitoring or an existing one): kubelet
//     reports usage for CSI and other network volumes.
//   - Node measurement: on an administrator's request the panel starts a
//     short-lived read-only pod on each node holding node-local volumes
//     (other nodes of a multi-node cluster, imported clusters) and runs du
//     there. The result is kept for 30 minutes.

type claimUsage struct {
	used, capacity int64
}

type promUsageEntry struct {
	at     time.Time
	claims map[string]claimUsage // namespace/claim
}

var (
	promUsageCache sync.Map // cluster ID -> promUsageEntry
	nodeUsageCache sync.Map // cluster ID -> usageEntry
)

// promUsage reads kubelet_volume_stats from Prometheus (cached 2 minutes).
func (s *Service) promUsage(ctx context.Context, client *Client, cluster Cluster) map[string]claimUsage {
	if cached, ok := promUsageCache.Load(cluster.ID); ok && time.Since(cached.(promUsageEntry).at) < 2*time.Minute {
		return cached.(promUsageEntry).claims
	}
	config, err := s.Store.monitorConfig(ctx, cluster.ID)
	if err != nil || config.Mode == "" {
		return nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out := map[string]claimUsage{}
	used, err := s.promQuery(queryCtx, client, config, "kubelet_volume_stats_used_bytes", time.Time{})
	if err != nil {
		// Remembered too, so a Prometheus that is down does not slow
		// every storage page.
		promUsageCache.Store(cluster.ID, promUsageEntry{at: time.Now(), claims: out})
		return out
	}
	for _, sample := range used {
		key := sample.Labels["namespace"] + "/" + sample.Labels["persistentvolumeclaim"]
		out[key] = claimUsage{used: int64(sample.Value)}
	}
	if capacity, err := s.promQuery(queryCtx, client, config, "kubelet_volume_stats_capacity_bytes", time.Time{}); err == nil {
		for _, sample := range capacity {
			key := sample.Labels["namespace"] + "/" + sample.Labels["persistentvolumeclaim"]
			if entry, ok := out[key]; ok {
				entry.capacity = int64(sample.Value)
				out[key] = entry
			}
		}
	}
	promUsageCache.Store(cluster.ID, promUsageEntry{at: time.Now(), claims: out})
	return out
}

// cachedNodeUsage is the last node measurement, if recent.
func cachedNodeUsage(clusterID string) *usageEntry {
	if cached, ok := nodeUsageCache.Load(clusterID); ok && time.Since(cached.(usageEntry).at) < 30*time.Minute {
		entry := cached.(usageEntry)
		return &entry
	}
	return nil
}

// measureNodes runs one read-only measuring pod per node (in parallel) for
// the node-local paths of that node.
func (s *Service) measureNodes(ctx context.Context, client *Client, clusterID string, byNode map[string][]string) (*usageEntry, []string) {
	entry := usageEntry{at: time.Now(), used: map[string]int64{}}
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		problems []string
	)
	nodes := make([]string, 0, len(byNode))
	for node := range byNode {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	for _, node := range nodes {
		wg.Add(1)
		go func(node string, paths []string) {
			defer wg.Done()
			used, disks, err := measureNode(ctx, client, node, paths)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				problems = append(problems, node+": "+err.Error())
				return
			}
			for path, value := range used {
				entry.used[path] = value
			}
			entry.disks = append(entry.disks, disks...)
		}(node, byNode[node])
	}
	wg.Wait()
	nodeUsageCache.Store(clusterID, entry)
	return &entry, problems
}

func measurePodName(node string) string {
	sum := sha256.Sum256([]byte(node))
	return "sp-usage-" + hex.EncodeToString(sum[:5])
}

func measureNode(ctx context.Context, client *Client, node string, paths []string) (map[string]int64, []Disk, error) {
	name := measurePodName(node)
	roots := map[string]int{}
	var rootList []string
	var script strings.Builder
	var mounts, volumes []any
	for _, path := range paths {
		root := parentDir(path)
		index, ok := roots[root]
		if !ok {
			index = len(rootList)
			roots[root] = index
			rootList = append(rootList, root)
			mounts = append(mounts, map[string]any{"name": fmt.Sprintf("r%d", index), "mountPath": fmt.Sprintf("/r%d", index), "readOnly": true})
			volumes = append(volumes, map[string]any{"name": fmt.Sprintf("r%d", index), "hostPath": map[string]any{"path": root, "type": "Directory"}})
		}
		inside := fmt.Sprintf("/r%d/%s", index, strings.TrimPrefix(path[len(strings.TrimRight(root, "/")):], "/"))
		fmt.Fprintf(&script, "[ -d '%s' ] && echo \"@@USE $(du -sb -- '%s' 2>/dev/null | cut -f1) %s\"\n", inside, inside, path)
	}
	for index, root := range rootList {
		fmt.Fprintf(&script, "df -B1 -P -- /r%d | awk 'NR==2{print \"@@DISK \"$2\" \"$4\" %s:%s\"}'\n", index, node, root)
	}
	script.WriteString("echo @@END\n")
	pod := map[string]any{"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": name, "namespace": SystemNamespace, "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel", "app.kubernetes.io/component": "usage"}},
		"spec": map[string]any{"nodeName": node, "restartPolicy": "Never", "activeDeadlineSeconds": 150, "automountServiceAccountToken": false,
			"tolerations": []any{map[string]any{"operator": "Exists"}},
			"containers":  []any{withMounts(helperContainer("measure", []any{"sh", "-c", script.String()}), mounts...)},
			"volumes":     volumes}}
	pods, _ := LookupResource("pods")
	_ = client.Do(ctx, Request{Method: "DELETE", Path: pods.Path(SystemNamespace, name), As: panelIdentity}, nil)
	body, _ := json.Marshal(pod)
	created := false
	for attempt := 0; attempt < 10 && !created; attempt++ {
		err := client.Do(ctx, Request{Method: "POST", Path: pods.Path(SystemNamespace, ""), Body: body, ContentType: "application/json", As: panelIdentity}, nil)
		switch {
		case err == nil:
			created = true
		case IsStatus(err, 409): // the previous pod is still terminating
			time.Sleep(time.Second)
		default:
			return nil, nil, translate(err)
		}
	}
	if !created {
		return nil, nil, fmt.Errorf("the previous measuring pod is still being removed")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = client.Do(cleanup, Request{Method: "DELETE", Path: pods.Path(SystemNamespace, name), Query: url.Values{"gracePeriodSeconds": {"0"}}, As: panelIdentity}, nil)
	}()
	var current map[string]any
	if err := waitFor(ctx, 150*time.Second, func() (bool, error) {
		if err := client.Do(ctx, Request{Path: pods.Path(SystemNamespace, name), As: panelIdentity}, &current); err != nil {
			return false, translate(err)
		}
		phase := str(current, "status", "phase")
		return phase == "Succeeded" || phase == "Failed", nil
	}, "the measuring pod did not finish in time (image pull or scheduling)"); err != nil {
		return nil, nil, err
	}
	stream, err := client.Stream(ctx, Request{Path: pods.Path(SystemNamespace, name) + "/log", Query: url.Values{"limitBytes": {"65536"}}, As: panelIdentity})
	if err != nil {
		return nil, nil, translate(err)
	}
	defer stream.Close()
	var output bytes.Buffer
	_, _ = io.Copy(&output, io.LimitReader(stream, 65536))
	if !strings.Contains(output.String(), "@@END") {
		return nil, nil, fmt.Errorf("measuring failed: %s", lastLines(output.String(), 3))
	}
	used := map[string]int64{}
	var disks []Disk
	for _, line := range strings.Split(output.String(), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		switch {
		case len(fields) == 3 && fields[0] == "@@USE":
			if value, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				used[fields[2]] = value
			}
		case len(fields) == 4 && fields[0] == "@@DISK":
			total, _ := strconv.ParseInt(fields[1], 10, 64)
			available, _ := strconv.ParseInt(fields[2], 10, 64)
			disks = append(disks, Disk{Path: fields[3], Total: total, Available: available})
		}
	}
	return used, disks, nil
}
