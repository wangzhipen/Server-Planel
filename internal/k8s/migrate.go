package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// MigrateParams moves one volume of a workload to new storage.
type MigrateParams struct {
	Kind        string `json:"kind"` // Deployment | StatefulSet
	Namespace   string `json:"namespace"`
	Workload    string `json:"workload"`
	Volume      string `json:"volume"` // volume (Deployment) or claim template (StatefulSet) name
	TargetClass string `json:"targetClass"`
	TargetSize  string `json:"targetSize"`
	Checksum    bool   `json:"checksum"`
	// CopyData false switches to an empty claim without copying.
	CopyData bool `json:"copyData"`
	// TargetNode places the new storage (and the workload) on that node;
	// node-local data then travels over the network.
	TargetNode string `json:"targetNode,omitempty"`
	// StartAt schedules the start (the workload keeps running until then).
	StartAt time.Time `json:"startAt,omitempty"`
}

func (p MigrateParams) startAt() time.Time { return p.StartAt }

// helperImage is busybox from a Docker Hub mirror reachable in China, for
// every pod the panel starts itself (copies, backups, debugging).
const helperImage = "docker.m.daocloud.io/library/busybox:1.36"

// helperContainer is a panel helper with small resource bounds (a project
// quota rejects pods without them unless defaults apply) and no privilege
// escalation. It runs as root to read files of any owner.
func helperContainer(name string, command []any) map[string]any {
	return map[string]any{
		"name": name, "image": helperImage, "command": command,
		"resources": map[string]any{
			"requests": map[string]any{"cpu": "50m", "memory": "32Mi"},
			"limits":   map[string]any{"cpu": "1", "memory": "256Mi"},
		},
		"securityContext": map[string]any{"allowPrivilegeEscalation": false, "seccompProfile": map[string]any{"type": "RuntimeDefault"}},
	}
}

func init() {
	runners["migrate"] = func(raw json.RawMessage) (taskRunner, error) {
		var params MigrateParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &storageMove{params: params}, nil
	}
}

type storageMove struct{ params MigrateParams }

func (m *storageMove) steps() []string {
	if m.params.Kind == "StatefulSet" {
		return []string{"检查并记录当前状态", "为每个副本新建目标存储申请", "停止负载（副本数调为 0）", "复制并校验每个副本的数据", "以保留 Pod 的方式删除旧有状态负载，并用新存储模板重建", "恢复副本数并做健康检查", "完成（旧存储申请保留，确认后可删除）"}
	}
	return []string{"检查并记录当前状态", "新建目标存储申请", "停止负载（副本数调为 0）", "复制并校验数据", "把负载切换到新存储", "恢复副本数并做健康检查", "完成（旧存储申请保留，确认后可删除）"}
}

func (m *storageMove) pointOfNoReturn() int { return 4 }

// StartMigration validates the request and starts the task.
func (s *Service) StartMigration(ctx context.Context, user hosts.User, clusterID string, params MigrateParams) (Task, error) {
	if user.Role == RoleReadOnly {
		return Task{}, ErrDenied
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	if (params.Kind != "Deployment" && params.Kind != "StatefulSet") || !segment.MatchString(params.Namespace) || !segment.MatchString(params.Workload) || !segment.MatchString(params.Volume) || quantityBytes(params.TargetSize) <= 0 {
		return Task{}, ErrInvalid
	}
	if params.TargetClass != "" && !segment.MatchString(params.TargetClass) || params.TargetNode != "" && !nodeName.MatchString(params.TargetNode) {
		return Task{}, ErrInvalid
	}
	// The same checks the dialog showed: anything blocking stops it here.
	check, err := s.CheckMigration(ctx, user, clusterID, params)
	if err != nil {
		return Task{}, err
	}
	if check.Blocked {
		for _, finding := range check.Findings {
			if strings.HasPrefix(finding.Code, "BLOCK_") {
				return Task{}, fmt.Errorf("%w: %s", ErrInvalid, finding.En)
			}
		}
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Task{}, err
	}
	// The same policy as any change to this workload.
	object := map[string]any{"apiVersion": "apps/v1", "kind": params.Kind, "metadata": map[string]any{"name": params.Workload, "namespace": params.Namespace}}
	if decision := Evaluate(s.PolicyFor(ctx, user, cluster, client), []map[string]any{object}); !decision.Allowed {
		return Task{}, fmt.Errorf("%w: %s", ErrDenied, decision.Denials[0].En)
	}
	title := fmt.Sprintf("迁移存储 %s/%s %s", params.Namespace, params.Workload, params.Volume)
	if params.TargetNode != "" {
		title += " → " + params.TargetNode
	}
	return s.startTask(ctx, user, cluster, "migrate", title, params, true, objectLock(params.Namespace, params.Kind, params.Workload))
}

func (m *storageMove) workloadPath() string {
	resource, _ := ResourceForKind("apps/v1", m.params.Kind)
	return resource.Path(m.params.Namespace, m.params.Workload)
}

func (m *storageMove) run(ctx context.Context, t *taskContext, step int) error {
	p := m.params
	switch step {
	case 0:
		var workload map[string]any
		if err := t.client.Do(ctx, Request{Path: m.workloadPath(), As: t.as}, &workload); err != nil {
			return translate(err)
		}
		if ManagedBy(workload) != "" {
			return fmt.Errorf("负载由 %s 管理，请在那边修改存储", ManagedBy(workload))
		}
		t.task.Data["replicas"] = strconv.Itoa(intOf(dig(workload, "spec", "replicas"), 1))
		suffix := t.task.ID[:5]
		if p.Kind == "Deployment" {
			claim := ""
			for _, entry := range anyList(dig(workload, "spec", "template", "spec", "volumes")) {
				volume := entry.(map[string]any)
				if str(volume, "name") == p.Volume {
					claim = str(volume, "persistentVolumeClaim", "claimName")
				}
			}
			if claim == "" {
				return fmt.Errorf("负载里没有使用存储申请的卷 %s", p.Volume)
			}
			t.task.Data["source"] = claim
			t.task.Data["target"] = trimName(claim, 50) + "-m" + suffix
			var source map[string]any
			if err := t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + p.Namespace + "/persistentvolumeclaims/" + claim, As: t.as}, &source); err != nil {
				return translate(err)
			}
			t.task.Data["accessModes"] = joinModes(dig(source, "spec", "accessModes"))
		} else {
			found := false
			for _, entry := range anyList(dig(workload, "spec", "volumeClaimTemplates")) {
				if template := entry.(map[string]any); str(template, "metadata", "name") == p.Volume {
					found = true
					t.task.Data["accessModes"] = joinModes(dig(template, "spec", "accessModes"))
				}
			}
			if !found {
				return fmt.Errorf("有状态负载里没有存储模板 %s", p.Volume)
			}
			t.task.Data["template"] = trimName(p.Volume, 40) + "-m" + suffix
			saved, _ := json.Marshal(cleanForRecreate(workload))
			t.task.Data["object"] = string(saved)
		}
		t.logf("当前副本数 %s", t.task.Data["replicas"])
	case 1:
		for _, pair := range m.claimPairs(t) {
			claim := map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": map[string]any{"name": pair[1], "namespace": p.Namespace, "labels": map[string]any{"server-panel.io/migration": t.task.ID[:8]}},
				"spec": map[string]any{"accessModes": m.accessModes(t), "resources": map[string]any{"requests": map[string]any{"storage": p.TargetSize}}}}
			if p.TargetClass != "" {
				claim["spec"].(map[string]any)["storageClassName"] = p.TargetClass
			}
			if _, err := applyObject(ctx, t.client, t.as, claim, false, true); err != nil {
				return translate(err)
			}
			t.logf("目标存储申请 %s（%s）", pair[1], p.TargetSize)
		}
	case 2:
		return m.scale(ctx, t, 0)
	case 3:
		if !p.CopyData {
			t.logf("按选择不复制数据，新存储为空")
			return nil
		}
		for _, pair := range m.claimPairs(t) {
			if err := m.copy(ctx, t, pair[0], pair[1]); err != nil {
				return err
			}
		}
	case 4:
		if p.Kind == "Deployment" {
			patch := map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": p.Workload, "namespace": p.Namespace},
				"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"volumes": []any{map[string]any{"name": p.Volume, "persistentVolumeClaim": map[string]any{"claimName": t.task.Data["target"]}}}}}}}
			if _, err := applyObject(ctx, t.client, t.as, patch, false, true); err != nil {
				return translate(err)
			}
			t.logf("负载已改用 %s", t.task.Data["target"])
			return nil
		}
		return m.recreateStatefulSet(ctx, t)
	case 5:
		replicas, _ := strconv.Atoi(t.task.Data["replicas"])
		if err := m.scale(ctx, t, replicas); err != nil {
			return err
		}
		return m.waitReady(ctx, t, replicas)
	case 6:
		pairs := m.claimPairs(t)
		var old []string
		for _, pair := range pairs {
			old = append(old, pair[0])
		}
		t.logf("旧存储申请保留：%s。确认新数据无误后，可以在存储页删除。", strings.Join(old, ", "))
	}
	return nil
}

// accessModes keeps the source's access modes on the new claim (a shared
// volume stays shared); ReadWriteOnce when unknown.
func (m *storageMove) accessModes(t *taskContext) []any {
	var out []any
	for _, mode := range strings.Split(t.task.Data["accessModes"], ",") {
		if mode != "" {
			out = append(out, mode)
		}
	}
	if len(out) == 0 {
		out = []any{"ReadWriteOnce"}
	}
	return out
}

func joinModes(value any) string {
	var modes []string
	for _, mode := range anyList(value) {
		modes = append(modes, fmt.Sprint(mode))
	}
	return strings.Join(modes, ",")
}

// claimPairs lists (source, target) claims.
func (m *storageMove) claimPairs(t *taskContext) [][2]string {
	if m.params.Kind == "Deployment" {
		return [][2]string{{t.task.Data["source"], t.task.Data["target"]}}
	}
	replicas, _ := strconv.Atoi(t.task.Data["replicas"])
	var out [][2]string
	for index := 0; index < replicas; index++ {
		out = append(out, [2]string{fmt.Sprintf("%s-%s-%d", m.params.Volume, m.params.Workload, index), fmt.Sprintf("%s-%s-%d", t.task.Data["template"], m.params.Workload, index)})
	}
	return out
}

func (m *storageMove) scale(ctx context.Context, t *taskContext, replicas int) error {
	patch := map[string]any{"apiVersion": "apps/v1", "kind": m.params.Kind, "metadata": map[string]any{"name": m.params.Workload, "namespace": m.params.Namespace}, "spec": map[string]any{"replicas": replicas}}
	if _, err := applyObject(ctx, t.client, t.as, patch, false, true); err != nil {
		return translate(err)
	}
	t.logf("副本数设为 %d", replicas)
	if replicas > 0 {
		return nil
	}
	// Wait until no pod of the workload is left, so the volume is free.
	return waitFor(ctx, 5*time.Minute, func() (bool, error) {
		var workload map[string]any
		if err := t.client.Do(ctx, Request{Path: m.workloadPath(), As: t.as}, &workload); err != nil {
			return false, translate(err)
		}
		return intOf(dig(workload, "status", "replicas"), 0) == 0, nil
	}, "旧的 Pod 没有在 5 分钟内停止")
}

func (m *storageMove) waitReady(ctx context.Context, t *taskContext, replicas int) error {
	err := waitFor(ctx, 10*time.Minute, func() (bool, error) {
		var workload map[string]any
		if err := t.client.Do(ctx, Request{Path: m.workloadPath(), As: t.as}, &workload); err != nil {
			return false, translate(err)
		}
		return intOf(dig(workload, "status", "readyReplicas"), 0) >= replicas, nil
	}, "负载没有在 10 分钟内全部就绪，请查看负载的诊断信息")
	if err == nil {
		t.logf("%d 个副本已就绪", replicas)
	}
	return err
}

// copy runs a Job that mounts both claims, copies and verifies.
func (m *storageMove) copy(ctx context.Context, t *taskContext, source, target string) error {
	if m.params.TargetNode != "" {
		if node := claimNode(ctx, t.client, t.as, m.params.Namespace, source); node != "" && node != m.params.TargetNode {
			return m.networkCopy(ctx, t, source, target, node)
		}
	}
	name := trimName("sp-copy-"+target, 60)
	verify := `S=$(find /src -type f | wc -l); D=$(find /dst -type f | wc -l); SB=$(du -sb /src | cut -f1); DB=$(du -sb /dst | cut -f1); echo "@@COUNT $S $D $SB $DB"; [ "$S" = "$D" ] || { echo "@@FAIL count"; exit 3; }`
	if m.params.Checksum {
		verify += `; (cd /src && find . -type f -exec md5sum {} + | sort) > /tmp/a; (cd /dst && find . -type f -exec md5sum {} + | sort) > /tmp/b; cmp -s /tmp/a /tmp/b || { echo "@@FAIL checksum"; exit 4; }; echo "@@CHECKSUM ok"`
	}
	script := `set -e; cp -a /src/. /dst/; sync; ` + verify + `; echo "@@DONE"`
	job := map[string]any{"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": name, "namespace": m.params.Namespace, "labels": map[string]any{"server-panel.io/migration": t.task.ID[:8]}},
		"spec": map[string]any{"backoffLimit": 0, "ttlSecondsAfterFinished": 3600, "template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"server-panel.io/migration": t.task.ID[:8]}}, "spec": map[string]any{
			"restartPolicy": "Never", "nodeSelector": m.nodeSelector(),
			"containers": []any{withMounts(helperContainer("copy", []any{"sh", "-c", script}),
				map[string]any{"name": "src", "mountPath": "/src", "readOnly": true}, map[string]any{"name": "dst", "mountPath": "/dst"})},
			"volumes": []any{map[string]any{"name": "src", "persistentVolumeClaim": map[string]any{"claimName": source, "readOnly": true}}, map[string]any{"name": "dst", "persistentVolumeClaim": map[string]any{"claimName": target}}},
		}}}}
	jobs, _ := LookupResource("jobs")
	var existing map[string]any
	if t.client.Do(ctx, Request{Path: jobs.Path(m.params.Namespace, name), As: t.as}, &existing) == nil && intOf(dig(existing, "status", "failed"), 0) > 0 {
		// A failed attempt from before a restart: start over.
		_ = t.client.Do(ctx, Request{Method: "DELETE", Path: jobs.Path(m.params.Namespace, name), Query: url.Values{"propagationPolicy": {"Background"}}, As: t.as}, nil)
		time.Sleep(3 * time.Second)
	}
	if _, err := applyObject(ctx, t.client, t.as, job, false, true); err != nil {
		return translate(err)
	}
	t.logf("复制 %s → %s", source, target)
	var finished map[string]any
	err := waitFor(ctx, 4*time.Hour, func() (bool, error) {
		if err := t.client.Do(ctx, Request{Path: jobs.Path(m.params.Namespace, name), As: t.as}, &finished); err != nil {
			return false, translate(err)
		}
		return intOf(dig(finished, "status", "succeeded"), 0) > 0 || intOf(dig(finished, "status", "failed"), 0) > 0, nil
	}, "复制超过 4 小时没有完成")
	if err != nil {
		return err
	}
	output := m.jobLog(ctx, t, name)
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "@@COUNT ") {
			fields := strings.Fields(line)
			if len(fields) == 5 {
				t.logf("校验：源 %s 个文件 %s 字节，目标 %s 个文件 %s 字节", fields[1], fields[3], fields[2], fields[4])
			}
		}
		if strings.HasPrefix(line, "@@CHECKSUM ok") {
			t.logf("逐文件校验和一致")
		}
	}
	if intOf(dig(finished, "status", "succeeded"), 0) == 0 || !strings.Contains(output, "@@DONE") {
		reason := "复制或校验失败"
		if strings.Contains(output, "@@FAIL count") {
			reason = "复制后的文件数量不一致"
		} else if strings.Contains(output, "@@FAIL checksum") {
			reason = "复制后的文件校验和不一致"
		}
		tail := output
		if len(tail) > 600 {
			tail = tail[len(tail)-600:]
		}
		return fmt.Errorf("%s：%s", reason, strings.TrimSpace(tail))
	}
	return nil
}

func (m *storageMove) jobLog(ctx context.Context, t *taskContext, job string) string {
	var pods list
	if t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + m.params.Namespace + "/pods", Query: url.Values{"labelSelector": {"job-name=" + job}}, As: t.as}, &pods) != nil || len(pods.Items) == 0 {
		return ""
	}
	podsResource, _ := LookupResource("pods")
	body, err := t.client.Stream(ctx, Request{Path: podsResource.Path(m.params.Namespace, str(pods.Items[len(pods.Items)-1], "metadata", "name")) + "/log", Query: url.Values{"limitBytes": {"65536"}}, As: t.as})
	if err != nil {
		return ""
	}
	defer body.Close()
	data, _ := io.ReadAll(io.LimitReader(body, 65536))
	return string(data)
}

// recreateStatefulSet deletes the StatefulSet but keeps its pods' claims
// (orphan) and recreates it with the new claim template, which adopts the
// target claims by name.
func (m *storageMove) recreateStatefulSet(ctx context.Context, t *taskContext) error {
	var saved map[string]any
	if err := json.Unmarshal([]byte(t.task.Data["object"]), &saved); err != nil {
		return err
	}
	newName := t.task.Data["template"]
	var templates []any
	for _, entry := range anyList(dig(saved, "spec", "volumeClaimTemplates")) {
		template := entry.(map[string]any)
		if str(template, "metadata", "name") == m.params.Volume {
			spec, _ := template["spec"].(map[string]any)
			spec = deepCopy(spec).(map[string]any)
			spec["resources"] = map[string]any{"requests": map[string]any{"storage": m.params.TargetSize}}
			if m.params.TargetClass != "" {
				spec["storageClassName"] = m.params.TargetClass
			}
			template = map[string]any{"metadata": map[string]any{"name": newName}, "spec": spec}
		}
		templates = append(templates, template)
	}
	saved["spec"].(map[string]any)["volumeClaimTemplates"] = templates
	saved["spec"].(map[string]any)["replicas"] = 0
	for _, key := range []string{"containers", "initContainers"} {
		for _, entry := range anyList(dig(saved, "spec", "template", "spec", key)) {
			for _, mount := range anyList(entry.(map[string]any)["volumeMounts"]) {
				if item := mount.(map[string]any); item["name"] == m.params.Volume {
					item["name"] = newName
				}
			}
		}
	}
	// Deleting may already have happened before a restart.
	var current map[string]any
	err := t.client.Do(ctx, Request{Path: m.workloadPath(), As: t.as}, &current)
	if err == nil && !hasTemplate(current, newName) {
		if err := t.client.Do(ctx, Request{Method: "DELETE", Path: m.workloadPath(), Query: url.Values{"propagationPolicy": {"Orphan"}}, As: t.as}, nil); err != nil && !IsStatus(err, 404) {
			return translate(err)
		}
		t.logf("旧的有状态负载已删除（Pod 和存储申请保留）")
		if err := waitFor(ctx, 2*time.Minute, func() (bool, error) {
			err := t.client.Do(ctx, Request{Path: m.workloadPath(), As: t.as}, nil)
			return IsStatus(err, 404), nil
		}, "旧的有状态负载没有删除干净"); err != nil {
			return err
		}
	}
	if _, err := applyObject(ctx, t.client, t.as, saved, false, true); err != nil {
		return translate(err)
	}
	t.logf("已用新存储模板 %s 重建", newName)
	return nil
}

// nodeSelector pins the copy (and with it a new node-local claim) to the
// target node, when one was chosen.
func (m *storageMove) nodeSelector() map[string]any {
	if m.params.TargetNode == "" {
		return nil
	}
	return map[string]any{hostnameLabel: m.params.TargetNode}
}

func withMounts(container map[string]any, mounts ...any) map[string]any {
	container["volumeMounts"] = mounts
	return container
}

func hasTemplate(object map[string]any, name string) bool {
	for _, entry := range anyList(dig(object, "spec", "volumeClaimTemplates")) {
		if str(entry.(map[string]any), "metadata", "name") == name {
			return true
		}
	}
	return false
}

func (m *storageMove) rollback(ctx context.Context, t *taskContext) error {
	jobs, _ := LookupResource("jobs")
	claims, _ := LookupResource("persistentvolumeclaims")
	for _, pair := range m.claimPairs(t) {
		if pair[1] == "" || strings.HasPrefix(pair[1], "-") || strings.HasPrefix(pair[1], "-m") {
			continue
		}
		_ = t.client.Do(ctx, Request{Method: "DELETE", Path: jobs.Path(m.params.Namespace, trimName("sp-copy-"+pair[1], 60)), Query: url.Values{"propagationPolicy": {"Background"}}, As: t.as}, nil)
		if err := t.client.Do(ctx, Request{Method: "DELETE", Path: claims.Path(m.params.Namespace, pair[1]), As: t.as}, nil); err != nil && !IsStatus(err, 404) {
			return translate(err)
		}
	}
	if replicas, err := strconv.Atoi(t.task.Data["replicas"]); err == nil {
		return m.scale(ctx, t, replicas)
	}
	return nil
}

// cleanForRecreate strips server-set fields so the object can be created.
func cleanForRecreate(object map[string]any) map[string]any {
	out := deepCopy(object).(map[string]any)
	delete(out, "status")
	if metadata, ok := out["metadata"].(map[string]any); ok {
		for _, key := range []string{"uid", "resourceVersion", "generation", "creationTimestamp", "managedFields", "selfLink"} {
			delete(metadata, key)
		}
		if annotations, ok := metadata["annotations"].(map[string]any); ok {
			delete(annotations, "kubectl.kubernetes.io/last-applied-configuration")
		}
	}
	out["kind"], out["apiVersion"] = "StatefulSet", "apps/v1"
	return out
}

func trimName(name string, limit int) string {
	if len(name) > limit {
		return strings.TrimRight(name[:limit], "-.")
	}
	return name
}

// waitForPoll is how often waitFor looks again (shorter in tests).
var waitForPoll = 3 * time.Second

func waitFor(ctx context.Context, timeout time.Duration, done func() (bool, error), message string) error {
	deadline := time.Now().Add(timeout)
	for {
		ok, err := done()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s", message)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(waitForPoll):
		}
	}
}

// Expand grows a claim in place when its storage class allows it.
func (s *Service) Expand(ctx context.Context, user hosts.User, clusterID, namespace, name, size string, preview bool, input ApplyInput) (ActionResult, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return ActionResult{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return ActionResult{}, err
	}
	claim := s.readClaim(ctx, client, namespace, name)
	if claim == nil {
		return ActionResult{}, ErrNotFound
	}
	current := quantityBytes(str(claim, "status", "capacity", "storage"))
	if current == 0 {
		current = quantityBytes(str(claim, "spec", "resources", "requests", "storage"))
	}
	if quantityBytes(size) <= current {
		return ActionResult{}, fmt.Errorf("%w: 新容量必须大于当前容量（存储只能扩大不能缩小）", ErrInvalid)
	}
	class := str(claim, "spec", "storageClassName")
	var storageClass map[string]any
	if class == "" || client.Do(ctx, Request{Path: "/apis/storage.k8s.io/v1/storageclasses/" + class}, &storageClass) != nil {
		return ActionResult{}, fmt.Errorf("%w: 无法确认存储类型 %q 是否支持扩容", ErrInvalid, class)
	}
	if expandable, _ := storageClass["allowVolumeExpansion"].(bool); !expandable {
		return ActionResult{}, fmt.Errorf("%w: 存储类型 %s（%s）不支持在线扩容，请使用「迁移到更大的存储」", ErrInvalid, class, str(storageClass, "provisioner"))
	}
	patch := []map[string]any{{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": map[string]any{"name": name, "namespace": namespace}, "spec": map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": size}}}}}
	if preview {
		plan, err := s.Plan(ctx, user, clusterID, patch)
		return ActionResult{Plan: &plan}, err
	}
	input.Objects, input.Action = patch, "k8s.claim.expand"
	results, err := s.Apply(ctx, user, clusterID, input)
	return ActionResult{Results: results}, err
}
