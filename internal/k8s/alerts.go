package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// AlertRule is a PromQL condition the panel evaluates against the
// cluster's Prometheus: every series the query returns is a firing alert.
// "$threshold" in Expr is replaced by the rule's threshold.
type AlertRule struct {
	Code      string        `json:"code"`
	Zh        string        `json:"zh"`
	En        string        `json:"en"`
	Expr      string        `json:"expr"`
	For       time.Duration `json:"for"`
	Threshold float64       `json:"threshold"`
	Unit      string        `json:"unit,omitempty"`
	Severity  string        `json:"severity"`
	Enabled   bool          `json:"enabled"`
	// Subject renders the series labels into "what" (pod, node, claim).
	Subject string `json:"subject"`
}

// DefaultRules are the built-in alerts (each can be switched off or given
// another threshold per cluster).
var DefaultRules = []AlertRule{
	{Code: "NODE_NOT_READY", Zh: "节点不可用", En: "Node not ready", Expr: `kube_node_status_condition{condition="Ready",status="true"} == 0`, For: 2 * time.Minute, Severity: "critical", Subject: "{{node}}"},
	{Code: "POD_CRASHLOOP", Zh: "Pod 反复崩溃", En: "Pod crash looping", Expr: `increase(kube_pod_container_status_restarts_total[15m]) > $threshold`, Threshold: 3, Unit: "次/15 分钟", Severity: "warning", Subject: "{{namespace}}/{{pod}} {{container}}"},
	{Code: "POD_PENDING", Zh: "Pod 长时间等待调度", En: "Pod pending", Expr: `kube_pod_status_phase{phase="Pending"} == 1`, For: 10 * time.Minute, Severity: "warning", Subject: "{{namespace}}/{{pod}}"},
	{Code: "OOM_KILLED", Zh: "容器内存超限被杀", En: "Container OOM killed", Expr: `kube_pod_container_status_last_terminated_reason{reason="OOMKilled"} == 1 and on (namespace, pod, container) increase(kube_pod_container_status_restarts_total[15m]) > 0`, Severity: "warning", Subject: "{{namespace}}/{{pod}} {{container}}"},
	{Code: "IMAGE_PULL", Zh: "镜像拉取失败", En: "Image pull failing", Expr: `kube_pod_container_status_waiting_reason{reason=~"ImagePullBackOff|ErrImagePull"} == 1`, For: 5 * time.Minute, Severity: "warning", Subject: "{{namespace}}/{{pod}} {{container}}"},
	{Code: "POD_FAILED", Zh: "失败的 Pod 堆积", En: "Failed pods piling up", Expr: `count by (namespace) (kube_pod_status_phase{phase="Failed"} == 1) >= $threshold`, Threshold: 5, Unit: "个", For: 10 * time.Minute, Severity: "warning", Subject: "{{namespace}}"},
	{Code: "CLAIM_USAGE", Zh: "存储使用率过高", En: "Volume almost full", Expr: `100 * kubelet_volume_stats_used_bytes / kubelet_volume_stats_capacity_bytes > $threshold`, Threshold: 85, Unit: "%", Severity: "warning", Subject: "{{namespace}}/{{persistentvolumeclaim}}"},
	{Code: "REPLICAS_UNAVAILABLE", Zh: "负载可用副本不足", En: "Workload replicas unavailable", Expr: `(kube_deployment_spec_replicas - kube_deployment_status_replicas_available) > 0 or (kube_statefulset_replicas - kube_statefulset_status_replicas_ready) > 0`, For: 10 * time.Minute, Severity: "warning", Subject: "{{namespace}}/{{deployment}}{{statefulset}}"},
	{Code: "NODE_DISK", Zh: "节点磁盘快满", En: "Node disk almost full", Expr: `100 * (1 - node_filesystem_avail_bytes{fstype!~"tmpfs|overlay|squashfs"} / node_filesystem_size_bytes{fstype!~"tmpfs|overlay|squashfs"}) > $threshold`, Threshold: 90, Unit: "%", For: 5 * time.Minute, Severity: "warning", Subject: "{{node}} {{mountpoint}}"},
	{Code: "NODE_MEMORY", Zh: "节点内存不足", En: "Node memory low", Expr: `100 * (1 - node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes) > $threshold`, Threshold: 90, Unit: "%", For: 5 * time.Minute, Severity: "warning", Subject: "{{node}}"},
}

// Panel-side alerts, raised without the cluster's Prometheus.
const (
	alertClusterLost    = "CLUSTER_LOST"
	alertMonitoringDown = "MONITORING_DOWN"
	alertCredential     = "CREDENTIAL_REJECTED"
	// alertLocalUsage covers node-local volumes (local-path, hostPath):
	// kubelet reports no usage for them, so the cluster's Prometheus cannot
	// see them filling up. The Agent measures them; the threshold is the
	// CLAIM_USAGE rule's.
	alertLocalUsage = "CLAIM_USAGE_LOCAL"
	// A certificate or token expires within 30 days, or within 7.
	alertExpiring     = "CREDENTIAL_EXPIRING"
	alertExpiringSoon = "CREDENTIAL_EXPIRING_SOON"
)

var panelAlertText = map[string][2]string{
	alertClusterLost:    {"集群失联", "Cluster unreachable"},
	alertMonitoringDown: {"集群监控离线", "Cluster monitoring offline"},
	alertCredential:     {"面板账号的令牌被集群拒绝", "Panel credential rejected"},
	alertLocalUsage:     {"节点本地存储使用率过高", "Node-local volume almost full"},
	alertExpiring:       {"凭据 30 天内到期", "Credential expires within 30 days"},
	alertExpiringSoon:   {"凭据 7 天内到期", "Credential expires within 7 days"},
}

// evaluateExpiry reminds 30 and 7 days before a credential expires (each
// reminder once); K3s certificates are renewed by restarting K3s, the
// panel's own token is renewed automatically.
func (s *Service) evaluateExpiry(ctx context.Context, cluster Cluster) {
	now := s.now()
	current := map[string]bool{}
	for _, credential := range cluster.Credentials() {
		// The subject names the credential (not its date), so a renewal
		// resolves the reminder.
		subject := credential.Zh + " / " + credential.En
		current[subject] = true
		left := credential.NotAfter.Sub(now)
		days := left.Hours() / 24
		zh, en := panelAlertText[alertExpiring][0], panelAlertText[alertExpiring][1]
		s.transition(ctx, cluster, alertExpiring, zh, en, subject, "warning", days, left < 30*24*time.Hour, 0)
		zh, en = panelAlertText[alertExpiringSoon][0], panelAlertText[alertExpiringSoon][1]
		s.transition(ctx, cluster, alertExpiringSoon, zh, en, subject, "critical", days, left < 7*24*time.Hour, 0)
	}
	// A credential that no longer expires (a renewed token) clears too.
	existing, _ := s.Store.alerts(ctx, cluster.ID, false)
	for _, alert := range existing {
		if (alert.Code == alertExpiring || alert.Code == alertExpiringSoon) && !current[alert.Subject] {
			s.transition(ctx, cluster, alert.Code, alert.Zh, alert.En, alert.Subject, alert.Severity, 0, false, 0)
		}
	}
}

// localUsageChecked limits the node-local usage check to every five
// minutes per cluster (the Agent's measurement is cached as long).
var localUsageChecked sync.Map

// evaluateLocalUsage raises CLAIM_USAGE_LOCAL from the Agent's measurement.
func (s *Service) evaluateLocalUsage(ctx context.Context, cluster Cluster, config MonitorConfig) {
	if (cluster.Mode != "agent" || s.Exec == nil) && cachedNodeUsage(cluster.ID) == nil {
		return
	}
	if last, ok := localUsageChecked.Load(cluster.ID); ok && time.Since(last.(time.Time)) < 5*time.Minute {
		return
	}
	localUsageChecked.Store(cluster.ID, time.Now())
	threshold, enabled := 85.0, true
	for _, rule := range s.rulesFor(config) {
		if rule.Code == "CLAIM_USAGE" {
			threshold, enabled = rule.Threshold, rule.Enabled
		}
	}
	storage, err := s.Storage(ctx, systemUser, cluster.ID, false, false)
	if err != nil {
		return
	}
	zh, en := panelAlertText[alertLocalUsage][0], panelAlertText[alertLocalUsage][1]
	active := map[string]float64{}
	for _, claim := range storage.Claims {
		if enabled && (claim.UsageSource == "agent" || claim.UsageSource == "node") && claim.UsagePercent > threshold {
			active[claim.Namespace+"/"+claim.Name] = claim.UsagePercent
		}
	}
	for subject, value := range active {
		s.transition(ctx, cluster, alertLocalUsage, zh, en, subject, "warning", value, true, 0)
	}
	existing, _ := s.Store.alerts(ctx, cluster.ID, false)
	for _, alert := range existing {
		if _, still := active[alert.Subject]; alert.Code == alertLocalUsage && !still {
			s.transition(ctx, cluster, alertLocalUsage, zh, en, alert.Subject, "warning", 0, false, 0)
		}
	}
}

func (s *Service) rulesFor(config MonitorConfig) []AlertRule {
	out := make([]AlertRule, len(DefaultRules))
	for index, rule := range DefaultRules {
		rule.Enabled = true
		if setting, ok := config.Rules[rule.Code]; ok {
			rule.Enabled = setting.Enabled
			if setting.Threshold > 0 {
				rule.Threshold = setting.Threshold
			}
		}
		out[index] = rule
	}
	return out
}

// SetRule switches a rule or changes its threshold.
func (s *Service) SetRule(ctx context.Context, user hosts.User, clusterID, code string, setting RuleSetting) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return err
	}
	known := false
	for _, rule := range DefaultRules {
		known = known || rule.Code == code
	}
	if !known || setting.Threshold < 0 || setting.Threshold > 1e6 {
		return ErrInvalid
	}
	config, err := s.Store.monitorConfig(ctx, clusterID)
	if err != nil {
		return err
	}
	if config.Mode == "" {
		return fmt.Errorf("%w: monitoring is not set up", ErrInvalid)
	}
	if config.Rules == nil {
		config.Rules = map[string]RuleSetting{}
	}
	config.Rules[code] = setting
	s.audit(ctx, user, "k8s.alert.rule", cluster, "success", fmt.Sprintf("%s enabled=%v threshold=%v", code, setting.Enabled, setting.Threshold))
	return s.Store.saveMonitorConfig(ctx, clusterID, config)
}

// Alert is one firing (or recently resolved) alert.
type Alert struct {
	ID         string    `json:"id"`
	ClusterID  string    `json:"clusterId"`
	Code       string    `json:"code"`
	Zh         string    `json:"zh"`
	En         string    `json:"en"`
	Subject    string    `json:"subject"`
	Severity   string    `json:"severity"`
	Value      float64   `json:"value"`
	State      string    `json:"state"` // pending | firing | resolved
	Since      time.Time `json:"since"`
	FiredAt    time.Time `json:"firedAt,omitempty"`
	ResolvedAt time.Time `json:"resolvedAt,omitempty"`
}

func (s Store) alerts(ctx context.Context, clusterID string, recent bool) ([]Alert, error) {
	query := `SELECT data FROM k8s_alerts WHERE cluster_id=? AND state<>'resolved'`
	args := []any{clusterID}
	if recent {
		query = `SELECT data FROM k8s_alerts WHERE cluster_id=? AND (state<>'resolved' OR updated_at>?)`
		args = append(args, time.Now().UTC().Add(-24*time.Hour).Format(time.RFC3339Nano))
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var alert Alert
		if json.Unmarshal([]byte(data), &alert) == nil {
			out = append(out, alert)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].State == "resolved") != (out[j].State == "resolved") {
			return out[j].State == "resolved"
		}
		return out[i].Since.After(out[j].Since)
	})
	return out, rows.Err()
}

func (s Store) saveAlert(ctx context.Context, alert Alert) error {
	data, _ := json.Marshal(alert)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_alerts (id,cluster_id,state,data,updated_at) VALUES (?,?,?,?,?) ON CONFLICT (id) DO UPDATE SET state=excluded.state, data=excluded.data, updated_at=excluded.updated_at`,
		alert.ID, alert.ClusterID, alert.State, string(data), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s Store) pruneAlerts(ctx context.Context) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM k8s_alerts WHERE state='resolved' AND updated_at<?`, time.Now().UTC().Add(-7*24*time.Hour).Format(time.RFC3339Nano))
}

func alertID(clusterID, code, subject string) string {
	sum := sha256.Sum256([]byte(clusterID + "\x00" + code + "\x00" + subject))
	return hex.EncodeToString(sum[:12])
}

// Notifier delivers alert transitions to the panel's notification channels.
type Notifier func(level, title, text string, resolved bool)

// AlertSink receives cluster alerts with a stable key (cluster, rule and
// subject), so the firing and the recovery of one alert are matched. hostID
// is the host whose Agent reaches the cluster: while it is offline the
// cluster cannot be reached either, and the host's own alert says so.
type AlertSink func(key, hostID, level, title, text string, resolved bool)

var alertMu sync.Mutex

// transition moves one alert through pending → firing → resolved and
// notifies exactly once per firing and once on recovery.
func (s *Service) transition(ctx context.Context, cluster Cluster, code, zh, en, subject, severity string, value float64, active bool, hold time.Duration) {
	alertMu.Lock()
	defer alertMu.Unlock()
	id := alertID(cluster.ID, code, subject)
	current := Alert{}
	existing, err := s.Store.alerts(ctx, cluster.ID, false)
	if err != nil {
		// Without the open alerts this round could fire a duplicate or miss
		// a recovery; the next round tries again.
		log.Printf("k8s: alerts of %s: %v", cluster.Name, err)
		return
	}
	for _, item := range existing {
		if item.ID == id {
			current = item
		}
	}
	now := s.now()
	switch {
	case active && current.ID == "":
		current = Alert{ID: id, ClusterID: cluster.ID, Code: code, Zh: zh, En: en, Subject: subject, Severity: severity, Value: value, State: "pending", Since: now}
		if hold <= 0 {
			current.State, current.FiredAt = "firing", now
			s.notify(cluster, current, false)
		}
		_ = s.Store.saveAlert(ctx, current)
	case active:
		current.Value = value
		if current.State == "pending" && now.Sub(current.Since) >= hold {
			current.State, current.FiredAt = "firing", now
			s.notify(cluster, current, false)
		}
		_ = s.Store.saveAlert(ctx, current)
	case !active && current.ID != "":
		if current.State == "firing" {
			current.State, current.ResolvedAt = "resolved", now
			s.notify(cluster, current, true)
			_ = s.Store.saveAlert(ctx, current)
		} else {
			// A pending alert that cleared never notified anyone.
			current.State, current.ResolvedAt = "resolved", now
			_ = s.Store.saveAlert(ctx, current)
		}
	}
}

func (s *Service) notify(cluster Cluster, alert Alert, resolved bool) {
	if s.Notify == nil && s.Alerts == nil {
		return
	}
	level := "warning"
	if alert.Severity == "critical" {
		level = "error"
	}
	title := fmt.Sprintf("[K8s %s] %s", cluster.Name, alert.Zh)
	text := fmt.Sprintf("%s\n%s", alert.En, alert.Subject)
	if resolved {
		level, title = "info", title+" 已恢复 / resolved"
	}
	if s.Alerts != nil {
		s.Alerts(alertID(cluster.ID, alert.Code, alert.Subject), clusterAgentHost(cluster), level, title, text, resolved)
		return
	}
	s.Notify(level, title, text, resolved)
}

// clusterAgentHost is the host whose Agent the panel reaches the cluster
// through, if any.
func clusterAgentHost(cluster Cluster) string {
	if cluster.Mode == "agent" {
		return cluster.HostID
	}
	return cluster.RelayHostID
}

// RunAlerts evaluates every cluster's rules once a minute.
func (s *Service) RunAlerts(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastPrune := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if time.Since(lastPrune) > time.Hour {
			s.Store.pruneAlerts(ctx)
			s.Store.pruneChanges(ctx)
			lastPrune = time.Now()
		}
		clusters, err := s.Store.List(ctx)
		if err != nil {
			continue
		}
		for _, cluster := range clusters {
			s.evaluateCluster(ctx, cluster)
		}
	}
}

func (s *Service) evaluateCluster(ctx context.Context, cluster Cluster) {
	text := func(code string) (string, string) { return panelAlertText[code][0], panelAlertText[code][1] }
	zh, en := text(alertClusterLost)
	s.transition(ctx, cluster, alertClusterLost, zh, en, cluster.Name, "critical", 0, cluster.Status == StatusOffline, 3*time.Minute)
	zh, en = text(alertCredential)
	s.transition(ctx, cluster, alertCredential, zh, en, cluster.Name, "critical", 0, cluster.Status == StatusFailed, 0)
	s.evaluateExpiry(ctx, cluster)
	config, err := s.Store.monitorConfig(ctx, cluster.ID)
	if cluster.Status == StatusOnline {
		s.evaluateLocalUsage(ctx, cluster, config)
		s.evaluateWarningEvents(ctx, cluster)
	}
	if err != nil || config.Mode == "" || cluster.Status != StatusOnline {
		return
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return
	}
	if config.Mode == "external" {
		client.AllowPrometheus(config.Namespace + "/" + fmt.Sprintf("%s:%d", config.Service, config.Port))
	}
	queryCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	_, probeErr := s.promQuery(queryCtx, client, config, "vector(1)", time.Time{})
	zh, en = text(alertMonitoringDown)
	s.transition(ctx, cluster, alertMonitoringDown, zh, en, config.Namespace+"/"+config.Service, "warning", 0, probeErr != nil, 3*time.Minute)
	if probeErr != nil {
		return
	}
	for _, rule := range s.rulesFor(config) {
		active := map[string]float64{}
		if rule.Enabled {
			expr := strings.ReplaceAll(rule.Expr, "$threshold", fmt.Sprint(rule.Threshold))
			samples, err := s.promQuery(queryCtx, client, config, expr, time.Time{})
			if err != nil {
				continue // keep the current state on a failed query
			}
			for _, sample := range samples {
				active[subjectOf(rule.Subject, sample.Labels)] = sample.Value
			}
		}
		for subject, value := range active {
			s.transition(ctx, cluster, rule.Code, rule.Zh, rule.En, subject, rule.Severity, value, true, rule.For)
		}
		// Everything of this rule that is no longer returned has recovered.
		existing, _ := s.Store.alerts(ctx, cluster.ID, false)
		for _, alert := range existing {
			if _, still := active[alert.Subject]; alert.Code == rule.Code && !still {
				s.transition(ctx, cluster, rule.Code, rule.Zh, rule.En, alert.Subject, rule.Severity, 0, false, rule.For)
			}
		}
	}
}

func subjectOf(template string, labels map[string]string) string {
	out := template
	for key, value := range labels {
		out = strings.ReplaceAll(out, "{{"+key+"}}", value)
	}
	for strings.Contains(out, "{{") {
		start := strings.Index(out, "{{")
		end := strings.Index(out[start:], "}}")
		if end < 0 {
			break
		}
		out = out[:start] + out[start+end+2:]
	}
	return strings.TrimSpace(out)
}

// FiringAlertKeys lists the alert-center keys of every cluster alert that is
// firing, so the alert center can close copies whose recovery it missed.
func (s *Service) FiringAlertKeys(ctx context.Context) (map[string]bool, error) {
	clusters, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	firing := map[string]bool{}
	for _, cluster := range clusters {
		items, err := s.Store.alerts(ctx, cluster.ID, false)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if item.State == "firing" {
				firing[alertID(cluster.ID, item.Code, item.Subject)] = true
			}
		}
	}
	return firing, nil
}
