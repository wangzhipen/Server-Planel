package k8s

import (
	"bufio"
	"bytes"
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

// Cluster historical log retention stack (design KA5): installs and manages
// an optional lightweight single-binary VictoriaLogs + Fluent Bit stack in
// `server-panel-logs` with configurable retention days and disk cap, and
// proxies historical log queries (including deleted Pods) through the cluster
// API server service proxy.

const (
	logRetentionNS          = "server-panel-logs"
	logRetentionService     = "victoria-logs"
	logRetentionDefaultDays = 7
	logRetentionMinDays     = 1
	logRetentionMaxDays     = 90
	logRetentionDefaultGiB  = 10
	logRetentionMinGiB      = 2
	logRetentionMaxGiB      = 500
	defaultVictoriaLogsImg  = "victoriametrics/victoria-logs:v1.15.0-victorialogs"
	defaultFluentBitImg     = "cr.fluentbit.io/fluent/fluent-bit:3.2.4"
)

type LogRetentionStatus struct {
	ClusterID      string `json:"clusterId"`
	Namespace      string `json:"namespace"`
	Installed      bool   `json:"installed"`
	Ready          bool   `json:"ready"`
	RetentionDays  int    `json:"retentionDays"`
	DiskLimitGiB   int    `json:"diskLimitGiB"`
	StorageReady   string `json:"storageReady"`
	CollectorReady string `json:"collectorReady"`
	NoteZh         string `json:"noteZh,omitempty"`
	NoteEn         string `json:"noteEn,omitempty"`
}

type LogRetentionInstallInput struct {
	RetentionDays int      `json:"retentionDays,omitempty"`
	DiskLimitGiB  int      `json:"diskLimitGiB,omitempty"`
	StorageClass  string   `json:"storageClass,omitempty"`
	Digest        string   `json:"digest,omitempty"`
	Confirmed     []string `json:"confirmed,omitempty"`
	TakeOver      bool     `json:"takeOver,omitempty"`
}

type LogRetentionQueryInput struct {
	Namespace    string `json:"namespace,omitempty"`
	Pod          string `json:"pod,omitempty"`
	Keyword      string `json:"keyword,omitempty"`
	SinceMinutes int    `json:"sinceMinutes,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

type LogRetentionLine struct {
	Time      string `json:"time"`
	Namespace string `json:"namespace,omitempty"`
	Pod       string `json:"pod,omitempty"`
	Container string `json:"container,omitempty"`
	Message   string `json:"message"`
}

type LogRetentionQueryResult struct {
	Lines []LogRetentionLine `json:"lines"`
	Query string             `json:"query"`
}

func normalizeLogRetentionInput(in LogRetentionInstallInput) LogRetentionInstallInput {
	if in.RetentionDays <= 0 {
		in.RetentionDays = logRetentionDefaultDays
	}
	if in.RetentionDays < logRetentionMinDays {
		in.RetentionDays = logRetentionMinDays
	}
	if in.RetentionDays > logRetentionMaxDays {
		in.RetentionDays = logRetentionMaxDays
	}
	if in.DiskLimitGiB <= 0 {
		in.DiskLimitGiB = logRetentionDefaultGiB
	}
	if in.DiskLimitGiB < logRetentionMinGiB {
		in.DiskLimitGiB = logRetentionMinGiB
	}
	if in.DiskLimitGiB > logRetentionMaxGiB {
		in.DiskLimitGiB = logRetentionMaxGiB
	}
	return in
}

func buildLogRetentionObjects(in LogRetentionInstallInput) []map[string]any {
	in = normalizeLogRetentionInput(in)
	retentionArg := fmt.Sprintf("-retentionPeriod=%dd", in.RetentionDays)
	storageSize := fmt.Sprintf("%dGi", in.DiskLimitGiB)
	pvcSpec := map[string]any{
		"accessModes": []any{"ReadWriteOnce"},
		"resources":   map[string]any{"requests": map[string]any{"storage": storageSize}},
	}
	if sc := strings.TrimSpace(in.StorageClass); sc != "" {
		pvcSpec["storageClassName"] = sc
	}

	fluentConf := `[SERVICE]
    Flush        5
    Log_Level    info
    Parsers_File parsers.conf

[INPUT]
    Name              tail
    Tag               kube.*
    Path              /var/log/containers/*.log
    Parser            cri
    Skip_Long_Lines   On
    Refresh_Interval  10

[FILTER]
    Name                kubernetes
    Match               kube.*
    Merge_Log           On
    Keep_Log            Off

[OUTPUT]
    Name                 http
    Match                kube.*
    Host                 victoria-logs.server-panel-logs.svc.cluster.local
    Port                 9428
    URI                  /insert/jsonline?_stream_fields=kubernetes.namespace_name,kubernetes.pod_name,kubernetes.container_name&_msg_field=log&_time_field=date
    Format               json_lines
    Json_date_format     iso8601
`

	return []map[string]any{
		{
			"apiVersion": "v1",
			"kind":       "Namespace",
			"metadata": map[string]any{
				"name": logRetentionNS,
				"labels": map[string]any{
					"app.kubernetes.io/managed-by": "server-panel",
					"server-panel.io/component":    "log-retention",
				},
			},
		},
		{
			"apiVersion": "v1",
			"kind":       "Service",
			"metadata": map[string]any{
				"name":      logRetentionService,
				"namespace": logRetentionNS,
				"labels":    map[string]any{"app": logRetentionService},
			},
			"spec": map[string]any{
				"selector": map[string]any{"app": logRetentionService},
				"ports":    []any{map[string]any{"name": "http", "port": 9428, "targetPort": 9428}},
			},
		},
		{
			"apiVersion": "apps/v1",
			"kind":       "StatefulSet",
			"metadata": map[string]any{
				"name":      logRetentionService,
				"namespace": logRetentionNS,
				"annotations": map[string]any{
					"server-panel.io/retention-days": strconv.Itoa(in.RetentionDays),
					"server-panel.io/disk-limit-gib": strconv.Itoa(in.DiskLimitGiB),
				},
			},
			"spec": map[string]any{
				"serviceName": logRetentionService,
				"replicas":    1,
				"selector":    map[string]any{"matchLabels": map[string]any{"app": logRetentionService}},
				"template": map[string]any{
					"metadata": map[string]any{"labels": map[string]any{"app": logRetentionService}},
					"spec": map[string]any{
						"containers": []any{
							map[string]any{
								"name":  logRetentionService,
								"image": defaultVictoriaLogsImg,
								"args":  []any{"-storageDataPath=/victoria-logs-data", retentionArg, "-httpListenAddr=:9428"},
								"ports": []any{map[string]any{"containerPort": 9428, "name": "http"}},
								"resources": map[string]any{
									"requests": map[string]any{"cpu": "100m", "memory": "128Mi"},
									"limits":   map[string]any{"cpu": "500m", "memory": "512Mi"},
								},
								"volumeMounts": []any{map[string]any{"name": "data", "mountPath": "/victoria-logs-data"}},
							},
						},
					},
				},
				"volumeClaimTemplates": []any{
					map[string]any{
						"metadata": map[string]any{"name": "data"},
						"spec":     pvcSpec,
					},
				},
			},
		},
		// Fluent Bit's kubernetes filter reads pods and namespaces to tag
		// each line with them; without this it has no access, and stored
		// lines carry no namespace or pod to search by.
		{
			"apiVersion": "v1",
			"kind":       "ServiceAccount",
			"metadata":   map[string]any{"name": "fluent-bit", "namespace": logRetentionNS},
		},
		{
			"apiVersion": "rbac.authorization.k8s.io/v1",
			"kind":       "ClusterRole",
			"metadata":   map[string]any{"name": "server-panel-fluent-bit", "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel"}},
			"rules":      []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"pods", "namespaces"}, "verbs": []any{"get", "list", "watch"}}},
		},
		{
			"apiVersion": "rbac.authorization.k8s.io/v1",
			"kind":       "ClusterRoleBinding",
			"metadata":   map[string]any{"name": "server-panel-fluent-bit", "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel"}},
			"roleRef":    map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "server-panel-fluent-bit"},
			"subjects":   []any{map[string]any{"kind": "ServiceAccount", "name": "fluent-bit", "namespace": logRetentionNS}},
		},
		{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata": map[string]any{
				"name":      "fluent-bit-config",
				"namespace": logRetentionNS,
			},
			"data": map[string]any{
				"fluent-bit.conf": fluentConf,
			},
		},
		{
			"apiVersion": "apps/v1",
			"kind":       "DaemonSet",
			"metadata": map[string]any{
				"name":      "fluent-bit",
				"namespace": logRetentionNS,
			},
			"spec": map[string]any{
				"selector": map[string]any{"matchLabels": map[string]any{"app": "fluent-bit"}},
				"template": map[string]any{
					"metadata": map[string]any{"labels": map[string]any{"app": "fluent-bit"}},
					"spec": map[string]any{
						"serviceAccountName": "fluent-bit",
						"containers": []any{
							map[string]any{
								"name":  "fluent-bit",
								"image": defaultFluentBitImg,
								"resources": map[string]any{
									"requests": map[string]any{"cpu": "50m", "memory": "64Mi"},
									"limits":   map[string]any{"cpu": "200m", "memory": "256Mi"},
								},
								"volumeMounts": []any{
									map[string]any{"name": "varlog", "mountPath": "/var/log", "readOnly": true},
									map[string]any{"name": "config", "mountPath": "/fluent-bit/etc/fluent-bit.conf", "subPath": "fluent-bit.conf"},
								},
							},
						},
						"volumes": []any{
							map[string]any{"name": "varlog", "hostPath": map[string]any{"path": "/var/log"}},
							map[string]any{"name": "config", "configMap": map[string]any{"name": "fluent-bit-config"}},
						},
					},
				},
			},
		},
	}
}

// LogRetentionStatus reports whether the optional VictoriaLogs + Fluent Bit
// historical log retention stack is installed and ready.
func (s *Service) LogRetentionStatus(ctx context.Context, user hosts.User, clusterID string) (LogRetentionStatus, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return LogRetentionStatus{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return LogRetentionStatus{}, err
	}
	as := s.Identity(ctx, user)
	status := LogRetentionStatus{
		ClusterID:     cluster.ID,
		Namespace:     logRetentionNS,
		RetentionDays: logRetentionDefaultDays,
		DiskLimitGiB:  logRetentionDefaultGiB,
	}

	var sts, ds map[string]any
	var stsErr, dsErr error
	concurrently(
		func() {
			stsErr = client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + logRetentionNS + "/statefulsets/" + logRetentionService, As: as}, &sts)
		},
		func() {
			dsErr = client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + logRetentionNS + "/daemonsets/fluent-bit", As: as}, &ds)
		},
	)
	if stsErr != nil {
		status.NoteZh = "尚未安装集群历史日志栈（VictoriaLogs + Fluent Bit）；小集群可保持按需安装。"
		status.NoteEn = "Optional cluster log retention stack (VictoriaLogs + Fluent Bit) is not installed yet."
		return status, nil
	}
	status.Installed = true
	if ann := stringMapAt(sts, "metadata", "annotations"); ann != nil {
		if d, err := strconv.Atoi(ann["server-panel.io/retention-days"]); err == nil && d > 0 {
			status.RetentionDays = d
		}
		if g, err := strconv.Atoi(ann["server-panel.io/disk-limit-gib"]); err == nil && g > 0 {
			status.DiskLimitGiB = g
		}
	}
	readySts := intAt(sts, "status", "readyReplicas")
	wantSts := intAt(sts, "spec", "replicas")
	if wantSts <= 0 {
		wantSts = 1
	}
	status.StorageReady = fmt.Sprintf("%d/%d", readySts, wantSts)
	if dsErr == nil {
		readyDs := intAt(ds, "status", "numberReady")
		wantDs := intAt(ds, "status", "desiredNumberScheduled")
		status.CollectorReady = fmt.Sprintf("%d/%d", readyDs, wantDs)
		status.Ready = readySts >= wantSts && (wantDs == 0 || readyDs > 0)
	} else {
		status.CollectorReady = "0/0"
		status.Ready = readySts >= wantSts
	}
	return status, nil
}

// PlanLogRetention previews installing or updating the VictoriaLogs + Fluent Bit stack.
func (s *Service) PlanLogRetention(ctx context.Context, user hosts.User, clusterID string, in LogRetentionInstallInput) (Plan, []map[string]any, error) {
	if user.Role != "admin" {
		return Plan{}, nil, ErrDenied
	}
	objects := buildLogRetentionObjects(in)
	plan, err := s.Plan(ctx, user, clusterID, objects)
	return plan, objects, err
}

// ApplyLogRetention installs or updates the VictoriaLogs + Fluent Bit stack.
func (s *Service) ApplyLogRetention(ctx context.Context, user hosts.User, clusterID string, in LogRetentionInstallInput) ([]Result, error) {
	if user.Role != "admin" {
		return nil, ErrDenied
	}
	objects := buildLogRetentionObjects(in)
	return s.Apply(ctx, user, clusterID, ApplyInput{
		Objects:   objects,
		Digest:    in.Digest,
		Confirmed: in.Confirmed,
		TakeOver:  in.TakeOver,
		Action:    "k8s.logretention.apply",
	})
}

func stringAt(obj map[string]any, keys ...string) string {
	v, _ := dig(obj, keys...).(string)
	return v
}

func stringMapAt(obj map[string]any, keys ...string) map[string]string {
	raw, _ := dig(obj, keys...).(map[string]any)
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func intAt(obj map[string]any, keys ...string) int {
	return int(num(dig(obj, keys...)))
}

func sliceAt(obj map[string]any, keys ...string) []any {
	v, _ := dig(obj, keys...).([]any)
	return v
}

func buildLogsQL(in LogRetentionQueryInput) string {
	since := in.SinceMinutes
	if since <= 0 {
		since = 60
	}
	if since > 60*24*30 {
		since = 60 * 24 * 30
	}
	parts := []string{fmt.Sprintf("_time:%dm", since)}
	if ns := sanitizeLogsQLValue(in.Namespace); ns != "" {
		parts = append(parts, fmt.Sprintf(`kubernetes.namespace_name:="%s"`, ns))
	}
	if pod := sanitizeLogsQLValue(in.Pod); pod != "" {
		parts = append(parts, fmt.Sprintf(`kubernetes.pod_name:"%s"`, pod))
	}
	if kw := sanitizeLogsQLValue(in.Keyword); kw != "" {
		parts = append(parts, fmt.Sprintf(`"%s"`, kw))
	}
	return strings.Join(parts, " ")
}

func sanitizeLogsQLValue(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, `"`, "")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}

// QueryStoredLogs queries historical container logs (including deleted Pods)
// from the in-cluster VictoriaLogs service via the API server proxy.
func (s *Service) QueryStoredLogs(ctx context.Context, user hosts.User, clusterID string, in LogRetentionQueryInput) (LogRetentionQueryResult, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return LogRetentionQueryResult{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return LogRetentionQueryResult{}, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	logsql := buildLogsQL(in)
	q := url.Values{
		"query": {logsql},
		"limit": {strconv.Itoa(limit)},
	}
	stream, err := client.Stream(ctx, Request{
		Path:  "/api/v1/namespaces/" + logRetentionNS + "/services/" + logRetentionService + ":9428/proxy/select/logsql/query",
		Query: q,
		As:    s.Identity(ctx, user),
	})
	if err != nil {
		return LogRetentionQueryResult{Lines: []LogRetentionLine{}, Query: logsql}, err
	}
	defer stream.Close()
	body, err := io.ReadAll(io.LimitReader(stream, 8<<20))
	if err != nil {
		return LogRetentionQueryResult{Lines: []LogRetentionLine{}, Query: logsql}, err
	}
	lines := parseVictoriaLogsJSONLines(body)
	return LogRetentionQueryResult{Lines: lines, Query: logsql}, nil
}

func parseVictoriaLogsJSONLines(raw []byte) []LogRetentionLine {
	out := []LogRetentionLine{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		msg, _ := rec["_msg"].(string)
		ts, _ := rec["_time"].(string)
		if ts == "" {
			ts = time.Now().UTC().Format(time.RFC3339)
		}
		ns, _ := rec["kubernetes.namespace_name"].(string)
		pod, _ := rec["kubernetes.pod_name"].(string)
		container, _ := rec["kubernetes.container_name"].(string)
		out = append(out, LogRetentionLine{
			Time:      ts,
			Namespace: ns,
			Pod:       pod,
			Container: container,
			Message:   msg,
		})
	}
	return out
}
