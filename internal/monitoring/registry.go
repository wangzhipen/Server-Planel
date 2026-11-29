package monitoring

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MetricRegistry is the bounded, process-local telemetry registry scraped by
// Prometheus. It deliberately accepts only the small label vocabulary that is
// useful for host operations; request, task, prompt and path data can never
// become metric labels.
type MetricRegistry struct {
	mu        sync.RWMutex
	series    map[string]MetricSeries
	maxSeries int
	maxLabel  int
	updatedAt time.Time
	// hostNames is the panel name of each host, so every writer labels a
	// host's series the same way.
	hostNames map[string]string
	hostOS    map[string]string
	// OnSample sees every accepted sample; it is set once at startup.
	OnSample func(hostID string, sample Sample)
}

type MetricSeries struct {
	Name   string
	Help   string
	Type   string
	Labels map[string]string
	Value  float64
}

var (
	ErrMetricLabel = errors.New("unsupported or unsafe metric label")
	ErrMetricLimit = errors.New("metric series limit exceeded")
	ErrMetricValue = errors.New("metric value is invalid")
)

var allowedMetricLabels = map[string]struct{}{
	"host_id": {}, "host_name": {}, "os": {}, "device": {}, "container_name": {},
}

var metricHelp = map[string]struct {
	help string
	typ  string
}{
	"server_panel_host_online":                       {"Whether the host is currently online", "gauge"},
	"server_panel_host_sample_timestamp_seconds":     {"Unix timestamp of the latest accepted host sample", "gauge"},
	"server_panel_agent_heartbeat_age_seconds":       {"Age of the latest Agent heartbeat", "gauge"},
	"server_panel_host_cpu_usage_percent":            {"Host CPU usage percentage", "gauge"},
	"server_panel_host_memory_usage_percent":         {"Host memory usage percentage", "gauge"},
	"server_panel_host_memory_used_bytes":            {"Host memory used bytes", "gauge"},
	"server_panel_host_memory_total_bytes":           {"Host memory total bytes", "gauge"},
	"server_panel_host_disk_usage_percent":           {"Host disk usage percentage", "gauge"},
	"server_panel_host_disk_used_bytes":              {"Host disk used bytes", "gauge"},
	"server_panel_host_disk_total_bytes":             {"Host disk total bytes", "gauge"},
	"server_panel_host_network_receive_bytes_total":  {"Host network receive bytes", "counter"},
	"server_panel_host_network_transmit_bytes_total": {"Host network transmit bytes", "counter"},
	"server_panel_host_load1":                        {"Host one minute load", "gauge"},
	"server_panel_host_failed_services":              {"Failed or restart-looping services on the host", "gauge"},
	"server_panel_host_disk_health_problems":         {"Disks whose SMART report shows a problem", "gauge"},
	"server_panel_host_load5":                        {"Host five minute load", "gauge"},
	"server_panel_host_load15":                       {"Host fifteen minute load", "gauge"},
	"server_panel_container_running":                 {"Running containers", "gauge"},
	"server_panel_container_cpu_usage_percent":       {"Container CPU usage percentage", "gauge"},
	"server_panel_container_memory_usage_bytes":      {"Container memory usage bytes", "gauge"},
	"server_panel_agents_online":                     {"Online Agents", "gauge"},
	"server_panel_tasks_running":                     {"Running tasks", "gauge"},
	"server_panel_tasks_failed_total":                {"Failed tasks", "counter"},
	"server_panel_ai_requests_total":                 {"AI requests", "counter"},
	"server_panel_ai_request_duration_seconds":       {"AI request duration", "histogram"},
	"server_panel_mcp_calls_total":                   {"MCP calls", "counter"},
	"server_panel_mcp_call_duration_seconds":         {"MCP call duration", "histogram"},
	"server_panel_mcp_failures_total":                {"Failed MCP calls", "counter"},
	"server_panel_mcp_timeouts_total":                {"Timed out MCP calls", "counter"},
}

func NewMetricRegistry() *MetricRegistry {
	r := &MetricRegistry{series: map[string]MetricSeries{}, maxSeries: 32768, maxLabel: 128}
	// Emit zero-valued panel series so dashboards have stable names before the
	// first Agent heartbeat or task event arrives.
	for name, descriptor := range metricHelp {
		if _, node := nodeMetricHelp[name]; node {
			continue
		}
		r.series[seriesKey(name, nil)] = MetricSeries{Name: name, Help: descriptor.help, Type: descriptor.typ, Labels: map[string]string{}}
	}
	return r
}

func (r *MetricRegistry) Set(name string, value float64, labels map[string]string) error {
	return r.write(name, value, labels, false)
}

func (r *MetricRegistry) Add(name string, delta float64, labels map[string]string) error {
	return r.write(name, delta, labels, true)
}

func (r *MetricRegistry) write(name string, value float64, labels map[string]string, add bool) error {
	if r == nil {
		return ErrMetricLimit
	}
	name = strings.TrimSpace(name)
	descriptor, ok := metricHelp[name]
	if !ok || strings.ContainsAny(name, "{}\r\n") {
		return ErrMetricLabel
	}
	// Prometheus must never receive NaN, Inf, or negative values from an
	// untrusted Agent payload. Returning an error keeps the ingest request
	// fail-closed instead of silently turning malformed telemetry into a
	// plausible dashboard value.
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return ErrMetricValue
	}
	maxLabel := r.maxLabel
	if maxLabel <= 0 {
		maxLabel = 128
	}
	normalized, err := normalizeMetricLabels(labels, maxLabel)
	if err != nil {
		return err
	}
	key := seriesKey(name, normalized)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.series == nil {
		r.series = map[string]MetricSeries{}
	}
	if current, exists := r.series[key]; exists {
		if add {
			current.Value += value
		} else {
			current.Value = value
		}
		if current.Value < 0 && descriptor.typ == "counter" {
			current.Value = 0
		}
		r.series[key] = current
		r.updatedAt = time.Now().UTC()
		return nil
	}
	maxSeries := r.maxSeries
	if maxSeries <= 0 {
		maxSeries = 4096
	}
	if len(r.series) >= maxSeries {
		return ErrMetricLimit
	}
	if add && descriptor.typ == "counter" && value < 0 {
		value = 0
	}
	r.series[key] = MetricSeries{Name: name, Help: descriptor.help, Type: descriptor.typ, Labels: normalized, Value: value}
	r.updatedAt = time.Now().UTC()
	return nil
}

func normalizeMetricLabels(labels map[string]string, maxValue int) (map[string]string, error) {
	if len(labels) == 0 {
		return map[string]string{}, nil
	}
	result := make(map[string]string, len(labels))
	for key, value := range labels {
		if _, ok := allowedMetricLabels[key]; !ok || strings.TrimSpace(key) == "" {
			return nil, ErrMetricLabel
		}
		value = strings.TrimSpace(value)
		if value == "" || len(value) > maxValue || strings.ContainsAny(value, "\x00\r\n") {
			return nil, ErrMetricLabel
		}
		result[key] = value
	}
	return result, nil
}

func seriesKey(name string, labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(name)
	for _, key := range keys {
		b.WriteByte('|')
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(labels[key])
	}
	return b.String()
}

// RecordSample is the telemetry normalizer boundary used by both Agent and
// direct collection paths. The registry keeps totals as totals and rates as
// gauges, matching Prometheus semantics.
func (r *MetricRegistry) RecordSample(hostID, hostName string, sample Sample) error {
	if strings.TrimSpace(hostID) == "" || sample.CapturedAt.IsZero() {
		return ErrMetricValue
	}
	if err := validateSample(sample); err != nil {
		return err
	}
	if r.OnSample != nil {
		r.OnSample(hostID, sample)
	}
	hostName = r.rememberHostName(hostID, hostName)
	labels := map[string]string{"host_id": hostID}
	if strings.TrimSpace(hostName) != "" {
		labels["host_name"] = hostName
	}
	if osName := r.rememberHostOS(hostID, sample.OS); osName != "" {
		labels["os"] = osName
	}
	online := 1.0
	if strings.EqualFold(sample.ConnectionStatus, "offline") || strings.EqualFold(sample.ConnectionStatus, "error") || time.Since(sample.CapturedAt.UTC()) > staleSampleAfter {
		online = 0
	}
	r.forgetOtherIdentities(hostID, labels)
	if err := r.Set("server_panel_host_online", online, labels); err != nil {
		return err
	}
	age := time.Since(sample.CapturedAt.UTC()).Seconds()
	if age < 0 {
		age = 0
	}
	for name, value := range map[string]float64{
		"server_panel_agent_heartbeat_age_seconds":   age,
		"server_panel_host_sample_timestamp_seconds": float64(sample.CapturedAt.UTC().Unix()),
		"server_panel_host_cpu_usage_percent":        sample.CPU.Usage,
		"server_panel_host_memory_usage_percent":     sample.Memory.Usage,
		"server_panel_host_memory_used_bytes":        float64(sample.Memory.UsedBytes),
		"server_panel_host_memory_total_bytes":       float64(sample.Memory.TotalBytes),
		"server_panel_host_load1":                    sample.Load.One,
		"server_panel_host_failed_services":          float64(len(sample.FailedServices)),
		"server_panel_host_disk_health_problems":     float64(DiskHealthProblems(sample.DiskHealth) + RAIDProblems(sample.RAIDs)),
		"server_panel_host_load5":                    sample.Load.Five,
		"server_panel_host_load15":                   sample.Load.Fifteen,
	} {
		if err := r.Set(name, value, labels); err != nil {
			return err
		}
	}
	var diskUsage, diskUsed, diskTotal float64
	for _, disk := range sample.Disk {
		if disk.Usage >= diskUsage {
			diskUsage, diskUsed, diskTotal = disk.Usage, float64(disk.UsedBytes), float64(disk.TotalBytes)
		}
	}
	if len(sample.Disk) > 0 {
		for name, value := range map[string]float64{"server_panel_host_disk_usage_percent": diskUsage, "server_panel_host_disk_used_bytes": diskUsed, "server_panel_host_disk_total_bytes": diskTotal} {
			if err := r.Set(name, value, labels); err != nil {
				return err
			}
		}
	}
	for _, network := range sample.Network {
		if network.ReceiveBytes == 0 && network.TransmitBytes == 0 && network.ReceivePackets == 0 && network.TransmitPackets == 0 && network.ReceiveRateBytes == 0 && network.TransmitRateBytes == 0 {
			// Some collectors can report interface identity before counters are
			// available. Do not publish that as a real zero-throughput sample.
			continue
		}
		deviceLabels := map[string]string{"host_id": hostID, "device": network.Interface}
		if err := r.Set("server_panel_host_network_receive_bytes_total", float64(network.ReceiveBytes), deviceLabels); err != nil {
			return err
		}
		if err := r.Set("server_panel_host_network_transmit_bytes_total", float64(network.TransmitBytes), deviceLabels); err != nil {
			return err
		}
	}
	r.recordNode(labels, sample)
	r.recordGPUs(labels, sample)
	return nil
}

func validateSample(sample Sample) error {
	values := []float64{
		sample.CPU.Usage, sample.CPU.User, sample.CPU.System, sample.CPU.Idle, sample.CPU.IOWait,
		sample.Memory.Usage, sample.Load.One, sample.Load.Five, sample.Load.Fifteen,
	}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return ErrMetricValue
		}
	}
	if sample.CPU.Usage > 100 || sample.CPU.User > 100 || sample.CPU.System > 100 || sample.CPU.Idle > 100 || sample.CPU.IOWait > 100 || sample.Memory.Usage > 100 {
		return ErrMetricValue
	}
	if len(sample.FailedServices) > 64 || len(sample.DiskHealth) > 64 || len(sample.GPUs) > 64 || len(sample.RAIDs) > 64 {
		return ErrMetricValue
	}
	for _, disk := range sample.Disk {
		if disk.TotalBytes < 0 || disk.UsedBytes < 0 || disk.FreeBytes < 0 || disk.Usage < 0 || disk.Usage > 100 {
			return ErrMetricValue
		}
	}
	for _, network := range sample.Network {
		if network.ReceiveBytes < 0 || network.TransmitBytes < 0 || network.ReceiveRateBytes < 0 || network.TransmitRateBytes < 0 {
			return ErrMetricValue
		}
	}
	for _, disk := range sample.DiskIO {
		if disk.ReadBytes < 0 || disk.WriteBytes < 0 || disk.ReadRateBytes < 0 || disk.WriteRateBytes < 0 {
			return ErrMetricValue
		}
	}
	return nil
}

// ValidateSample is the ingress guard shared by Agent HTTP handlers and the
// Prometheus registry. Callers should validate before durable persistence so a
// malformed telemetry payload cannot poison the latest sample in storage.
func ValidateSample(sample Sample) error { return validateSample(sample) }

func (r *MetricRegistry) Snapshot() []MetricSeries {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]MetricSeries, 0, len(r.series))
	for _, value := range r.series {
		labels := make(map[string]string, len(value.Labels))
		for key, item := range value.Labels {
			labels[key] = item
		}
		value.Labels = labels
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Name != result[j].Name {
			return result[i].Name < result[j].Name
		}
		return seriesKey(result[i].Name, result[i].Labels) < seriesKey(result[j].Name, result[j].Labels)
	})
	return result
}

func (r *MetricRegistry) PrometheusText() string {
	var b strings.Builder
	seen := map[string]bool{}
	for _, item := range r.Snapshot() {
		if !seen[item.Name] {
			fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", item.Name, item.Help, item.Name, item.Type)
			seen[item.Name] = true
		}
		b.WriteString(item.Name)
		if len(item.Labels) > 0 {
			keys := make([]string, 0, len(item.Labels))
			for key := range item.Labels {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			b.WriteByte('{')
			for index, key := range keys {
				if index > 0 {
					b.WriteByte(',')
				}
				b.WriteString(key)
				b.WriteString("=\"")
				b.WriteString(strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n").Replace(item.Labels[key]))
				b.WriteString("\"")
			}
			b.WriteByte('}')
		}
		b.WriteByte(' ')
		b.WriteString(strconv.FormatFloat(item.Value, 'g', -1, 64))
		b.WriteByte('\n')
	}
	return b.String()
}

func (r *MetricRegistry) Handler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		writer.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-store")
		_, _ = writer.Write([]byte(r.PrometheusText()))
	})
}

// PrometheusHistoryRepository keeps telemetry in the registry and reads
// history from PromQL. Save never writes monitoring_samples, which remains a
// migration-only table for V1.0 data.
type PrometheusHistoryRepository struct {
	Client   *PrometheusClient
	Registry *MetricRegistry
}

func NewPrometheusHistoryRepository(client *PrometheusClient, registry *MetricRegistry) *PrometheusHistoryRepository {
	return &PrometheusHistoryRepository{Client: client, Registry: registry}
}

func (r *PrometheusHistoryRepository) Save(_ context.Context, hostID string, sample Sample) error {
	if r == nil || r.Registry == nil {
		return errors.New("Prometheus telemetry registry is unavailable")
	}
	// The registry labels the host with its panel name, not the machine's.
	return r.Registry.RecordSample(hostID, "", sample)
}

func (r *PrometheusHistoryRepository) History(ctx context.Context, hostID string, rangeValue HistoryRange, now time.Time) ([]HistoryPoint, error) {
	if r == nil || r.Client == nil {
		return nil, ErrPrometheusUnavailable
	}
	metrics := []struct {
		name MetricName
		set  func(*HistoryPoint, float64)
	}{
		{MetricCPU, func(point *HistoryPoint, value float64) { point.CPU = scalarMetric(value) }},
		{MetricMemory, func(point *HistoryPoint, value float64) { point.Memory = scalarMetric(value) }},
		{MetricDisk, func(point *HistoryPoint, value float64) { point.DiskUsage = scalarMetric(value) }},
		{MetricNetworkReceive, func(point *HistoryPoint, value float64) { point.NetworkReceive = scalarMetric(value) }},
		{MetricNetworkTransmit, func(point *HistoryPoint, value float64) { point.NetworkTransmit = scalarMetric(value) }},
		{MetricLoad, func(point *HistoryPoint, value float64) { point.Load = scalarMetric(value) }},
	}
	// The six series are queried side by side; one after another they made
	// the host's history chart wait several seconds.
	// One end for all six, or a second ticking over between them splits a
	// row into two half-filled points.
	end := now
	if end.IsZero() {
		end = time.Now()
	}
	results := make([]PrometheusRange, len(metrics))
	errs := make([]error, len(metrics))
	var wg sync.WaitGroup
	for index, metric := range metrics {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[index], errs[index] = r.Client.QueryWindowAt(ctx, metric.name, hostID, rangeValue, end)
		}()
	}
	wg.Wait()
	byTimestamp := map[int64]*HistoryPoint{}
	for index, metric := range metrics {
		if errs[index] != nil {
			return nil, errs[index]
		}
		for _, item := range results[index].Points {
			point := byTimestamp[item.Timestamp]
			if point == nil {
				point = &HistoryPoint{CapturedAt: time.Unix(item.Timestamp, 0).UTC()}
				byTimestamp[item.Timestamp] = point
			}
			metric.set(point, item.Value)
		}
	}
	timestamps := make([]int64, 0, len(byTimestamp))
	for timestamp := range byTimestamp {
		timestamps = append(timestamps, timestamp)
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	points := make([]HistoryPoint, 0, len(timestamps))
	for _, timestamp := range timestamps {
		points = append(points, *byTimestamp[timestamp])
	}
	return points, nil
}

func scalarMetric(value float64) Metric {
	return Metric{Average: value, Minimum: value, Maximum: value}
}

// rememberHostName returns the panel's name for a host: the one given, which
// is then remembered, or the last one remembered when none is given.
func (r *MetricRegistry) rememberHostName(hostID, hostName string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hostNames == nil {
		r.hostNames = map[string]string{}
	}
	if hostName = strings.TrimSpace(hostName); hostName != "" {
		r.hostNames[hostID] = hostName
		return hostName
	}
	return r.hostNames[hostID]
}

// rememberHostOS keeps the first OS name a host reported. Writers word it
// differently, and each new wording would start the host's series over.
func (r *MetricRegistry) rememberHostOS(hostID, osName string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hostOS == nil {
		r.hostOS = map[string]string{}
	}
	if known := r.hostOS[hostID]; known != "" {
		return known
	}
	osName = strings.TrimSpace(osName)
	r.hostOS[hostID] = osName
	return osName
}

// forgetOtherIdentities drops a host's series carrying another host_name or
// os (a renamed host, a writer that used the machine hostname), so a query
// by host_id never sees two competing values.
func (r *MetricRegistry) forgetOtherIdentities(hostID string, identity map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, item := range r.series {
		if item.Labels["host_id"] != hostID {
			continue
		}
		if item.Labels["host_name"] != identity["host_name"] || item.Labels["os"] != identity["os"] {
			delete(r.series, key)
		}
	}
}
