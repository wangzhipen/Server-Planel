package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Query is one PromQL expression of a chart; $node, $namespace, $pod and
// $workload are filled from validated parameters.
type Query struct {
	Expr   string `json:"expr"`
	Legend string `json:"legend"`
}

// Chart is one graph of a template.
type Chart struct {
	ID      string  `json:"id"`
	Zh      string  `json:"zh"`
	En      string  `json:"en"`
	Unit    string  `json:"unit"` // percent | bytes | cores | bytesPerSecond | count
	Queries []Query `json:"queries"`
}

// Template is a monitoring view of one scope.
type Template struct {
	ID     string   `json:"id"`
	Zh     string   `json:"zh"`
	En     string   `json:"en"`
	Params []string `json:"params"` // node | namespace | workload | pod | claim
	Charts []Chart  `json:"charts"`
}

const containers = `container!="",container!="POD"`

// Templates are the built-in views.
var Templates = []Template{
	{ID: "cluster", Zh: "集群总览", En: "Cluster", Charts: []Chart{
		{ID: "cpu", Zh: "CPU 使用（核）", En: "CPU (cores)", Unit: "cores", Queries: []Query{{`sum(rate(container_cpu_usage_seconds_total{` + containers + `}[5m]))`, "使用"}, {`sum(kube_node_status_allocatable{resource="cpu"})`, "可分配"}}},
		{ID: "memory", Zh: "内存使用", En: "Memory", Unit: "bytes", Queries: []Query{{`sum(container_memory_working_set_bytes{` + containers + `})`, "使用"}, {`sum(kube_node_status_allocatable{resource="memory"})`, "可分配"}}},
		{ID: "pods", Zh: "Pod 状态", En: "Pods", Unit: "count", Queries: []Query{{`sum by (phase) (kube_pod_status_phase)`, "{{phase}}"}}},
		{ID: "restarts", Zh: "容器重启（每小时）", En: "Restarts per hour", Unit: "count", Queries: []Query{{`sum by (namespace) (increase(kube_pod_container_status_restarts_total[1h]))`, "{{namespace}}"}}},
		{ID: "network", Zh: "网络流量", En: "Network", Unit: "bytesPerSecond", Queries: []Query{{`sum(rate(node_network_receive_bytes_total{device!~"lo|veth.*|cni.*|flannel.*|cali.*"}[5m]))`, "接收"}, {`sum(rate(node_network_transmit_bytes_total{device!~"lo|veth.*|cni.*|flannel.*|cali.*"}[5m]))`, "发送"}}},
	}},
	{ID: "node", Zh: "节点", En: "Node", Params: []string{"node"}, Charts: []Chart{
		{ID: "cpu", Zh: "CPU 使用率", En: "CPU", Unit: "percent", Queries: []Query{{`100 * (1 - avg(rate(node_cpu_seconds_total{mode="idle",node="$node"}[5m])))`, "CPU"}}},
		{ID: "memory", Zh: "内存使用率", En: "Memory", Unit: "percent", Queries: []Query{{`100 * (1 - node_memory_MemAvailable_bytes{node="$node"} / node_memory_MemTotal_bytes{node="$node"})`, "内存"}}},
		{ID: "disk", Zh: "磁盘使用率", En: "Disk", Unit: "percent", Queries: []Query{{`100 * (1 - node_filesystem_avail_bytes{node="$node",fstype!~"tmpfs|overlay|squashfs"} / node_filesystem_size_bytes{node="$node",fstype!~"tmpfs|overlay|squashfs"})`, "{{mountpoint}}"}}},
		{ID: "load", Zh: "系统负载", En: "Load", Unit: "count", Queries: []Query{{`node_load1{node="$node"}`, "1 分钟"}, {`node_load5{node="$node"}`, "5 分钟"}}},
		{ID: "network", Zh: "网络流量", En: "Network", Unit: "bytesPerSecond", Queries: []Query{{`sum(rate(node_network_receive_bytes_total{node="$node",device!~"lo|veth.*|cni.*|flannel.*|cali.*"}[5m]))`, "接收"}, {`sum(rate(node_network_transmit_bytes_total{node="$node",device!~"lo|veth.*|cni.*|flannel.*|cali.*"}[5m]))`, "发送"}}},
		{ID: "pods", Zh: "Pod 内存（前 10）", En: "Top pods by memory", Unit: "bytes", Queries: []Query{{`topk(10, sum by (namespace, pod) (container_memory_working_set_bytes{` + containers + `,node="$node"}))`, "{{namespace}}/{{pod}}"}}},
	}},
	{ID: "namespace", Zh: "项目", En: "Project", Params: []string{"namespace"}, Charts: []Chart{
		{ID: "cpu", Zh: "CPU（核）", En: "CPU (cores)", Unit: "cores", Queries: []Query{{`sum by (pod) (rate(container_cpu_usage_seconds_total{` + containers + `,namespace="$namespace"}[5m]))`, "{{pod}}"}}},
		{ID: "memory", Zh: "内存", En: "Memory", Unit: "bytes", Queries: []Query{{`sum by (pod) (container_memory_working_set_bytes{` + containers + `,namespace="$namespace"})`, "{{pod}}"}}},
		{ID: "restarts", Zh: "重启次数", En: "Restarts", Unit: "count", Queries: []Query{{`sum by (pod) (kube_pod_container_status_restarts_total{namespace="$namespace"})`, "{{pod}}"}}},
	}},
	{ID: "workload", Zh: "负载", En: "Workload", Params: []string{"namespace", "workload"}, Charts: []Chart{
		{ID: "cpu", Zh: "CPU（核）", En: "CPU (cores)", Unit: "cores", Queries: []Query{{`sum by (pod) (rate(container_cpu_usage_seconds_total{` + containers + `,namespace="$namespace",pod=~"$workload"}[5m]))`, "{{pod}}"}}},
		{ID: "memory", Zh: "内存", En: "Memory", Unit: "bytes", Queries: []Query{{`sum by (pod) (container_memory_working_set_bytes{` + containers + `,namespace="$namespace",pod=~"$workload"})`, "{{pod}}"}}},
		{ID: "replicas", Zh: "就绪副本", En: "Ready replicas", Unit: "count", Queries: []Query{{`sum(kube_pod_status_ready{condition="true",namespace="$namespace",pod=~"$workload"})`, "就绪"}}},
		{ID: "restarts", Zh: "重启次数", En: "Restarts", Unit: "count", Queries: []Query{{`sum by (pod) (kube_pod_container_status_restarts_total{namespace="$namespace",pod=~"$workload"})`, "{{pod}}"}}},
		{ID: "network", Zh: "网络流量", En: "Network", Unit: "bytesPerSecond", Queries: []Query{{`sum(rate(container_network_receive_bytes_total{namespace="$namespace",pod=~"$workload"}[5m]))`, "接收"}, {`sum(rate(container_network_transmit_bytes_total{namespace="$namespace",pod=~"$workload"}[5m]))`, "发送"}}},
	}},
	{ID: "pod", Zh: "Pod 与容器", En: "Pod", Params: []string{"namespace", "pod"}, Charts: []Chart{
		{ID: "cpu", Zh: "CPU（核）", En: "CPU (cores)", Unit: "cores", Queries: []Query{{`sum by (container) (rate(container_cpu_usage_seconds_total{` + containers + `,namespace="$namespace",pod="$pod"}[5m]))`, "{{container}}"}}},
		{ID: "memory", Zh: "内存", En: "Memory", Unit: "bytes", Queries: []Query{{`sum by (container) (container_memory_working_set_bytes{` + containers + `,namespace="$namespace",pod="$pod"})`, "{{container}}"}, {`sum by (container) (container_spec_memory_limit_bytes{` + containers + `,namespace="$namespace",pod="$pod"} > 0)`, "{{container}} 上限"}}},
		{ID: "throttle", Zh: "CPU 被限流", En: "CPU throttling", Unit: "count", Queries: []Query{{`sum by (container) (rate(container_cpu_cfs_throttled_periods_total{` + containers + `,namespace="$namespace",pod="$pod"}[5m]))`, "{{container}}"}}},
		{ID: "restarts", Zh: "重启次数", En: "Restarts", Unit: "count", Queries: []Query{{`kube_pod_container_status_restarts_total{namespace="$namespace",pod="$pod"}`, "{{container}}"}}},
	}},
	{ID: "claim", Zh: "存储申请", En: "Volume claim", Params: []string{"namespace", "claim"}, Charts: []Chart{
		{ID: "usage", Zh: "已用空间", En: "Used", Unit: "bytes", Queries: []Query{{`kubelet_volume_stats_used_bytes{namespace="$namespace",persistentvolumeclaim="$claim"}`, "已用"}, {`kubelet_volume_stats_capacity_bytes{namespace="$namespace",persistentvolumeclaim="$claim"}`, "容量"}}},
	}},
}

// Ranges are the selectable time ranges and their steps.
var Ranges = map[string][2]time.Duration{
	"15m": {15 * time.Minute, 30 * time.Second}, "1h": {time.Hour, 30 * time.Second}, "6h": {6 * time.Hour, 2 * time.Minute},
	"1d": {24 * time.Hour, 5 * time.Minute}, "7d": {7 * 24 * time.Hour, 30 * time.Minute}, "30d": {30 * 24 * time.Hour, 2 * time.Hour},
}

var paramValue = regexp.MustCompile(`^[A-Za-z0-9._-]{1,253}$`)

// ChartData is one rendered chart.
type ChartData struct {
	ID     string   `json:"id"`
	Zh     string   `json:"zh"`
	En     string   `json:"en"`
	Unit   string   `json:"unit"`
	Series []Series `json:"series"`
	Error  string   `json:"error,omitempty"`
}

// MonitorQuery renders a template for a time range.
func (s *Service) MonitorQuery(ctx context.Context, user hosts.User, clusterID, templateID, rangeID string, params map[string]string) ([]ChartData, error) {
	cluster, client, config, err := s.monitoringClient(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	if all, projects := s.visibleNamespaces(ctx, user, cluster); !all && !contains(projects, params["namespace"]) {
		return nil, fmt.Errorf("%w: members see the charts of their own projects only", ErrDenied)
	}
	if config.Mode == "" {
		return nil, fmt.Errorf("%w: monitoring is not set up", ErrInvalid)
	}
	var template *Template
	for index := range Templates {
		if Templates[index].ID == templateID {
			template = &Templates[index]
		}
	}
	window, ok := Ranges[rangeID]
	if template == nil || !ok {
		return nil, ErrInvalid
	}
	values := map[string]string{}
	for _, name := range template.Params {
		value := params[name]
		if !paramValue.MatchString(value) {
			return nil, fmt.Errorf("%w: %s is required", ErrInvalid, name)
		}
		values[name] = value
	}
	if workload := values["workload"]; workload != "" {
		values["workload"] = podPattern(ctx, client, s.Identity(ctx, user), values["namespace"], workload)
	}
	end := s.now()
	start := end.Add(-window[0])
	out := make([]ChartData, len(template.Charts))
	var wg sync.WaitGroup
	for index, chart := range template.Charts {
		wg.Add(1)
		go func(index int, chart Chart) {
			defer wg.Done()
			data := ChartData{ID: chart.ID, Zh: chart.Zh, En: chart.En, Unit: chart.Unit, Series: []Series{}}
			for _, query := range chart.Queries {
				expr := query.Expr
				for name, value := range values {
					expr = strings.ReplaceAll(expr, "$"+name, value)
				}
				series, err := s.promRange(ctx, client, config, expr, query.Legend, start, end, window[1])
				if err != nil {
					data.Error = err.Error()
					continue
				}
				data.Series = append(data.Series, series...)
			}
			out[index] = data
		}(index, chart)
	}
	wg.Wait()
	return out, nil
}

// podPattern matches the pods of a workload by its kind's naming, so that
// "web" does not also match the pods of "web-api": a Deployment's pods are
// <name>-<template hash>-<5>, a StatefulSet's <name>-<ordinal>, a
// DaemonSet's and a Job's <name>-<5>, a CronJob's <name>-<time>-<5>.
func podPattern(ctx context.Context, client *Client, as *Identity, namespace, name string) string {
	quoted := regexp.QuoteMeta(name)
	patterns := map[string]string{
		"deployments":  quoted + `-[a-z0-9]{6,10}-[a-z0-9]{5}`,
		"statefulsets": quoted + `-[0-9]+`,
		"daemonsets":   quoted + `-[a-z0-9]{5}`,
		"jobs":         quoted + `-[a-z0-9]{5}`,
		"cronjobs":     quoted + `-[0-9]+-[a-z0-9]{5}`,
	}
	for _, kind := range []string{"deployments", "statefulsets", "daemonsets", "cronjobs", "jobs"} {
		resource, _ := LookupResource(kind)
		if client.Do(ctx, Request{Path: resource.Path(namespace, name), As: as}, nil) == nil {
			return patterns[kind]
		}
	}
	// Unknown (deleted, or a kind the panel does not know): any of them.
	return quoted + `-([a-z0-9]{6,10}-[a-z0-9]{5}|[0-9]+|[a-z0-9]{5}|[0-9]+-[a-z0-9]{5})`
}

// GrafanaDashboard exports a template as a Grafana dashboard JSON.
func GrafanaDashboard(templateID string) ([]byte, error) {
	for _, template := range Templates {
		if template.ID != templateID {
			continue
		}
		var panels []any
		for index, chart := range template.Charts {
			var targets []any
			for ref, query := range chart.Queries {
				targets = append(targets, map[string]any{"expr": query.Expr, "legendFormat": query.Legend, "refId": string(rune('A' + ref))})
			}
			unit := map[string]string{"percent": "percent", "bytes": "bytes", "cores": "short", "bytesPerSecond": "Bps", "count": "short"}[chart.Unit]
			panels = append(panels, map[string]any{"id": index + 1, "type": "timeseries", "title": chart.Zh, "targets": targets,
				"gridPos":     map[string]any{"h": 8, "w": 12, "x": (index % 2) * 12, "y": (index / 2) * 8},
				"fieldConfig": map[string]any{"defaults": map[string]any{"unit": unit}}})
		}
		var variables []any
		for _, name := range template.Params {
			variables = append(variables, map[string]any{"name": name, "type": "textbox", "label": name})
		}
		return json.MarshalIndent(map[string]any{"title": "Server Panel · " + template.Zh, "schemaVersion": 39, "panels": panels, "templating": map[string]any{"list": variables}, "time": map[string]any{"from": "now-6h", "to": "now"}}, "", "  ")
	}
	return nil, ErrNotFound
}
