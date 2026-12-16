package k8s

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// MonitorConfig is how a cluster is monitored.
type MonitorConfig struct {
	// Mode "deployed": the panel's stack in server-panel-system;
	// "external": a Prometheus that was already in the cluster.
	Mode      string                 `json:"mode"`
	Tier      string                 `json:"tier,omitempty"`
	Namespace string                 `json:"namespace"`
	Service   string                 `json:"service"`
	Port      int                    `json:"port"`
	Rules     map[string]RuleSetting `json:"rules,omitempty"`
	UpdatedAt time.Time              `json:"updatedAt"`
	// Events are the deployment's notes (mirror switches, warnings).
	Events []string `json:"events,omitempty"`
}

// RuleSetting overrides one alert rule.
type RuleSetting struct {
	Enabled   bool    `json:"enabled"`
	Threshold float64 `json:"threshold"`
}

func init() {
	schema = append(schema,
		`CREATE TABLE IF NOT EXISTS k8s_monitoring (cluster_id TEXT PRIMARY KEY, data TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS k8s_alerts (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, state TEXT NOT NULL, data TEXT NOT NULL, updated_at TEXT NOT NULL)`,
	)
}

func (s Store) monitorConfig(ctx context.Context, clusterID string) (MonitorConfig, error) {
	var data string
	err := s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_monitoring WHERE cluster_id=?`, clusterID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return MonitorConfig{}, nil
	}
	if err != nil {
		return MonitorConfig{}, err
	}
	var config MonitorConfig
	return config, json.Unmarshal([]byte(data), &config)
}

func (s Store) saveMonitorConfig(ctx context.Context, clusterID string, config MonitorConfig) error {
	if config.Mode == "" {
		_, err := s.DB.ExecContext(ctx, `DELETE FROM k8s_monitoring WHERE cluster_id=?`, clusterID)
		return err
	}
	if len(config.Events) > 30 {
		config.Events = config.Events[len(config.Events)-30:]
	}
	data, _ := json.Marshal(config)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_monitoring (cluster_id,data) VALUES (?,?) ON CONFLICT (cluster_id) DO UPDATE SET data=excluded.data`, clusterID, string(data))
	return err
}

// Check is one preflight item.
type Check struct {
	Code string `json:"code"`
	OK   bool   `json:"ok"`
	Warn bool   `json:"warn,omitempty"`
	Zh   string `json:"zh"`
	En   string `json:"en"`
}

// Preflight is what the cluster can take before the stack is deployed.
type Preflight struct {
	Tiers          []Tier  `json:"tiers"`
	Recommended    string  `json:"recommended,omitempty"`
	Checks         []Check `json:"checks"`
	Existing       string  `json:"existing,omitempty"` // namespace/service of a running Prometheus
	ExistingPort   int     `json:"existingPort,omitempty"`
	DefaultStorage string  `json:"defaultStorage,omitempty"`
	FreeMemoryMB   int     `json:"freeMemoryMb"`
	FreeDiskMB     int     `json:"freeDiskMb"` // -1 when unknown
	Allowed        bool    `json:"allowed"`
}

// MonitorPreflight estimates whether the stack fits.
func (s *Service) MonitorPreflight(ctx context.Context, user hosts.User, clusterID string) (Preflight, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Preflight{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Preflight{}, err
	}
	out := Preflight{Tiers: Tiers, FreeDiskMB: -1}
	var nodes, pods, classes, services list
	freeDisk := -1
	fetches := []func(){
		func() { _ = client.Do(ctx, Request{Path: "/api/v1/nodes"}, &nodes) },
		func() { _ = client.Do(ctx, Request{Path: "/api/v1/pods", Query: url.Values{"limit": {"2000"}}}, &pods) },
		func() { _ = client.Do(ctx, Request{Path: "/apis/storage.k8s.io/v1/storageclasses"}, &classes) },
		func() {
			_ = client.Do(ctx, Request{Path: "/api/v1/services", Query: url.Values{"limit": {"2000"}}}, &services)
		},
	}
	if cluster.Mode == "agent" {
		// Read alongside the lists; only used when there is a default
		// storage class, which is not known yet.
		fetches = append(fetches, func() { freeDisk = s.nodeDiskFreeMB(ctx, user, cluster) })
	}
	concurrently(fetches...)
	// Free memory: the best node's allocatable minus what its pods request.
	requested := map[string]int64{}
	for _, pod := range pods.Items {
		if phase := str(pod, "status", "phase"); phase == "Succeeded" || phase == "Failed" {
			continue
		}
		containers, _ := dig(pod, "spec", "containers").([]any)
		for _, entry := range containers {
			container, _ := entry.(map[string]any)
			requested[str(pod, "spec", "nodeName")] += quantityBytes(str(container, "resources", "requests", "memory"))
		}
	}
	for _, node := range nodes.Items {
		free := quantityBytes(str(node, "status", "allocatable", "memory")) - requested[str(node, "metadata", "name")]
		if mb := int(free >> 20); mb > out.FreeMemoryMB {
			out.FreeMemoryMB = mb
		}
	}
	for _, item := range classes.Items {
		if str(item, "metadata", "annotations", "storageclass.kubernetes.io/is-default-class") == "true" {
			out.DefaultStorage = str(item, "metadata", "name")
		}
	}
	for _, service := range services.Items {
		namespace, name := str(service, "metadata", "namespace"), str(service, "metadata", "name")
		if namespace == SystemNamespace {
			continue
		}
		label := str(service, "metadata", "labels", "app.kubernetes.io/name")
		if label == "prometheus" || name == "prometheus" || strings.HasPrefix(name, "prometheus-") && !strings.Contains(name, "operator") && !strings.Contains(name, "node-exporter") && !strings.Contains(name, "alertmanager") {
			ports, _ := dig(service, "spec", "ports").([]any)
			for _, entry := range ports {
				port := intOf(entry.(map[string]any)["port"], 0)
				if port == 9090 || out.ExistingPort == 0 {
					out.Existing, out.ExistingPort = namespace+"/"+name, port
				}
			}
		}
	}
	if cluster.Mode == "agent" && out.DefaultStorage != "" {
		out.FreeDiskMB = freeDisk
	}
	add := func(code string, ok, warn bool, zh, en string) {
		out.Checks = append(out.Checks, Check{Code: code, OK: ok, Warn: warn, Zh: zh, En: en})
	}
	if out.Existing != "" {
		add("EXISTING", true, true, fmt.Sprintf("集群里已经有 Prometheus（%s），建议直接接入，避免重复部署", out.Existing), fmt.Sprintf("a Prometheus already runs (%s); connecting it avoids a second one", out.Existing))
	}
	if out.DefaultStorage == "" {
		add("NO_STORAGE", true, true, "没有默认存储类型：监控数据会放在临时目录，Prometheus 重建后历史数据会丢失", "no default storage class: data is kept in a temporary directory and lost when Prometheus moves")
	} else {
		add("STORAGE", true, false, "默认存储类型："+out.DefaultStorage, "default storage class: "+out.DefaultStorage)
	}
	fits := func(tier Tier) bool {
		return out.FreeMemoryMB >= tier.TotalMB && (out.FreeDiskMB < 0 || out.DefaultStorage == "" || out.FreeDiskMB >= tier.DiskMB*12/10)
	}
	for index := len(Tiers) - 1; index >= 0; index-- {
		if fits(Tiers[index]) {
			out.Recommended = Tiers[index].ID
			break
		}
	}
	add("MEMORY", out.FreeMemoryMB >= Tiers[0].TotalMB, false, fmt.Sprintf("节点可分配的空闲内存约 %d MB（迷你档需要 %d MB）", out.FreeMemoryMB, Tiers[0].TotalMB), fmt.Sprintf("about %d MB of node memory is unreserved (mini needs %d MB)", out.FreeMemoryMB, Tiers[0].TotalMB))
	if out.FreeDiskMB >= 0 {
		add("DISK", out.FreeDiskMB >= Tiers[0].DiskMB*12/10, false, fmt.Sprintf("存储所在磁盘剩余约 %d MB", out.FreeDiskMB), fmt.Sprintf("about %d MB free where volumes live", out.FreeDiskMB))
	}
	add("POD_SECURITY", true, true, "node-exporter 需要使用宿主机网络并只读挂载宿主机根目录：会把 server-panel-system 命名空间的 Pod 安全级别设为 privileged（只影响这个命名空间）", "node-exporter uses the host network and mounts / read-only: server-panel-system gets the privileged Pod Security level (that namespace only)")
	out.Allowed = out.Recommended != ""
	if !out.Allowed {
		add("NO_FIT", false, false, "资源不够部署监控（内存或磁盘不足），可以先释放资源，或接入已有的 Prometheus", "not enough memory or disk for the stack; free resources or connect an existing Prometheus")
	}
	return out, nil
}

// monitorObjects are the stack plus the namespace's Pod Security label.
func monitorObjects(tier Tier, persistent bool, mirror int) []map[string]any {
	namespace := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": SystemNamespace, "labels": map[string]any{
		"app.kubernetes.io/managed-by": "server-panel", "pod-security.kubernetes.io/enforce": "privileged",
	}}}
	return append([]map[string]any{namespace}, MonitorObjects(tier, persistent, mirror)...)
}

// MonitorPlan previews deploying (or resizing) the stack.
func (s *Service) MonitorPlan(ctx context.Context, user hosts.User, clusterID, tierID string) (Plan, []map[string]any, error) {
	if user.Role != RoleAdmin {
		return Plan{}, nil, ErrDenied
	}
	tier, ok := TierByID(tierID)
	if !ok {
		return Plan{}, nil, ErrInvalid
	}
	preflight, err := s.MonitorPreflight(ctx, user, clusterID)
	if err != nil {
		return Plan{}, nil, err
	}
	objects := monitorObjects(tier, preflight.DefaultStorage != "", 0)
	plan, err := s.plan(ctx, user, clusterID, objects, true)
	return plan, objects, err
}

// MonitorApply deploys the stack after the preview and follows the rollout
// in the background (switching image mirrors when pulls fail).
func (s *Service) MonitorApply(ctx context.Context, user hosts.User, clusterID, tierID string, input ApplyInput) ([]Result, error) {
	if user.Role != RoleAdmin {
		return nil, ErrDenied
	}
	tier, ok := TierByID(tierID)
	if !ok {
		return nil, ErrInvalid
	}
	// The objects are rebuilt here, never taken from the browser; the
	// digest makes sure they are the ones that were previewed.
	preflight, err := s.MonitorPreflight(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	input.Objects = monitorObjects(tier, preflight.DefaultStorage != "", 0)
	input.PanelSystem, input.Action = true, "k8s.monitoring.deploy"
	results, err := s.Apply(ctx, user, clusterID, input)
	if err != nil {
		return results, err
	}
	config, _ := s.Store.monitorConfig(ctx, clusterID)
	config.Mode, config.Tier, config.Namespace, config.Service, config.Port, config.UpdatedAt = "deployed", tierID, SystemNamespace, PrometheusService, PrometheusPort, s.now()
	config.Events = append(config.Events, s.now().Format("01-02 15:04")+" deployed ("+tierID+")")
	if err := s.Store.saveMonitorConfig(ctx, clusterID, config); err != nil {
		return results, err
	}
	// Waiting for the stack is a task: its progress shows on the page and in
	// the task center, and a stack that never gets ready says why.
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return results, err
	}
	if _, err := s.startTask(ctx, user, cluster, "monitor", "部署集群监控（"+tierID+"）", monitorTaskParams{Tier: tierID}, false, "monitor"); err != nil {
		return results, err
	}
	return results, nil
}

type monitorTaskParams struct {
	Tier string `json:"tier"`
}

type monitorTask struct{}

func init() {
	runners["monitor"] = func(json.RawMessage) (taskRunner, error) { return monitorTask{}, nil }
}

func (monitorTask) steps() []string {
	return []string{"等待 Prometheus、kube-state-metrics、node-exporter 就绪（镜像拉取失败时自动换镜像源）"}
}

// The objects are already applied: a stack that does not get ready stays,
// so its pods can be looked at, and the wait can be resumed.
func (monitorTask) pointOfNoReturn() int                         { return 0 }
func (monitorTask) rollback(context.Context, *taskContext) error { return nil }

func (monitorTask) run(ctx context.Context, t *taskContext, _ int) error {
	return t.service.waitMonitorRollout(ctx, t.user, t.cluster.ID, t.logf)
}

// monitorPoll is how often the rollout is looked at (shorter in tests).
var monitorPoll = 10 * time.Second

// waitMonitorRollout watches the stack for 15 minutes and moves a
// component whose image cannot be pulled to the next mirror.
func (s *Service) waitMonitorRollout(ctx context.Context, user hosts.User, clusterID string, logf func(string, ...any)) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	stuckSince := map[string]time.Time{}
	waiting := map[string]string{} // pod -> why it is not ready
	logged := ""
	for {
		select {
		case <-ctx.Done():
			if len(waiting) == 0 {
				return errors.New("15 分钟内监控组件没有就绪")
			}
			parts := []string{}
			for pod, why := range waiting {
				parts = append(parts, pod+": "+why)
			}
			sort.Strings(parts)
			return errors.New("15 分钟内监控组件没有就绪：" + strings.Join(parts, "；"))
		case <-time.After(monitorPoll):
		}
		cluster, err := s.Cluster(ctx, user, clusterID)
		if err != nil {
			return err
		}
		client, err := s.client(ctx, cluster)
		if err != nil {
			continue
		}
		var pods list
		if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + SystemNamespace + "/pods", Query: url.Values{"labelSelector": {monitorLabel + "=" + monitorPart}}}, &pods) != nil {
			continue
		}
		ready := len(pods.Items) > 0
		waiting = map[string]string{}
		readyCount := 0
		for _, pod := range pods.Items {
			app := str(pod, "metadata", "labels", "app")
			podReady := true
			statuses := append(anyList(dig(pod, "status", "initContainerStatuses")), anyList(dig(pod, "status", "containerStatuses"))...)
			if len(statuses) == 0 {
				podReady = false
				waiting[str(pod, "metadata", "name")] = firstNonEmptyString(str(pod, "status", "phase"), "Pending")
			}
			for _, entry := range statuses {
				status, _ := entry.(map[string]any)
				if ok, _ := status["ready"].(bool); !ok && dig(status, "state", "terminated") == nil {
					ready, podReady = false, false
					waiting[str(pod, "metadata", "name")] = firstNonEmptyString(str(status, "state", "waiting", "reason"), "starting")
				}
				reason := str(status, "state", "waiting", "reason")
				if reason != "ImagePullBackOff" && reason != "ErrImagePull" {
					continue
				}
				image := str(status, "image")
				key := app + "|" + image
				if stuckSince[key].IsZero() {
					stuckSince[key] = time.Now()
					continue
				}
				if time.Since(stuckSince[key]) < 45*time.Second {
					continue
				}
				next := nextMirror(image)
				if next == "" {
					continue
				}
				logf("%s 拉取镜像失败，改用 %s", app, next)
				s.switchMonitorImage(ctx, user, clusterID, app, image, next)
				delete(stuckSince, key)
			}
			if podReady {
				readyCount++
			}
		}
		if progress := fmt.Sprintf("%d/%d 个组件就绪", readyCount, len(pods.Items)); progress != logged {
			logged = progress
			logf("%s", progress)
		}
		if ready {
			return nil
		}
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func anyList(value any) []any {
	list, _ := value.([]any)
	return list
}

// switchMonitorImage re-applies a stack workload with every container that
// used image moved to next.
func (s *Service) switchMonitorImage(ctx context.Context, user hosts.User, clusterID, app, image, next string) {
	config, _ := s.Store.monitorConfig(ctx, clusterID)
	tier, ok := TierByID(config.Tier)
	if !ok {
		return
	}
	for _, object := range MonitorObjects(tier, true, 0) {
		if str(object, "metadata", "name") != app || (object["kind"] != "Deployment" && object["kind"] != "DaemonSet") {
			continue
		}
		spec, _ := dig(object, "spec", "template", "spec").(map[string]any)
		patch := map[string]any{"apiVersion": object["apiVersion"], "kind": object["kind"], "metadata": map[string]any{"name": app, "namespace": SystemNamespace}}
		var containers, inits []any
		for _, key := range []string{"containers", "initContainers"} {
			for _, entry := range anyList(spec[key]) {
				container := entry.(map[string]any)
				if strings.HasSuffix(image, strings.SplitN(str(container, "image"), "/", 2)[1]) {
					item := map[string]any{"name": container["name"], "image": next}
					if key == "containers" {
						containers = append(containers, item)
					} else {
						inits = append(inits, item)
					}
				}
			}
		}
		template := map[string]any{}
		if len(containers) > 0 {
			template["containers"] = containers
		}
		if len(inits) > 0 {
			template["initContainers"] = inits
		}
		patch["spec"] = map[string]any{"template": map[string]any{"spec": template}}
		// Only the images change: a strategic merge patch merges containers
		// by name. Applied as the panel's own manifest, this partial object
		// (no selector, no other fields) was refused, and nothing said so.
		event := app + ": " + image + " → " + next
		plan, err := s.planWith(ctx, user, clusterID, []map[string]any{patch}, planOptions{PanelSystem: true, Merge: true})
		if err == nil && plan.Blocked {
			err = fmt.Errorf("%w: %s", ErrDenied, blockedReason(plan))
		}
		if err == nil {
			var confirmed []string
			for _, need := range plan.Decision.Confirmations {
				confirmed = append(confirmed, fmt.Sprintf("%d:%s", need.Index, need.Code))
			}
			_, err = s.Apply(ctx, user, clusterID, ApplyInput{Objects: []map[string]any{patch}, Digest: plan.Digest, Confirmed: confirmed, TakeOver: true, PanelSystem: true, Merge: true, Action: "k8s.monitoring.mirror"})
		}
		if err != nil {
			log.Printf("k8s monitoring %s: switching %s failed: %v", clusterID, event, err)
			event += "（换源失败：" + translate(err).Error() + "）"
		}
		config.Events = append(config.Events, s.now().Format("01-02 15:04")+" "+event)
		_ = s.Store.saveMonitorConfig(ctx, clusterID, config)
	}
}

// ConnectPrometheus uses a Prometheus that is already in the cluster: the
// panel account may query that one service through the proxy (a Role in
// its namespace) and nothing is deployed.
func (s *Service) ConnectPrometheus(ctx context.Context, user hosts.User, clusterID, namespace, service string, port int) (MonitorConfig, error) {
	if user.Role != RoleAdmin {
		return MonitorConfig{}, ErrDenied
	}
	if !segment.MatchString(namespace) || !segment.MatchString(service) || port <= 0 || port > 65535 {
		return MonitorConfig{}, ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return MonitorConfig{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return MonitorConfig{}, err
	}
	as := s.Identity(ctx, user)
	role := map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "Role", "metadata": map[string]any{"name": "server-panel-prometheus", "namespace": namespace, "labels": panelLabels},
		"rules": []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"services/proxy"}, "resourceNames": []any{service, fmt.Sprintf("%s:%d", service, port)}, "verbs": []any{"get"}}}}
	binding := map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding", "metadata": map[string]any{"name": "server-panel-prometheus", "namespace": namespace, "labels": panelLabels},
		"roleRef": map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": "server-panel-prometheus"}, "subjects": []any{panelAccount}}
	if namespace != SystemNamespace {
		for _, object := range []map[string]any{role, binding} {
			if _, err := applyObject(ctx, client, as, object, false, true); err != nil {
				return MonitorConfig{}, fmt.Errorf("无法授权面板查询这个 Prometheus：%w", translate(err))
			}
		}
	}
	config, _ := s.Store.monitorConfig(ctx, clusterID)
	config.Mode, config.Tier, config.Namespace, config.Service, config.Port, config.UpdatedAt = "external", "", namespace, service, port, s.now()
	client.AllowPrometheus(namespace + "/" + fmt.Sprintf("%s:%d", service, port))
	if _, err := s.promQuery(ctx, client, config, "up", time.Time{}); err != nil {
		return MonitorConfig{}, fmt.Errorf("连接 Prometheus 失败：%w", err)
	}
	if err := s.Store.saveMonitorConfig(ctx, clusterID, config); err != nil {
		return MonitorConfig{}, err
	}
	s.audit(ctx, user, "k8s.monitoring.connect", cluster, "success", namespace+"/"+service)
	return config, nil
}

// Component is one part of the stack.
type Component struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Ready   int      `json:"ready"`
	Desired int      `json:"desired"`
	Images  []string `json:"images"`
	Problem string   `json:"problem,omitempty"`
}

// MonitorStatus is the monitoring tab's state.
type MonitorStatus struct {
	Config     MonitorConfig `json:"config"`
	Components []Component   `json:"components,omitempty"`
	Reachable  bool          `json:"reachable"`
	Message    string        `json:"message,omitempty"`
	Version    string        `json:"version,omitempty"`
	Templates  []Template    `json:"templates"`
	// Targets are Prometheus' scrape targets with their health, so an
	// empty chart can say which source is failing and why.
	Targets []ScrapeTarget `json:"targets,omitempty"`
	// ConfigOutdated: the deployed scrape configuration predates the
	// panel's current one; MonitorRefresh updates it.
	ConfigOutdated bool        `json:"configOutdated,omitempty"`
	Rules          []AlertRule `json:"rules"`
	Alerts         []Alert     `json:"alerts"`
	// Task is the deployment task while it runs.
	Task string `json:"task,omitempty"`
}

func (s *Service) monitoringClient(ctx context.Context, user hosts.User, clusterID string) (Cluster, *Client, MonitorConfig, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Cluster{}, nil, MonitorConfig{}, err
	}
	config, err := s.Store.monitorConfig(ctx, clusterID)
	if err != nil {
		return Cluster{}, nil, MonitorConfig{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Cluster{}, nil, MonitorConfig{}, err
	}
	if config.Mode == "external" {
		client.AllowPrometheus(config.Namespace + "/" + fmt.Sprintf("%s:%d", config.Service, config.Port))
	}
	return cluster, client, config, nil
}

// MonitorStatus reads the configuration, the stack's health and whether
// Prometheus answers.
func (s *Service) MonitorStatus(ctx context.Context, user hosts.User, clusterID string) (MonitorStatus, error) {
	cluster, client, config, err := s.monitoringClient(ctx, user, clusterID)
	if err != nil {
		return MonitorStatus{}, err
	}
	out := MonitorStatus{Config: config, Templates: Templates, Rules: s.rulesFor(config), Alerts: []Alert{}}
	for _, task := range mustTasks(s.Store.tasks(ctx, clusterID, "running")) {
		if task.Kind == "monitor" {
			out.Task = task.ID
		}
	}
	alerts, _ := s.Store.alerts(ctx, clusterID, true)
	all, projects := s.visibleNamespaces(ctx, user, cluster)
	if !all {
		// Members chart their own projects: the project-level templates.
		out.Templates = nil
		for _, template := range Templates {
			if contains(template.Params, "namespace") {
				out.Templates = append(out.Templates, template)
			}
		}
	}
	for _, alert := range alerts {
		// A member sees the alerts of its projects ("namespace/…").
		namespace, _, scoped := strings.Cut(alert.Subject, "/")
		if all || scoped && contains(projects, namespace) {
			out.Alerts = append(out.Alerts, alert)
		}
	}
	if config.Mode == "" {
		return out, nil
	}
	deployed := config.Mode == "deployed"
	kinds := []string{"deployments", "daemonsets"}
	workloads := make([]list, len(kinds))
	workloadsOK := make([]bool, len(kinds))
	var pods list
	var podsErr, buildErr error
	var info struct {
		Data struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	fetches := []func(){
		func() {
			if buildErr = client.Do(ctx, Request{Path: promPath(config, "api/v1/status/buildinfo")}, &info); buildErr == nil {
				out.Targets = monitorTargets(ctx, client, config)
			}
		},
	}
	if deployed {
		for index, kind := range kinds {
			fetches = append(fetches, func() {
				resource, _ := LookupResource(kind)
				workloadsOK[index] = client.Do(ctx, Request{Path: resource.Path(SystemNamespace, ""), Query: url.Values{"labelSelector": {monitorLabel + "=" + monitorPart}}}, &workloads[index]) == nil
			})
		}
		fetches = append(fetches, func() {
			podsErr = client.Do(ctx, Request{Path: "/api/v1/namespaces/" + SystemNamespace + "/pods", Query: url.Values{"labelSelector": {monitorLabel + "=" + monitorPart}}}, &pods)
		})
		if all {
			fetches = append(fetches, func() { out.ConfigOutdated = monitorConfigOutdated(ctx, client) })
		}
	}
	concurrently(fetches...)
	if deployed {
		for index, kind := range kinds {
			if !workloadsOK[index] {
				continue
			}
			resource, _ := LookupResource(kind)
			for _, item := range workloads[index].Items {
				item["kind"] = resource.Kind
				ready := replicasOf(item)
				component := Component{Name: str(item, "metadata", "name"), Kind: resource.Kind, Ready: ready[0], Desired: ready[1]}
				for _, entry := range anyList(dig(item, "spec", "template", "spec", "containers")) {
					component.Images = append(component.Images, str(entry.(map[string]any), "image"))
				}
				out.Components = append(out.Components, component)
			}
		}
		if podsErr == nil {
			for _, diagnosis := range Diagnose(map[string]any{"kind": "Deployment"}, pods.Items, nil) {
				for index := range out.Components {
					if strings.HasPrefix(diagnosis.Subject, out.Components[index].Name) && out.Components[index].Problem == "" {
						out.Components[index].Problem = diagnosis.Zh
					}
				}
			}
		}
		sort.Slice(out.Components, func(i, j int) bool { return out.Components[i].Name < out.Components[j].Name })
	}
	if buildErr != nil {
		out.Message = translate(buildErr).Error()
	} else {
		out.Reachable, out.Version = true, info.Data.Version
	}
	return out, nil
}

func replicasOf(object map[string]any) [2]int {
	if object["kind"] == "DaemonSet" {
		return [2]int{intOf(dig(object, "status", "numberReady"), 0), intOf(dig(object, "status", "desiredNumberScheduled"), 0)}
	}
	return [2]int{intOf(dig(object, "status", "readyReplicas"), 0), intOf(dig(object, "spec", "replicas"), 1)}
}

// RemoveMonitoring deletes the panel's stack (or forgets an imported
// Prometheus); the cluster's own workloads are not touched.
func (s *Service) RemoveMonitoring(ctx context.Context, user hosts.User, clusterID string) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	cluster, client, config, err := s.monitoringClient(ctx, user, clusterID)
	if err != nil {
		return err
	}
	as := s.Identity(ctx, user)
	if config.Mode == "deployed" {
		tier, _ := TierByID(config.Tier)
		if tier.ID == "" {
			tier = Tiers[0]
		}
		objects := MonitorObjects(tier, true, 0)
		for index := len(objects) - 1; index >= 0; index-- {
			resource, namespace, name, err := locate(objects[index])
			if err != nil {
				continue
			}
			if err := client.Do(ctx, Request{Method: "DELETE", Path: resource.Path(namespace, name), As: as}, nil); err != nil && !IsStatus(err, 404) {
				return translate(err)
			}
		}
	} else if config.Mode == "external" && config.Namespace != SystemNamespace {
		for _, kind := range []string{"rolebindings", "roles"} {
			resource, _ := LookupResource(kind)
			_ = client.Do(ctx, Request{Method: "DELETE", Path: resource.Path(config.Namespace, "server-panel-prometheus"), As: as}, nil)
		}
	}
	client.AllowPrometheus("")
	if err := s.Store.saveMonitorConfig(ctx, clusterID, MonitorConfig{}); err != nil {
		return err
	}
	s.audit(ctx, user, "k8s.monitoring.remove", cluster, "success", config.Mode)
	return nil
}

func promPath(config MonitorConfig, api string) string {
	return fmt.Sprintf("/api/v1/namespaces/%s/services/%s:%d/proxy/%s", config.Namespace, config.Service, config.Port, api)
}

// Sample is one instant-query series.
type Sample struct {
	Labels map[string]string `json:"labels"`
	Value  float64           `json:"value"`
}

// promQuery runs an instant query as the panel account.
func (s *Service) promQuery(ctx context.Context, client *Client, config MonitorConfig, query string, at time.Time) ([]Sample, error) {
	if config.Mode == "" {
		return nil, fmt.Errorf("%w: monitoring is not set up", ErrInvalid)
	}
	values := url.Values{"query": {query}}
	if !at.IsZero() {
		values.Set("time", strconv.FormatInt(at.Unix(), 10))
	}
	var response struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  [2]any            `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := client.Do(ctx, Request{Path: promPath(config, "api/v1/query"), Query: values}, &response); err != nil {
		return nil, translate(err)
	}
	if response.Status != "success" {
		return nil, errors.New(response.Error)
	}
	out := make([]Sample, 0, len(response.Data.Result))
	for _, item := range response.Data.Result {
		text, _ := item.Value[1].(string)
		value, _ := strconv.ParseFloat(text, 64)
		out = append(out, Sample{Labels: item.Metric, Value: value})
	}
	return out, nil
}

// Series is one line of a chart.
type Series struct {
	Name   string       `json:"name"`
	Points [][2]float64 `json:"points"` // unix seconds, value
}

// promRange runs a range query.
func (s *Service) promRange(ctx context.Context, client *Client, config MonitorConfig, query, legend string, start, end time.Time, step time.Duration) ([]Series, error) {
	values := url.Values{"query": {query}, "start": {strconv.FormatInt(start.Unix(), 10)}, "end": {strconv.FormatInt(end.Unix(), 10)}, "step": {strconv.Itoa(int(step.Seconds()))}}
	var response struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Values [][2]any          `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := client.Do(ctx, Request{Path: promPath(config, "api/v1/query_range"), Query: values}, &response); err != nil {
		return nil, translate(err)
	}
	if response.Status != "success" {
		return nil, errors.New(response.Error)
	}
	out := make([]Series, 0, len(response.Data.Result))
	for _, item := range response.Data.Result {
		series := Series{Name: legendOf(legend, item.Metric)}
		for _, point := range item.Values {
			at, _ := point[0].(float64)
			text, _ := point[1].(string)
			value, err := strconv.ParseFloat(text, 64)
			if err != nil {
				continue
			}
			series.Points = append(series.Points, [2]float64{at, value})
		}
		out = append(out, series)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func legendOf(legend string, labels map[string]string) string {
	if legend == "" {
		var parts []string
		for key, value := range labels {
			if key != "__name__" {
				parts = append(parts, key+"="+value)
			}
		}
		sort.Strings(parts)
		return strings.Join(parts, ",")
	}
	out := legend
	for key, value := range labels {
		out = strings.ReplaceAll(out, "{{"+key+"}}", value)
	}
	return out
}
