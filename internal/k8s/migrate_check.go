package k8s

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// MigrationCheck is what the migration dialog shows before starting: how
// much data moves, how long the workload is down, and what would stop it.
type MigrationCheck struct {
	Claims []MigrationClaim `json:"claims"`
	// SourceBytes is the measured data (zero when unknown).
	SourceBytes int64 `json:"sourceBytes"`
	Measured    bool  `json:"measured"`
	// CopySeconds and DowntimeSeconds are estimates (local disk ~50 MB/s,
	// network copy ~20 MB/s, checksums read everything twice).
	CopySeconds     int64     `json:"copySeconds"`
	DowntimeSeconds int64     `json:"downtimeSeconds"`
	Network         bool      `json:"network"`
	TargetClass     string    `json:"targetClass"`
	Nodes           []string  `json:"nodes"` // ready, schedulable nodes
	Findings        []Finding `json:"findings"`
	Blocked         bool      `json:"blocked"`
}

// MigrationClaim is one source claim.
type MigrationClaim struct {
	Name      string `json:"name"`
	Requested string `json:"requested"`
	UsedBytes int64  `json:"usedBytes"`
	Node      string `json:"node,omitempty"` // node-local volumes
}

const (
	localCopyRate   = 50 << 20
	networkCopyRate = 20 << 20
	hostnameLabel   = "kubernetes.io/hostname"
)

var nodeName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)

func nodeReady(node map[string]any) bool {
	for _, entry := range anyList(dig(node, "status", "conditions")) {
		if condition := entry.(map[string]any); str(condition, "type") == "Ready" {
			return str(condition, "status") == "True"
		}
	}
	return false
}

// CheckMigration inspects a migration without changing anything.
func (s *Service) CheckMigration(ctx context.Context, user hosts.User, clusterID string, params MigrateParams) (MigrationCheck, error) {
	out := MigrationCheck{Claims: []MigrationClaim{}, Nodes: []string{}, Findings: []Finding{}}
	if (params.Kind != "Deployment" && params.Kind != "StatefulSet") || !segment.MatchString(params.Namespace) || !segment.MatchString(params.Workload) || !segment.MatchString(params.Volume) {
		return out, ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return out, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return out, err
	}
	as := s.Identity(ctx, user)
	add := func(code, zh, en string) {
		out.Findings = append(out.Findings, Finding{Kind: params.Kind, Namespace: params.Namespace, Name: params.Workload, Code: code, Zh: zh, En: en})
		if strings.HasPrefix(code, "BLOCK_") {
			out.Blocked = true
		}
	}
	resource, _ := ResourceForKind("apps/v1", params.Kind)
	var workload map[string]any
	if err := client.Do(ctx, Request{Path: resource.Path(params.Namespace, params.Workload), As: as}, &workload); err != nil {
		return out, translate(err)
	}
	replicas := intOf(dig(workload, "spec", "replicas"), 1)
	var claims []string
	if params.Kind == "Deployment" {
		for _, entry := range anyList(dig(workload, "spec", "template", "spec", "volumes")) {
			if volume := entry.(map[string]any); str(volume, "name") == params.Volume {
				claims = append(claims, str(volume, "persistentVolumeClaim", "claimName"))
			}
		}
	} else {
		for index := 0; index < replicas; index++ {
			claims = append(claims, fmt.Sprintf("%s-%s-%d", params.Volume, params.Workload, index))
		}
	}
	if len(claims) == 0 || claims[0] == "" {
		return out, fmt.Errorf("%w: the workload has no claim volume %s", ErrInvalid, params.Volume)
	}
	storage, _ := s.Storage(ctx, user, clusterID, false, false)
	volumes := map[string]Volume{}
	for _, volume := range storage.Volumes {
		volumes[volume.Name] = volume
	}
	known := true
	for _, name := range claims {
		claim := MigrationClaim{Name: name}
		for _, item := range storage.Claims {
			if item.Namespace == params.Namespace && item.Name == name {
				claim.Requested, claim.UsedBytes = nonEmpty(item.Capacity, item.Requested), item.UsedBytes
				claim.Node = volumes[item.Volume].Node
				if item.UsageSource == "none" || item.UsageSource == "" {
					known = false
				}
			}
		}
		out.SourceBytes += claim.UsedBytes
		out.Claims = append(out.Claims, claim)
		if size := quantityBytes(params.TargetSize); size > 0 && claim.UsedBytes > size {
			add("BLOCK_TARGET_TOO_SMALL", fmt.Sprintf("%s 已用 %s，新容量 %s 放不下", name, formatBytes(claim.UsedBytes), params.TargetSize),
				fmt.Sprintf("%s holds %s; the new size %s is too small", name, formatBytes(claim.UsedBytes), params.TargetSize))
		}
		if params.TargetNode != "" && claim.Node != "" && claim.Node != params.TargetNode {
			out.Network = true
		}
	}
	out.Measured = known
	if !known && params.CopyData {
		add("WARN_USAGE_UNKNOWN", "部分存储没有用量数据，停机时间无法估算（可在存储页统计用量）", "Usage of some volumes is unknown, so the downtime cannot be estimated (measure it on the storage page)")
	}
	if quantityBytes(params.TargetSize) <= 0 {
		add("BLOCK_TARGET_SIZE", "新容量格式不对（例如 20Gi）", "The new size is not a valid quantity (such as 20Gi)")
	}

	// Target class.
	classes, _ := LookupResource("storageclasses")
	var classList list
	_ = client.Do(ctx, Request{Path: classes.Path("", ""), As: as}, &classList)
	var target map[string]any
	for _, item := range classList.Items {
		name := str(item, "metadata", "name")
		if params.TargetClass == name || params.TargetClass == "" && str(item, "metadata", "annotations", "storageclass.kubernetes.io/is-default-class") == "true" {
			target = item
		}
	}
	if target == nil {
		add("BLOCK_NO_CLASS", "目标存储类型不存在（集群也没有默认存储类型）", "The target storage class does not exist (and the cluster has no default)")
	} else {
		out.TargetClass = str(target, "metadata", "name")
		local := strings.Contains(str(target, "provisioner"), "local-path") || str(target, "provisioner") == "kubernetes.io/no-provisioner"
		if local && params.Kind == "Deployment" && replicas > 1 {
			add("WARN_LOCAL_SHARED", "目标是节点本地存储，多副本只能都运行在同一个节点上", "The target is node-local storage: every replica has to run on that one node")
		}
		if str(target, "volumeBindingMode") == "Immediate" && params.TargetNode != "" && local {
			add("WARN_IMMEDIATE_BINDING", "目标存储类型立即绑定，可能分配到别的节点，指定的节点不一定生效", "The target class binds immediately and may pick another node than the one chosen")
		}
	}

	// Nodes: the target must be ready and schedulable, and the workload's
	// own placement rules must allow it.
	nodes, _ := LookupResource("nodes")
	var nodeList list
	_ = client.Do(ctx, Request{Path: nodes.Path("", ""), As: as}, &nodeList)
	ready := map[string]map[string]any{}
	podSpec, _ := dig(workload, "spec", "template", "spec").(map[string]any)
	for _, node := range nodeList.Items {
		if nodeReady(node) && schedulable(node, anyList(podSpec["tolerations"])) {
			name := str(node, "metadata", "name")
			ready[name] = node
			out.Nodes = append(out.Nodes, name)
		}
	}
	sort.Strings(out.Nodes)
	if params.TargetNode != "" {
		node, ok := ready[params.TargetNode]
		if !ok {
			add("BLOCK_TARGET_NODE", "目标节点不存在、没有就绪或已停止调度", "The target node does not exist, is not ready or is cordoned")
		} else if code, zh, en := placementProblem([]map[string]any{node}, podSpec); code != "" {
			add("BLOCK_AFFINITY", "负载的调度规则不允许运行在目标节点上："+zh, "The workload's placement rules exclude the target node: "+en)
		}
		for _, disk := range storage.Disks {
			if strings.HasPrefix(disk.Path, params.TargetNode+":") && out.SourceBytes > 0 && disk.Available < out.SourceBytes*11/10 {
				add("BLOCK_NODE_DISK", fmt.Sprintf("目标节点剩余 %s，放不下 %s 数据", formatBytes(disk.Available), formatBytes(out.SourceBytes)),
					fmt.Sprintf("The target node has %s free, not enough for %s", formatBytes(disk.Available), formatBytes(out.SourceBytes)))
			}
		}
		if out.Network {
			var policies list
			if client.Do(ctx, Request{Path: "/apis/networking.k8s.io/v1/namespaces/" + params.Namespace + "/networkpolicies", As: as}, &policies) == nil && len(policies.Items) > 0 {
				add("WARN_NETWORK_POLICY", "项目里有网络策略，跨节点复制的两个临时 Pod 之间需要能直连（端口 9000）", "The project has network policies; the two copy pods must reach each other on port 9000")
			}
		}
	}
	if !params.StartAt.IsZero() && params.StartAt.Before(s.now().Add(-time.Minute)) {
		add("BLOCK_START_PAST", "计划开始时间已经过去", "The scheduled start is in the past")
	}

	if params.CopyData && out.SourceBytes > 0 {
		rate := int64(localCopyRate)
		if out.Network {
			rate = networkCopyRate
		}
		out.CopySeconds = out.SourceBytes / rate
		if params.Checksum {
			out.CopySeconds *= 2
		}
	}
	// Stopping, switching and starting take about a minute per replica.
	out.DowntimeSeconds = out.CopySeconds + int64(60*max(1, replicas))
	return out, nil
}

func formatBytes(value int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	size := float64(value)
	unit := 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	if unit == 0 {
		return strconv.FormatInt(value, 10) + " B"
	}
	return strconv.FormatFloat(size, 'f', 1, 64) + " " + units[unit]
}

// claimNode is the node a bound claim's volume is pinned to, if any.
func claimNode(ctx context.Context, client *Client, as *Identity, namespace, claim string) string {
	var object map[string]any
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/persistentvolumeclaims/" + claim, As: as}, &object) != nil {
		return ""
	}
	var volume map[string]any
	if client.Do(ctx, Request{Path: "/api/v1/persistentvolumes/" + str(object, "spec", "volumeName")}, &volume) != nil {
		return ""
	}
	for _, term := range anyList(dig(volume, "spec", "nodeAffinity", "required", "nodeSelectorTerms")) {
		for _, entry := range anyList(term.(map[string]any)["matchExpressions"]) {
			expression := entry.(map[string]any)
			if values := anyList(expression["values"]); len(values) > 0 && strings.HasSuffix(str(expression, "key"), "hostname") {
				node, _ := values[0].(string)
				return node
			}
		}
	}
	return ""
}

// networkCopy moves a volume between nodes: a writer pod on the target
// node listens and unpacks, a reader pod on the source node packs and
// sends (busybox tar and nc), and both count what they saw.
func (m *storageMove) networkCopy(ctx context.Context, t *taskContext, source, target, sourceNode string) error {
	p := m.params
	label := map[string]any{"server-panel.io/migration": t.task.ID[:8]}
	summary := `C=$(find "$D" -type f | wc -l); B=$(du -sb "$D" | cut -f1)`
	if p.Checksum {
		summary += `; S=$(cd "$D" && find . -type f -exec md5sum {} + | sort | md5sum | cut -d' ' -f1)`
	} else {
		summary += `; S=-`
	}
	pod := func(name, node, script string, mount map[string]any, volume map[string]any) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": name, "namespace": p.Namespace, "labels": label},
			"spec": map[string]any{"restartPolicy": "Never", "nodeSelector": map[string]any{hostnameLabel: node}, "automountServiceAccountToken": false,
				"tolerations": []any{map[string]any{"operator": "Exists", "effect": "NoSchedule"}},
				"containers":  []any{withMounts(helperContainer("copy", []any{"sh", "-c", script}), mount)},
				"volumes":     []any{volume}}}
	}
	writerName, readerName := trimName("sp-recv-"+target, 60), trimName("sp-send-"+target, 60)
	pods, _ := LookupResource("pods")
	for _, name := range []string{writerName, readerName} {
		_ = t.client.Do(ctx, Request{Method: "DELETE", Path: pods.Path(p.Namespace, name), Query: url.Values{"gracePeriodSeconds": {"0"}}, As: t.as}, nil)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, name := range []string{writerName, readerName} {
			_ = t.client.Do(cleanup, Request{Method: "DELETE", Path: pods.Path(p.Namespace, name), As: t.as}, nil)
		}
	}()
	writer := pod(writerName, p.TargetNode, `set -e; nc -l -p 9000 | tar x -C /dst; sync; D=/dst; `+summary+`; echo "@@DST $C $B $S"`,
		map[string]any{"name": "dst", "mountPath": "/dst"}, map[string]any{"name": "dst", "persistentVolumeClaim": map[string]any{"claimName": target}})
	if err := createPod(ctx, t, writer); err != nil {
		return err
	}
	var running map[string]any
	if err := waitFor(ctx, 10*time.Minute, func() (bool, error) {
		if err := t.client.Do(ctx, Request{Path: pods.Path(p.Namespace, writerName), As: t.as}, &running); err != nil {
			return false, translate(err)
		}
		if phase := str(running, "status", "phase"); phase == "Failed" || phase == "Succeeded" {
			return false, fmt.Errorf("接收端 Pod 提前结束（%s）", phase)
		}
		return str(running, "status", "podIP") != "" && str(running, "status", "phase") == "Running", nil
	}, "接收端 Pod 没有在 10 分钟内启动（镜像下载或调度问题）"); err != nil {
		return err
	}
	address := str(running, "status", "podIP")
	t.logf("跨节点复制 %s（%s）→ %s（%s）", source, sourceNode, target, p.TargetNode)
	reader := pod(readerName, sourceNode, `set -e; D=/src; `+summary+`; echo "@@SRC $C $B $S"; tar c -C /src . | nc `+address+` 9000; echo "@@SENT"`,
		map[string]any{"name": "src", "mountPath": "/src", "readOnly": true}, map[string]any{"name": "src", "persistentVolumeClaim": map[string]any{"claimName": source, "readOnly": true}})
	if err := createPod(ctx, t, reader); err != nil {
		return err
	}
	var finished map[string]any
	if err := waitFor(ctx, 8*time.Hour, func() (bool, error) {
		if err := t.client.Do(ctx, Request{Path: pods.Path(p.Namespace, writerName), As: t.as}, &finished); err != nil {
			return false, translate(err)
		}
		phase := str(finished, "status", "phase")
		return phase == "Succeeded" || phase == "Failed", nil
	}, "跨节点复制超过 8 小时没有完成"); err != nil {
		return err
	}
	sent, received := podLog(ctx, t, p.Namespace, readerName), podLog(ctx, t, p.Namespace, writerName)
	src, dst := marker(sent, "@@SRC"), marker(received, "@@DST")
	if src == nil || dst == nil || str(finished, "status", "phase") != "Succeeded" {
		return fmt.Errorf("跨节点复制失败：%s %s", lastLines(sent, 2), lastLines(received, 2))
	}
	t.logf("校验：源 %s 个文件 %s 字节，目标 %s 个文件 %s 字节", src[0], src[1], dst[0], dst[1])
	if src[0] != dst[0] {
		return fmt.Errorf("复制后的文件数量不一致")
	}
	if p.Checksum {
		if src[2] != dst[2] {
			return fmt.Errorf("复制后的文件校验和不一致")
		}
		t.logf("逐文件校验和一致")
	}
	return nil
}

func createPod(ctx context.Context, t *taskContext, pod map[string]any) error {
	_, err := applyObject(ctx, t.client, t.as, pod, false, true)
	return translate(err)
}

func podLog(ctx context.Context, t *taskContext, namespace, name string) string {
	pods, _ := LookupResource("pods")
	body, err := t.client.Stream(ctx, Request{Path: pods.Path(namespace, name) + "/log", Query: url.Values{"limitBytes": {"65536"}}, As: t.as})
	if err != nil {
		return ""
	}
	defer body.Close()
	data, _ := io.ReadAll(io.LimitReader(body, 65536))
	return string(data)
}

// marker returns the fields after a "@@NAME" line.
func marker(output, name string) []string {
	for _, line := range strings.Split(output, "\n") {
		if fields := strings.Fields(line); len(fields) == 4 && fields[0] == name {
			return fields[1:]
		}
	}
	return nil
}
