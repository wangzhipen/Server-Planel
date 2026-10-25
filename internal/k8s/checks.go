package k8s

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Check codes starting with BLOCK_ stop a change; the others are warnings
// shown next to the diff.

// businessChecks catches changes that the API server accepts but that will
// not work: single-node storage on several replicas, replica counts an HPA
// will undo, claims that do not exist.
func (s *Service) businessChecks(ctx context.Context, client *Client, cluster Cluster, objects []map[string]any, currents []map[string]any) []Finding {
	var out []Finding
	submitted := map[string]map[string]any{}
	for _, object := range objects {
		if str(object, "kind") == "PersistentVolumeClaim" {
			submitted[str(object, "metadata", "namespace")+"/"+str(object, "metadata", "name")] = object
		}
	}
	nodes := -1
	countNodes := func() int {
		if nodes < 0 {
			resource, _ := LookupResource("nodes")
			var l list
			if client.Do(ctx, Request{Path: resource.Path("", "")}, &l) == nil {
				nodes = len(l.Items)
			} else {
				nodes = 1
			}
		}
		return nodes
	}
	for index, object := range objects {
		kind := str(object, "kind")
		namespace, name := str(object, "metadata", "namespace"), str(object, "metadata", "name")
		finding := func(code, zh, en string) Finding {
			return Finding{Index: index, Kind: kind, Namespace: namespace, Name: name, Code: code, Zh: zh, En: en}
		}
		switch kind {
		case "Deployment", "ReplicaSet":
			replicas := intOf(dig(object, "spec", "replicas"), 1)
			for _, claim := range claimNames(object) {
				pvc := submitted[namespace+"/"+claim]
				if pvc == nil {
					pvc = s.readClaim(ctx, client, namespace, claim)
				}
				if pvc == nil {
					out = append(out, finding("WARN_MISSING_CLAIM", fmt.Sprintf("存储申请 %s 不存在，Pod 会一直等待", claim), fmt.Sprintf("volume claim %s does not exist; pods will wait", claim)))
					continue
				}
				if !singleNode(pvc) {
					continue
				}
				if replicas > 1 {
					if countNodes() > 1 {
						out = append(out, finding("BLOCK_RWO_REPLICAS", fmt.Sprintf("存储 %s 只能挂在一个节点上，多节点集群里 %d 个副本无法同时运行；请改用有状态负载（每个副本一块存储）或支持多节点挂载的存储", claim, replicas), fmt.Sprintf("claim %s mounts on one node only; %d replicas cannot run on several nodes. Use a StatefulSet or shared storage", claim, replicas)))
					} else {
						out = append(out, finding("WARN_RWO_SINGLE_NODE", fmt.Sprintf("存储 %s 只能挂在一个节点上：所有副本必须在同一节点", claim), fmt.Sprintf("claim %s mounts on one node only: all replicas must stay on this node", claim)))
					}
				}
				if kind == "Deployment" && str(object, "spec", "strategy", "type") != "Recreate" {
					out = append(out, finding("WARN_ROLLING_RWO", "挂了单节点存储的负载建议用「先停旧的再起新的」更新方式，否则滚动更新时新 Pod 可能挂不上存储而卡住", "use the Recreate strategy with single-node storage, or a rolling update may hang"))
				}
			}
		case "StatefulSet":
			if current := currents[index]; current != nil {
				before, after := intOf(dig(current, "spec", "replicas"), 1), intOf(dig(object, "spec", "replicas"), 1)
				if after < before {
					out = append(out, finding("WARN_STS_SCALE_DOWN", fmt.Sprintf("缩容后，序号 %d 到 %d 的副本留下的存储申请不会自动删除，可以在存储页清理", after, before-1), fmt.Sprintf("claims of replicas %d to %d stay after scaling down; clean them up on the storage page", after, before-1)))
				}
			}
		}
		switch kind {
		case "Deployment", "StatefulSet", "ReplicaSet":
			if current := currents[index]; current != nil && dig(object, "spec", "replicas") != nil && intOf(dig(object, "spec", "replicas"), 1) != intOf(dig(current, "spec", "replicas"), 1) {
				if hpa := s.autoscalerFor(ctx, client, namespace, kind, name); hpa != "" {
					out = append(out, finding("WARN_HPA", fmt.Sprintf("副本数由自动伸缩 %s 控制，手动修改会被改回；请改它的上下限", hpa), fmt.Sprintf("replicas are controlled by autoscaler %s and will be reverted; change its range instead", hpa)))
				}
				// The API server accepts the new count; a project quota then
				// stops the extra pods without a word in the workload's list.
				if more := intOf(dig(object, "spec", "replicas"), 1) - intOf(dig(current, "spec", "replicas"), 1); more > 0 {
					if quota, used, hard := podQuota(ctx, client, namespace); quota != "" && used+more > hard {
						out = append(out, finding("WARN_QUOTA_PODS", fmt.Sprintf("项目配额 %s 只允许 %d 个 Pod，已用 %d 个：多出的副本会创建不出来（可以先在项目设置里调高 Pod 上限）", quota, hard, used), fmt.Sprintf("project quota %s allows %d pods and %d are used: the extra replicas will not be created (raise the pod limit in the project settings first)", quota, hard, used)))
					}
				}
			}
		}
	}
	out = append(out, s.taskChecks(ctx, cluster, objects)...)
	return append(out, s.capacityChecks(ctx, client, objects, currents)...)
}

// podQuota is the namespace's tightest pod quota: its name, pods used, limit.
func podQuota(ctx context.Context, client *Client, namespace string) (string, int, int) {
	var quotas list
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/resourcequotas"}, &quotas) != nil {
		return "", 0, 0
	}
	name, used, hard := "", 0, 0
	for _, quota := range quotas.Items {
		limit, err := strconv.Atoi(fmt.Sprint(dig(quota, "status", "hard", "pods")))
		if err != nil {
			continue
		}
		inUse, _ := strconv.Atoi(fmt.Sprint(dig(quota, "status", "used", "pods")))
		if name == "" || limit-inUse < hard-used {
			name, used, hard = str(quota, "metadata", "name"), inUse, limit
		}
	}
	return name, used, hard
}

func (s *Service) readClaim(ctx context.Context, client *Client, namespace, name string) map[string]any {
	resource, _ := LookupResource("persistentvolumeclaims")
	var claim map[string]any
	if client.Do(ctx, Request{Path: resource.Path(namespace, name)}, &claim) != nil {
		return nil
	}
	return claim
}

func (s *Service) autoscalerFor(ctx context.Context, client *Client, namespace, kind, name string) string {
	resource, _ := LookupResource("horizontalpodautoscalers")
	var l list
	if client.Do(ctx, Request{Path: resource.Path(namespace, ""), Query: url.Values{"limit": {"200"}}}, &l) != nil {
		return ""
	}
	for _, item := range l.Items {
		if str(item, "spec", "scaleTargetRef", "kind") == kind && str(item, "spec", "scaleTargetRef", "name") == name {
			return str(item, "metadata", "name")
		}
	}
	return ""
}

// claimNames lists the PVCs a workload's pod template mounts.
func claimNames(object map[string]any) []string {
	var names []string
	for _, spec := range podSpecs(object) {
		volumes, _ := spec["volumes"].([]any)
		for _, item := range volumes {
			volume, _ := item.(map[string]any)
			if claim := str(volume, "persistentVolumeClaim", "claimName"); claim != "" {
				names = append(names, claim)
			}
		}
	}
	return names
}

// singleNode reports a claim that can be mounted by one node at a time.
func singleNode(claim map[string]any) bool {
	modes, _ := dig(claim, "spec", "accessModes").([]any)
	if len(modes) == 0 {
		return true
	}
	for _, mode := range modes {
		if mode == "ReadWriteMany" || mode == "ReadOnlyMany" {
			return false
		}
	}
	return true
}

func intOf(value any, fallback int) int {
	switch number := value.(type) {
	case float64:
		return int(number)
	case int:
		return number
	case int64:
		return int(number)
	}
	return fallback
}

// unlocks hold temporary write access to system namespaces.
type unlocks struct {
	mu    sync.Mutex
	until map[string]map[string]time.Time
}

var namespaceUnlocks = &unlocks{until: map[string]map[string]time.Time{}}

func (s *Service) unlocked(clusterID string) map[string]time.Time {
	namespaceUnlocks.mu.Lock()
	defer namespaceUnlocks.mu.Unlock()
	out := map[string]time.Time{}
	for namespace, until := range namespaceUnlocks.until[clusterID] {
		out[namespace] = until
	}
	return out
}

// UnlockNamespace lets administrators change a system namespace for a
// limited time (at most an hour); it is locked again automatically.
func (s *Service) UnlockNamespace(ctx context.Context, user hosts.User, clusterID, namespace string, duration time.Duration) (time.Time, error) {
	if user.Role != RoleAdmin {
		return time.Time{}, ErrDenied
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return time.Time{}, err
	}
	if !SystemNamespaces[namespace] {
		return time.Time{}, fmt.Errorf("%w: %s is not a system namespace", ErrInvalid, namespace)
	}
	if duration <= 0 || duration > time.Hour {
		duration = 15 * time.Minute
	}
	until := s.now().Add(duration)
	namespaceUnlocks.mu.Lock()
	if namespaceUnlocks.until[clusterID] == nil {
		namespaceUnlocks.until[clusterID] = map[string]time.Time{}
	}
	namespaceUnlocks.until[clusterID][namespace] = until
	namespaceUnlocks.mu.Unlock()
	s.audit(ctx, user, "k8s.namespace.unlock", cluster, "success", fmt.Sprintf("%s until %s", namespace, until.Format(time.RFC3339)))
	return until, nil
}
