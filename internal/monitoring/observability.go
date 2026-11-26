package monitoring

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"golang.org/x/sync/singleflight"
)

type HostReader interface {
	AccessibleHosts(hosts.User) ([]hosts.Host, error)
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type Availability struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

type MetricValue struct {
	Available  bool       `json:"available"`
	Value      *float64   `json:"value,omitempty"`
	CapturedAt *time.Time `json:"capturedAt,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

type HostMetrics struct {
	CPU             MetricValue `json:"cpu"`
	Memory          MetricValue `json:"memory"`
	Disk            MetricValue `json:"disk"`
	Load            MetricValue `json:"load"`
	NetworkReceive  MetricValue `json:"networkReceive"`
	NetworkTransmit MetricValue `json:"networkTransmit"`
}

type HostSummary struct {
	HostID          string       `json:"hostId"`
	Name            string       `json:"name"`
	Address         string       `json:"address"`
	Status          string       `json:"status"`
	MonitoringState string       `json:"monitoringState"`
	Readiness       string       `json:"readiness"`
	CollectionMode  string       `json:"collectionMode"`
	AgentState      string       `json:"agentState,omitempty"`
	Metrics         HostMetrics  `json:"metrics"`
	Detail          *HostDetail  `json:"detail,omitempty"`
	Place           *HostPlace   `json:"place,omitempty"`
	Plan            *HostPlan    `json:"plan,omitempty"`
	Traffic         *HostTraffic `json:"traffic,omitempty"`
	LastSampleAt    *time.Time   `json:"lastSampleAt,omitempty"`
	Reason          string       `json:"reason,omitempty"`
}

// HostDetail is what the overview's status cards show beyond the percentages,
// all taken from the sample already collected. A field the collector does not
// report stays at its zero value and is left out, never shown as a measured 0.
type HostDetail struct {
	OS               string    `json:"os,omitempty"`
	OSVersion        string    `json:"osVersion,omitempty"`
	Architecture     string    `json:"architecture,omitempty"`
	AgentVersion     string    `json:"agentVersion,omitempty"`
	CPUCores         int       `json:"cpuCores,omitempty"`
	UptimeSeconds    float64   `json:"uptimeSeconds,omitempty"`
	Load             []float64 `json:"load,omitempty"` // 1, 5 and 15 minutes; Windows has none
	MemoryUsedBytes  int64     `json:"memoryUsedBytes,omitempty"`
	MemoryTotalBytes int64     `json:"memoryTotalBytes,omitempty"`
	// The disk the usage percentage comes from: the fullest one.
	DiskMount      string `json:"diskMount,omitempty"`
	DiskUsedBytes  int64  `json:"diskUsedBytes,omitempty"`
	DiskTotalBytes int64  `json:"diskTotalBytes,omitempty"`
	// Counters of the real interfaces since boot.
	NetworkReceiveBytes  int64 `json:"networkReceiveBytes,omitempty"`
	NetworkTransmitBytes int64 `json:"networkTransmitBytes,omitempty"`
}

// HostPlace is where a host's public address is.
type HostPlace struct {
	CountryCode string `json:"countryCode,omitempty"`
	Country     string `json:"country,omitempty"`
	Region      string `json:"region,omitempty"`
	City        string `json:"city,omitempty"`
}

const (
	ReadinessConnected         = "CONNECTED"
	ReadinessMonitoringPending = "MONITORING_PENDING"
	ReadinessReady             = "READY"
	ReadinessDegraded          = "DEGRADED"
	ReadinessOffline           = "OFFLINE"
)

type HostCounts struct {
	Total   int           `json:"total"`
	Online  int           `json:"online"`
	Offline int           `json:"offline"`
	Items   []HostSummary `json:"items"`
}

type AggregateMetrics struct {
	CPU             MetricValue `json:"cpu"`
	Memory          MetricValue `json:"memory"`
	Disk            MetricValue `json:"disk"`
	Load            MetricValue `json:"load"`
	NetworkReceive  MetricValue `json:"networkReceive"`
	NetworkTransmit MetricValue `json:"networkTransmit"`
}

type Summary struct {
	Success      bool             `json:"success"`
	GeneratedAt  time.Time        `json:"generatedAt"`
	Availability Availability     `json:"availability"`
	Prometheus   Availability     `json:"prometheus"`
	Grafana      Availability     `json:"grafana"`
	Hosts        HostCounts       `json:"hosts"`
	Metrics      AggregateMetrics `json:"metrics"`
	Alerts       map[string]int   `json:"alerts"`
	Applications map[string]int   `json:"applications"`
	Backups      map[string]int   `json:"backups"`
	Deployments  map[string]int   `json:"deployments"`
}

type TrendPoint struct {
	CapturedAt time.Time `json:"capturedAt"`
	Metric     string    `json:"metric"`
	Value      float64   `json:"value"`
}

type Trends struct {
	Success      bool         `json:"success"`
	HostID       string       `json:"hostId"`
	Range        string       `json:"range"`
	Availability Availability `json:"availability"`
	Points       []TrendPoint `json:"points"`
}

type ObservabilityService struct {
	Hosts      HostReader
	Current    Collector
	History    *Service
	Prometheus *PrometheusClient
	Cache      *MetricsCache
	Now        func() time.Time
	Grafana    Availability
	// Plans holds what the operator entered about each host.
	Plans *HostPlanStore
	// Places answers from what is already known and must not wait on a lookup:
	// the overview is read on every refresh.
	Places func(hostIDs []string) map[string]HostPlace
	// Hidden leaves hosts out of the overview (restore drill machines),
	// as the host list does.
	Hidden func(hostID string) bool
	// AgentAway says the host's Agent is not connected. A stale sample from
	// a host whose Agent is away is the host being offline, as every other
	// page says, not data that is merely late (B6-01).
	AgentAway   func(ctx context.Context, hostID string) bool
	trendsGroup singleflight.Group
}

// agentGone turns a stale Agent host whose Agent is not connected into an
// offline one.
func (s *ObservabilityService) agentGone(ctx context.Context, item *HostSummary, mode string) bool {
	if mode != string(CollectionAgent) || s.AgentAway == nil || !s.AgentAway(ctx, item.HostID) {
		return false
	}
	item.Status, item.MonitoringState, item.AgentState = "offline", "agent_offline", "offline"
	item.Readiness = ReadinessOffline
	item.Reason = "Agent is not connected"
	return true
}

func NewObservabilityService(reader HostReader, current Collector, prometheus *PrometheusClient) *ObservabilityService {
	return &ObservabilityService{Hosts: reader, Current: current, Prometheus: prometheus, Cache: NewMetricsCache(nil), Now: time.Now, Grafana: Availability{State: "not_enabled"}}
}

func (s *ObservabilityService) Summary(ctx context.Context, user hosts.User) (Summary, error) {
	if s == nil || s.Hosts == nil {
		return Summary{}, errors.New("observability host reader is unavailable")
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	items, err := s.Hosts.AccessibleHosts(user)
	if err != nil {
		return Summary{}, err
	}
	if s.Hidden != nil {
		kept := make([]hosts.Host, 0, len(items))
		for _, host := range items {
			if !s.Hidden(host.ID) {
				kept = append(kept, host)
			}
		}
		items = kept
	}
	result := Summary{Success: true, GeneratedAt: now.UTC(), Availability: Availability{State: "available"}, Prometheus: Availability{State: "not_enabled"}, Grafana: s.Grafana, Alerts: map[string]int{}, Applications: map[string]int{}, Backups: map[string]int{}, Deployments: map[string]int{}}
	prometheusHealthy, prometheusReady := s.prometheusState(ctx, &result.Prometheus)
	result.Hosts.Total = len(items)
	result.Hosts.Items = make([]HostSummary, 0, len(items))
	var cpu, memory, disk, load, rx, tx []float64
	hostIDs := make([]string, 0, len(items))
	for _, host := range items {
		hostIDs = append(hostIDs, host.ID)
	}
	places := map[string]HostPlace{}
	if s.Places != nil {
		places = s.Places(hostIDs)
	}
	// Collect concurrently so one unreachable host does not add its SSH
	// timeout to every overview request.
	type collected struct {
		sample Sample
		err    error
	}
	samples := make(map[string]collected, len(items))
	if s.Current != nil {
		var mu sync.Mutex
		var wg sync.WaitGroup
		slots := make(chan struct{}, 8)
		for _, host := range items {
			wg.Add(1)
			go func(hostID string) {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				collectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				sample, collectErr := s.Current.Collect(collectCtx, user, hostID)
				cancel()
				mu.Lock()
				samples[hostID] = collected{sample: sample, err: collectErr}
				mu.Unlock()
			}(host.ID)
		}
		wg.Wait()
	}
	// Pre-fetch Prometheus sample freshness concurrently across online hosts
	// instead of doing sequential per-host HTTP round-trips inside the loop.
	promSamples := make(map[string]bool, len(items))
	if prometheusReady && s.Prometheus != nil && s.Current != nil {
		var pmu sync.Mutex
		var pwg sync.WaitGroup
		pslots := make(chan struct{}, 8)
		for _, host := range items {
			entry := samples[host.ID]
			if entry.err != nil || entry.sample.CapturedAt.IsZero() || !sampleCurrent(entry.sample, now) {
				continue
			}
			pwg.Add(1)
			go func(hostID string) {
				defer pwg.Done()
				pslots <- struct{}{}
				defer func() { <-pslots }()
				ok := s.prometheusHasSample(ctx, hostID, now)
				pmu.Lock()
				promSamples[hostID] = ok
				pmu.Unlock()
			}(host.ID)
		}
		pwg.Wait()
	}
	for _, host := range items {
		mode := collectionMode(host)
		agentState := "not_applicable"
		if mode == string(CollectionAgent) {
			agentState = "offline"
		}
		item := HostSummary{HostID: host.ID, Name: host.Name, Address: host.Address, Status: "offline", MonitoringState: "not_enabled", Readiness: ReadinessOffline, CollectionMode: mode, AgentState: agentState}
		if s.Current == nil {
			item.Reason = "monitoring collector is not configured"
			item.Readiness = ReadinessMonitoringPending
			if mode == string(CollectionAgent) {
				item.AgentState = "unavailable"
			}
		} else if sample, collectErr := samples[host.ID].sample, samples[host.ID].err; collectErr == nil && !sample.CapturedAt.IsZero() {
			captured := sample.CapturedAt.UTC()
			item.LastSampleAt = &captured
			if sampleCurrent(sample, now) {
				item.Status, item.MonitoringState = "online", "healthy"
				item.Readiness = ReadinessConnected
				hostPrometheusReady := prometheusReady && promSamples[host.ID]
				if hostPrometheusReady {
					item.Readiness = ReadinessReady
				} else if s.Prometheus != nil && !prometheusHealthy {
					item.Readiness, item.MonitoringState = ReadinessDegraded, "degraded"
					item.Reason = "Prometheus is unavailable"
				} else {
					item.Readiness = ReadinessMonitoringPending
					item.Reason = "waiting for the first Prometheus sample"
				}
				if mode == string(CollectionAgent) {
					item.AgentState = "online"
				}
				item.Metrics = metricsFromSample(sample)
				item.Detail = detailFromSample(sample)
				appendAvailable(&cpu, item.Metrics.CPU)
				appendAvailable(&memory, item.Metrics.Memory)
				appendAvailable(&disk, item.Metrics.Disk)
				appendAvailable(&load, item.Metrics.Load)
				appendAvailable(&rx, item.Metrics.NetworkReceive)
				appendAvailable(&tx, item.Metrics.NetworkTransmit)
			} else {
				item.Status, item.MonitoringState = "stale", "stale"
				item.Readiness = ReadinessDegraded
				if !prometheusHealthy {
					item.Readiness = ReadinessDegraded
				} else if !prometheusReady {
					item.Readiness = ReadinessMonitoringPending
				}
				item.Reason = "host metrics sample is stale"
				if mode == string(CollectionAgent) {
					item.AgentState = "stale"
				}
				s.agentGone(ctx, &item, mode)
			}
		} else {
			item.Readiness = ReadinessOffline
			item.Reason = "host metrics are unavailable"
			if mode == string(CollectionAgent) {
				item.MonitoringState = "agent_offline"
				item.Reason = "Agent metrics are unavailable"
			} else {
				item.MonitoringState = "host_offline"
			}
			if mode == string(CollectionAgent) {
				item.AgentState = "offline"
			}
		}
		s.decorate(&item, user, places)
		if item.Status == "online" {
			result.Hosts.Online++
		} else {
			result.Hosts.Offline++
		}
		result.Hosts.Items = append(result.Hosts.Items, item)
	}
	result.Metrics = AggregateMetrics{CPU: averageMetric(cpu, now), Memory: averageMetric(memory, now), Disk: averageMetric(disk, now), Load: averageMetric(load, now), NetworkReceive: averageMetric(rx, now), NetworkTransmit: averageMetric(tx, now)}
	if len(items) == 0 {
		result.Availability = Availability{State: "no_hosts", Reason: "no accessible hosts"}
	} else if result.Hosts.Online == 0 && s.Current != nil {
		result.Availability = Availability{State: "degraded", Reason: "all host metrics are unavailable"}
	}
	if s.Prometheus == nil || !prometheusHealthy || !prometheusReady {
		result.Availability = Availability{State: "degraded", Reason: "Prometheus is not ready; host monitoring cannot be marked READY"}
	}
	return result, nil
}

// decorate adds what does not come from the sample. Prices and contract dates
// are the administrator's business; other accounts see the traffic allowance.
func (s *ObservabilityService) decorate(item *HostSummary, user hosts.User, places map[string]HostPlace) {
	if place, ok := places[item.HostID]; ok {
		item.Place = &place
	}
	if s.Plans == nil {
		return
	}
	plan, traffic := s.Plans.Plan(item.HostID)
	if user.Role != "admin" {
		plan.Price, plan.Currency, plan.Cycle, plan.ExpiresAt = 0, "", "", ""
	}
	if plan != (HostPlan{}) {
		item.Plan = &plan
	}
	item.Traffic = traffic
}

func (s *ObservabilityService) Host(ctx context.Context, user hosts.User, hostID string) (HostSummary, error) {
	if s == nil || s.Hosts == nil {
		return HostSummary{}, errors.New("observability host reader is unavailable")
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return HostSummary{}, err
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	mode := collectionMode(host)
	agentState := "not_applicable"
	if mode == string(CollectionAgent) {
		agentState = "offline"
	}
	item := HostSummary{HostID: host.ID, Name: host.Name, Address: host.Address, Status: "offline", MonitoringState: "not_enabled", Readiness: ReadinessOffline, CollectionMode: mode, AgentState: agentState}
	if s.Current == nil {
		item.Reason = "monitoring collector is not configured"
		item.Readiness = ReadinessMonitoringPending
		if mode == string(CollectionAgent) {
			item.AgentState = "unavailable"
		}
		return item, nil
	}
	sample, err := s.Current.Collect(ctx, user, host.ID)
	prometheusHealthy, prometheusReady := s.prometheusState(ctx, nil)
	if err != nil || sample.CapturedAt.IsZero() {
		item.Reason = "host metrics are unavailable"
		if mode == string(CollectionAgent) {
			item.MonitoringState, item.Reason = "agent_offline", "Agent metrics are unavailable"
		} else {
			item.MonitoringState = "host_offline"
		}
		if mode == string(CollectionAgent) {
			item.AgentState = "offline"
		}
		item.Readiness = ReadinessOffline
		return item, nil
	}
	captured := sample.CapturedAt.UTC()
	item.LastSampleAt = &captured
	if !sampleCurrent(sample, now) {
		item.Status, item.MonitoringState = "stale", "stale"
		item.Readiness = ReadinessDegraded
		if !prometheusReady {
			item.Readiness = ReadinessMonitoringPending
		}
		item.Reason = "host metrics sample is stale"
		if mode == string(CollectionAgent) {
			item.AgentState = "stale"
		}
		s.agentGone(ctx, &item, mode)
		return item, nil
	}
	item.Status, item.MonitoringState, item.Metrics = "online", "healthy", metricsFromSample(sample)
	item.Detail = detailFromSample(sample)
	item.Readiness = ReadinessConnected
	if prometheusReady && s.prometheusHasSample(ctx, host.ID, now) {
		item.Readiness = ReadinessReady
	} else if s.Prometheus != nil && !prometheusHealthy {
		item.Readiness, item.MonitoringState = ReadinessDegraded, "degraded"
		item.Reason = "Prometheus is unavailable"
	} else {
		item.Readiness = ReadinessMonitoringPending
		item.Reason = "waiting for the first Prometheus sample"
	}
	if mode == string(CollectionAgent) {
		item.AgentState = "online"
	}
	return item, nil
}

const staleSampleAfter = 5 * time.Minute

// sampleCurrent reports whether a sample still describes the host. An Agent
// that stopped sending heartbeats is offline within a minute; waiting for its
// last sample to age out would show a powered-off host online for minutes.
func sampleCurrent(sample Sample, now time.Time) bool {
	if strings.EqualFold(sample.ConnectionStatus, "offline") {
		return false
	}
	return sampleFresh(sample.CapturedAt.UTC(), now)
}

func sampleFresh(captured, now time.Time) bool {
	if captured.IsZero() {
		return false
	}
	age := now.UTC().Sub(captured.UTC())
	return age >= -time.Minute && age <= staleSampleAfter
}

// prometheusState separates process health from readiness. A healthy but
// still-starting server keeps a connected host in MONITORING_PENDING, while a
// failed health probe makes the host DEGRADED without pretending it is
// offline.
func (s *ObservabilityService) prometheusState(ctx context.Context, target *Availability) (healthy, ready bool) {
	if s == nil || s.Prometheus == nil {
		if target != nil {
			*target = Availability{State: "not_enabled"}
		}
		return false, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.Prometheus.Health(probeCtx); err != nil {
		if target != nil {
			*target = Availability{State: "unavailable", Reason: "Prometheus health check failed"}
		}
		return false, false
	}
	if err := s.Prometheus.Ready(probeCtx); err != nil {
		if target != nil {
			*target = Availability{State: "starting", Reason: "Prometheus is not ready"}
		}
		return true, false
	}
	if target != nil {
		*target = Availability{State: "available"}
	}
	return true, true
}

func (s *ObservabilityService) prometheusHasSample(ctx context.Context, hostID string, now time.Time) bool {
	if s == nil || s.Prometheus == nil {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	point, err := s.Prometheus.Query(probeCtx, MetricHostSampleTime, hostID)
	if err != nil {
		return false
	}
	captured := time.Unix(point.Timestamp, 0).UTC()
	return sampleFresh(captured, now)
}

func (s *ObservabilityService) Trends(ctx context.Context, user hosts.User, hostID, rawRange string) (Trends, error) {
	if s == nil || s.Hosts == nil {
		return Trends{}, errors.New("observability host reader is unavailable")
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Trends{}, err
	}
	rangeValue := ParseHistoryRange(rawRange)
	if strings.TrimSpace(rawRange) != "" && rangeValue.Name != strings.TrimSpace(rawRange) {
		return Trends{}, errors.New("unsupported monitoring range")
	}
	result := Trends{Success: true, HostID: host.ID, Range: rangeValue.Name, Availability: Availability{State: "no_data"}, Points: []TrendPoint{}}
	cacheKey := "trends:" + host.ID + ":" + rangeValue.Name
	if s.Cache != nil {
		if raw, ok := s.Cache.GetTrend(cacheKey); ok {
			var cached Trends
			if json.Unmarshal(raw, &cached) == nil {
				return cached, nil
			}
		}
	}
	if s.Prometheus != nil {
		val, _, _ := s.trendsGroup.Do(cacheKey, func() (any, error) {
			metrics := []MetricName{MetricCPU, MetricMemory, MetricDisk, MetricNetworkReceive, MetricNetworkTransmit}
			type seriesOut struct {
				metric MetricName
				points []TrendPoint
				err    error
			}
			results := make([]seriesOut, len(metrics))
			var wg sync.WaitGroup
			for i, metric := range metrics {
				wg.Add(1)
				go func(idx int, m MetricName) {
					defer wg.Done()
					series, queryErr := s.Prometheus.QueryRange(ctx, m, host.ID, rangeValue.Name)
					if queryErr != nil {
						results[idx] = seriesOut{metric: m, err: queryErr}
						return
					}
					pts := make([]TrendPoint, 0, len(series.Points))
					for _, point := range series.Points {
						pts = append(pts, TrendPoint{CapturedAt: time.Unix(point.Timestamp, 0).UTC(), Metric: string(m), Value: point.Value})
					}
					results[idx] = seriesOut{metric: m, points: pts}
				}(i, metric)
			}
			wg.Wait()

			built := Trends{Success: true, HostID: host.ID, Range: rangeValue.Name, Availability: Availability{State: "no_data"}, Points: []TrendPoint{}}
			for _, item := range results {
				if item.err != nil {
					built.Availability = Availability{State: "unavailable", Reason: "Prometheus trend query failed"}
					if s.Cache != nil {
						if raw, marshalErr := json.Marshal(built); marshalErr == nil {
							s.Cache.SetTrend(cacheKey, raw)
						}
					}
					return built, nil
				}
				built.Points = append(built.Points, item.points...)
			}
			if len(built.Points) > 0 {
				built.Availability = Availability{State: "available"}
			}
			if s.Cache != nil {
				if raw, marshalErr := json.Marshal(built); marshalErr == nil {
					s.Cache.SetTrend(cacheKey, raw)
				}
			}
			return built, nil
		})
		if built, ok := val.(Trends); ok {
			return built, nil
		}
		return result, nil
	}
	// Prometheus is the sole runtime history authority. SQLite history is
	// retained only for migration/fixture compatibility and must never be
	// surfaced as a successful trend in a live panel.
	result.Availability = Availability{State: "unavailable", Reason: "Prometheus trend backend is not configured"}
	if s.Cache != nil {
		if raw, marshalErr := json.Marshal(result); marshalErr == nil {
			s.Cache.SetTrend(cacheKey, raw)
		}
	}
	return result, nil
}

func metricsFromSample(sample Sample) HostMetrics {
	now := sample.CapturedAt.UTC()
	disk := 0.0
	for _, item := range sample.Disk {
		if item.Usage > disk {
			disk = item.Usage
		}
	}
	var rx, tx float64
	for _, item := range sample.Network {
		if !virtualInterface(item.Interface) {
			rx += item.ReceiveRateBytes
			tx += item.TransmitRateBytes
		}
	}
	metrics := HostMetrics{CPU: availableMetric(sample.CPU.Usage, now), Memory: availableMetric(sample.Memory.Usage, now), Load: availableMetric(sample.Load.One, now)}
	if len(sample.Disk) > 0 {
		metrics.Disk = availableMetric(disk, now)
	} else {
		metrics.Disk = unavailableMetric("no disk sample")
	}
	if len(sample.Network) > 0 {
		metrics.NetworkReceive, metrics.NetworkTransmit = availableMetric(rx, now), availableMetric(tx, now)
	} else {
		metrics.NetworkReceive, metrics.NetworkTransmit = unavailableMetric("no network sample"), unavailableMetric("no network sample")
	}
	return metrics
}

func detailFromSample(sample Sample) *HostDetail {
	detail := &HostDetail{OS: sample.OS, OSVersion: sample.OSVersion, Architecture: sample.Architecture, AgentVersion: sample.AgentVersion, CPUCores: sample.CPU.Cores, UptimeSeconds: sample.UptimeSeconds, MemoryUsedBytes: sample.Memory.UsedBytes, MemoryTotalBytes: sample.Memory.TotalBytes}
	if !strings.Contains(strings.ToLower(sample.OS), "windows") {
		detail.Load = []float64{sample.Load.One, sample.Load.Five, sample.Load.Fifteen}
	}
	fullest := -1.0
	for _, disk := range sample.Disk {
		if disk.Usage > fullest {
			fullest = disk.Usage
			detail.DiskMount, detail.DiskUsedBytes, detail.DiskTotalBytes = disk.Mount, disk.UsedBytes, disk.TotalBytes
		}
	}
	for _, item := range sample.Network {
		if !virtualInterface(item.Interface) {
			detail.NetworkReceiveBytes += item.ReceiveBytes
			detail.NetworkTransmitBytes += item.TransmitBytes
		}
	}
	return detail
}

// virtualInterface names the loopback and the bridges and tunnels of container
// runtimes: their traffic stays on the host or crosses a real interface as
// well, so counting it would inflate the host's traffic.
func virtualInterface(name string) bool { return VirtualInterface(name) }

// VirtualInterface reports whether name is a loopback or container-runtime
// interface rather than a real one.
func VirtualInterface(name string) bool {
	value := strings.ToLower(strings.TrimSpace(name))
	if value == "lo" || strings.Contains(value, "loopback") {
		return true
	}
	for _, prefix := range []string{"docker", "br-", "veth", "virbr", "spv", "cni", "flannel", "cali", "kube-", "tunl", "dummy", "nodelocaldns", "vethernet"} {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

func availableMetric(value float64, captured time.Time) MetricValue {
	captured = captured.UTC()
	return MetricValue{Available: true, Value: &value, CapturedAt: &captured}
}
func unavailableMetric(reason string) MetricValue {
	return MetricValue{Available: false, Reason: reason}
}
func appendAvailable(values *[]float64, metric MetricValue) {
	if metric.Available && metric.Value != nil {
		*values = append(*values, *metric.Value)
	}
}
func averageMetric(values []float64, now time.Time) MetricValue {
	if len(values) == 0 {
		return unavailableMetric("no sample")
	}
	var total float64
	for _, value := range values {
		total += value
	}
	average := total / float64(len(values))
	return availableMetric(average, now)
}
func collectionMode(host hosts.Host) string {
	if strings.EqualFold(host.ConnectionMode, "agent") {
		return string(CollectionAgent)
	}
	return string(CollectionDirect)
}

func supportedLinuxOS(raw string) bool {
	value := strings.ToLower(strings.TrimSpace(raw))
	for _, marker := range []string{"linux", "ubuntu", "debian", "centos", "rocky", "alma", "rhel", "red hat", "fedora", "alinux", "alibaba linux", "anolis"} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}

type CollectionMode string

const (
	CollectionAgent  CollectionMode = "agent"
	CollectionDirect CollectionMode = "direct"
)

type Component string

const (
	ComponentPrometheus   Component = "prometheus"
	ComponentNodeExporter Component = "node_exporter"
	ComponentCAdvisor     Component = "cadvisor"
	ComponentGrafana      Component = "grafana"
)

type ComponentState string

const (
	ComponentNotEnabled ComponentState = "not_enabled"
	ComponentInstalling ComponentState = "installing"
	ComponentHealthy    ComponentState = "healthy"
	ComponentOffline    ComponentState = "offline"
	ComponentFailed     ComponentState = "failed"
	ComponentDisabled   ComponentState = "disabled"
)

type ComponentStatus struct {
	HostID    string         `json:"hostId"`
	Component Component      `json:"component"`
	State     ComponentState `json:"state"`
	TaskID    string         `json:"taskId,omitempty"`
	Reason    string         `json:"reason,omitempty"`
}

type PreflightOptions struct {
	Port           int            `json:"port"`
	Mode           CollectionMode `json:"mode"`
	EnableCAdvisor bool           `json:"enableCAdvisor"`
}
type PreflightCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}
type PreflightResult struct {
	Ready    bool             `json:"ready"`
	Status   string           `json:"status"`
	HostID   string           `json:"hostId"`
	Checks   []PreflightCheck `json:"checks"`
	Warnings []string         `json:"warnings"`
	Reason   string           `json:"reason,omitempty"`
}

type DeploymentRunner interface {
	StartMonitoring(context.Context, hosts.User, hosts.Host, Component) (string, error)
}
type MonitoringStopper interface {
	StopMonitoring(context.Context, hosts.User, hosts.Host, Component) error
}
type ComponentStatusStore interface {
	Set(ComponentStatus)
	Get(string, Component) ComponentStatus
}

type MonitoringDeploymentService struct {
	Hosts       HostReader
	Runner      DeploymentRunner
	Registry    ComponentStatusStore
	Targets     *TargetRegistry
	Audit       audit.Recorder
	Environment EnvironmentInspector
}

func NewMonitoringDeploymentService(reader HostReader, runner DeploymentRunner) *MonitoringDeploymentService {
	return &MonitoringDeploymentService{Hosts: reader, Runner: runner, Registry: NewComponentRegistry()}
}

func (s *MonitoringDeploymentService) recordAudit(ctx context.Context, actor hosts.User, action, hostID string, component Component, outcome, message string) {
	if actor.ID == "" {
		return
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, HostID: hostID, Target: string(component), Outcome: outcome, Message: message})
}

func (s *MonitoringDeploymentService) Preflight(ctx context.Context, actor hosts.User, hostID string, options PreflightOptions) (PreflightResult, error) {
	if s == nil || s.Hosts == nil {
		return PreflightResult{}, errors.New("monitoring deployment is unavailable")
	}
	host, err := s.Hosts.AuthorizeHost(actor, hostID)
	if err != nil {
		return PreflightResult{}, err
	}
	result := PreflightResult{Ready: true, Status: "pass", HostID: host.ID, Checks: []PreflightCheck{{Name: "host access", Status: "pass"}, {Name: "supported Linux target", Status: "pass"}, {Name: "managed port validation", Status: "pass"}}}
	if s.Runner == nil {
		result.Ready = false
		result.Status = "blocked"
		result.Checks = append(result.Checks, PreflightCheck{Name: "deployment engine", Status: "blocked", Detail: "the existing Deployment Engine is not configured"})
		result.Reason = "monitoring deployment engine is unavailable"
	}
	if options.Mode != "" && options.Mode != CollectionAgent && options.Mode != CollectionDirect {
		return PreflightResult{}, errors.New("unsupported monitoring collection mode")
	}
	if options.Port == 0 {
		options.Port = 9100
	}
	if options.Port < 1 || options.Port > 65535 {
		return PreflightResult{}, errors.New("monitoring port must be between 1 and 65535")
	}
	mode := options.Mode
	if mode == "" {
		mode = CollectionAgent
	}
	detectedOS := strings.TrimSpace(host.OS)
	if mode == CollectionAgent && s.Environment != nil {
		environment, inspectErr := s.Environment.Inspect(ctx, actor, host)
		if inspectErr != nil {
			result.Ready = false
			result.Status = "blocked"
			result.Checks = append(result.Checks, PreflightCheck{Name: "target environment", Status: "blocked", Detail: "target environment could not be inspected"})
			result.Reason = "target environment inspection failed"
			return result, nil
		}
		if detectedOS == "" {
			detectedOS = strings.TrimSpace(environment.OS)
		}
		if environment.OnlineKnown && !environment.Online {
			result.Ready = false
			result.Status = "blocked"
			result.Checks = append(result.Checks, PreflightCheck{Name: "agent connection", Status: "blocked", Detail: "monitoring Agent is offline"})
			result.Reason = "monitoring requires an online Agent"
		}
		if architecture := strings.ToLower(strings.TrimSpace(environment.Architecture)); architecture != "" && architecture != "amd64" && architecture != "x86_64" && architecture != "arm64" && architecture != "aarch64" {
			result.Ready = false
			result.Status = "blocked"
			result.Checks = append(result.Checks, PreflightCheck{Name: "supported architecture", Status: "blocked", Detail: "only linux-amd64 and linux-arm64 exporters are supported"})
			result.Reason = "target architecture is unsupported"
		} else if strings.TrimSpace(environment.Architecture) == "" {
			result.Status = "warning"
			result.Warnings = append(result.Warnings, "target architecture is not recorded; Deployment Engine must verify it before install")
			result.Checks = append(result.Checks, PreflightCheck{Name: "supported architecture", Status: "warning", Detail: "target architecture is not recorded"})
		}
		if environment.SystemdKnown && !environment.Systemd {
			result.Ready = false
			result.Status = "blocked"
			result.Checks = append(result.Checks, PreflightCheck{Name: "systemd", Status: "blocked", Detail: "systemd is required for the managed exporter service"})
			result.Reason = "target systemd is unavailable"
		} else if !environment.SystemdKnown {
			result.Status = "warning"
			result.Warnings = append(result.Warnings, "systemd capability is not recorded; Deployment Engine must verify it before install")
			result.Checks = append(result.Checks, PreflightCheck{Name: "systemd", Status: "warning", Detail: "systemd capability is not recorded"})
		}
		if environment.DiskBytes > 0 && environment.DiskBytes < 256<<20 {
			result.Ready = false
			result.Status = "blocked"
			result.Checks = append(result.Checks, PreflightCheck{Name: "disk space", Status: "blocked", Detail: "less than 256 MiB free on the target"})
			result.Reason = "target has insufficient free disk space"
		}
		for _, port := range environment.Ports {
			if port == options.Port {
				result.Ready = false
				result.Status = "blocked"
				result.Checks = append(result.Checks, PreflightCheck{Name: "managed port availability", Status: "blocked", Detail: "the exporter port is already in use"})
				result.Reason = "monitoring exporter port is occupied"
				break
			}
		}
		if options.EnableCAdvisor && (!environment.DockerInstalled || !environment.DockerRunning) {
			result.Ready = false
			result.Status = "blocked"
			result.Checks = append(result.Checks, PreflightCheck{Name: "Docker for cAdvisor", Status: "blocked", Detail: "cAdvisor requires a running Docker runtime"})
			result.Reason = "cAdvisor requires Docker"
		}
	}
	if mode == CollectionDirect {
		if err := validateDirectAddress(host.Address); err != nil {
			result.Ready = false
			result.Status = "blocked"
			result.Checks = append(result.Checks, PreflightCheck{Name: "private direct target", Status: "blocked", Detail: err.Error()})
			result.Reason = "direct monitoring requires a private or loopback target address"
		}
	}
	if detectedOS != "" && !supportedLinuxOS(detectedOS) {
		result.Ready = false
		result.Status = "blocked"
		result.Checks[1] = PreflightCheck{Name: "supported Linux target", Status: "blocked", Detail: "target operating system is not Linux"}
		result.Reason = "monitoring exporter currently supports Linux targets only"
	} else if detectedOS == "" {
		result.Status = "warning"
		result.Warnings = append(result.Warnings, "target operating system is not recorded; Deployment Engine must verify it before install")
		result.Checks[1] = PreflightCheck{Name: "supported Linux target", Status: "warning", Detail: "target OS is not recorded"}
	}
	return result, nil
}
func (s *MonitoringDeploymentService) Enable(ctx context.Context, actor hosts.User, hostID string, component Component, options PreflightOptions) (ComponentStatus, error) {
	if actor.Role != "admin" {
		s.recordAudit(ctx, actor, "monitoring.enable", hostID, component, "failed", "administrator permission required")
		return ComponentStatus{}, errors.New("monitoring deployment requires administrator permission")
	}
	if !validComponent(component) {
		s.recordAudit(ctx, actor, "monitoring.enable", hostID, component, "failed", "unsupported monitoring component")
		return ComponentStatus{}, errors.New("unsupported monitoring component")
	}
	preflight, err := s.Preflight(ctx, actor, hostID, options)
	if err != nil {
		s.recordAudit(ctx, actor, "monitoring.enable", hostID, component, "failed", "monitoring preflight failed")
		return ComponentStatus{}, err
	}
	if !preflight.Ready {
		s.recordAudit(ctx, actor, "monitoring.enable", hostID, component, "failed", "monitoring preflight blocked deployment")
		return ComponentStatus{}, errors.New(preflight.Reason)
	}
	if s.Runner == nil {
		s.recordAudit(ctx, actor, "monitoring.enable", hostID, component, "failed", "monitoring deployment engine unavailable")
		return ComponentStatus{}, errors.New("monitoring deployment engine is unavailable")
	}
	host, err := s.Hosts.AuthorizeHost(actor, hostID)
	if err != nil {
		s.recordAudit(ctx, actor, "monitoring.enable", hostID, component, "failed", "host authorization failed")
		return ComponentStatus{}, err
	}
	taskID, err := s.Runner.StartMonitoring(ctx, actor, host, component)
	if err != nil {
		s.recordAudit(ctx, actor, "monitoring.install", hostID, component, "failed", "monitoring deployment task could not start")
		return ComponentStatus{}, err
	}
	if s.Targets != nil && component == ComponentNodeExporter {
		mode := options.Mode
		if mode == "" {
			mode = CollectionAgent
		}
		port := options.Port
		if port == 0 {
			port = 9100
		}
		if err := s.Targets.Register(host, mode, port); err != nil {
			failed := ComponentStatus{HostID: hostID, Component: component, State: ComponentFailed, TaskID: taskID, Reason: "monitoring target registration failed"}
			if s.Registry != nil {
				s.Registry.Set(failed)
			}
			if stopper, ok := s.Runner.(MonitoringStopper); ok {
				_ = stopper.StopMonitoring(ctx, actor, host, component)
			}
			s.recordAudit(ctx, actor, "monitoring.install", hostID, component, "failed", "monitoring target registration failed")
			return ComponentStatus{}, err
		}
	}
	status := ComponentStatus{HostID: hostID, Component: component, State: ComponentInstalling, TaskID: taskID}
	if s.Registry != nil {
		s.Registry.Set(status)
	}
	s.recordAudit(ctx, actor, "monitoring.enable", hostID, component, "success", "monitoring deployment task started")
	s.recordAudit(ctx, actor, "monitoring.install", hostID, component, "success", "monitoring deployment task accepted")
	return status, nil
}
func (s *MonitoringDeploymentService) Disable(ctx context.Context, actor hosts.User, hostID string, component Component) (ComponentStatus, error) {
	if actor.Role != "admin" {
		s.recordAudit(ctx, actor, "monitoring.disable", hostID, component, "failed", "administrator permission required")
		return ComponentStatus{}, errors.New("monitoring deployment requires administrator permission")
	}
	if !validComponent(component) {
		s.recordAudit(ctx, actor, "monitoring.disable", hostID, component, "failed", "unsupported monitoring component")
		return ComponentStatus{}, errors.New("unsupported monitoring component")
	}
	host, err := s.Hosts.AuthorizeHost(actor, hostID)
	if err != nil {
		s.recordAudit(ctx, actor, "monitoring.disable", hostID, component, "failed", "host authorization failed")
		return ComponentStatus{}, err
	}
	if stopper, ok := s.Runner.(MonitoringStopper); ok {
		if err := stopper.StopMonitoring(ctx, actor, host, component); err != nil {
			s.recordAudit(ctx, actor, "monitoring.disable", hostID, component, "failed", "monitoring stop task failed")
			return ComponentStatus{}, err
		}
	}
	if s.Targets != nil && component == ComponentNodeExporter {
		if err := s.Targets.Unregister(hostID); err != nil {
			s.recordAudit(ctx, actor, "monitoring.disable", hostID, component, "failed", "monitoring target removal failed")
			return ComponentStatus{}, err
		}
	}
	status := ComponentStatus{HostID: hostID, Component: component, State: ComponentDisabled, Reason: "target removed from managed discovery"}
	if s.Registry != nil {
		s.Registry.Set(status)
	}
	s.recordAudit(ctx, actor, "monitoring.disable", hostID, component, "success", "monitoring component disabled")
	return status, nil
}
func (s *MonitoringDeploymentService) Status(hostID string, component Component) ComponentStatus {
	if s == nil || s.Registry == nil {
		return ComponentStatus{HostID: hostID, Component: component, State: ComponentNotEnabled}
	}
	return s.Registry.Get(hostID, component)
}

// MarkResult is called by a Deployment Engine callback after the component
// process and its first metric have both been verified. A task returning
// success alone is intentionally not enough to mark monitoring healthy.
func (s *MonitoringDeploymentService) MarkResult(hostID string, component Component, taskID string, healthy bool, reason string) ComponentStatus {
	state := ComponentFailed
	if healthy {
		state = ComponentHealthy
	}
	status := ComponentStatus{HostID: hostID, Component: component, State: state, TaskID: taskID, Reason: reason}
	if s != nil && s.Registry != nil {
		s.Registry.Set(status)
	}
	return status
}

func validComponent(component Component) bool {
	switch component {
	case ComponentPrometheus, ComponentNodeExporter, ComponentCAdvisor, ComponentGrafana:
		return true
	default:
		return false
	}
}

func validateDirectAddress(raw string) error {
	value := strings.TrimSpace(strings.Trim(raw, "[]"))
	if value == "localhost" {
		return nil
	}
	ip := net.ParseIP(value)
	if ip == nil || (!ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()) {
		return errors.New("direct target address must be private, loopback, or link-local")
	}
	return nil
}

type ComponentRegistry struct {
	mu    sync.RWMutex
	items map[string]ComponentStatus
}

func NewComponentRegistry() *ComponentRegistry {
	return &ComponentRegistry{items: map[string]ComponentStatus{}}
}
func (r *ComponentRegistry) Set(status ComponentStatus) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[status.HostID+":"+string(status.Component)] = status
}
func (r *ComponentRegistry) Get(hostID string, component Component) ComponentStatus {
	if r == nil {
		return ComponentStatus{HostID: hostID, Component: component, State: ComponentNotEnabled}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if item, ok := r.items[hostID+":"+string(component)]; ok {
		return item
	}
	return ComponentStatus{HostID: hostID, Component: component, State: ComponentNotEnabled}
}

type SQLiteComponentStore struct {
	DB  *sql.DB
	Now func() time.Time
}

func NewSQLiteComponentStore(db *sql.DB) *SQLiteComponentStore {
	return &SQLiteComponentStore{DB: db, Now: time.Now}
}
func (s *SQLiteComponentStore) Set(status ComponentStatus) {
	if s == nil || s.DB == nil || status.HostID == "" || status.Component == "" {
		return
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	_, _ = s.DB.Exec(`INSERT INTO monitoring_components (host_id,component,state,task_id,reason,updated_at) VALUES (?,?,?,?,?,?) ON CONFLICT(host_id,component) DO UPDATE SET state=excluded.state,task_id=excluded.task_id,reason=excluded.reason,updated_at=excluded.updated_at`, status.HostID, status.Component, status.State, status.TaskID, status.Reason, now.UTC().Format(time.RFC3339Nano))
}
func (s *SQLiteComponentStore) Get(hostID string, component Component) ComponentStatus {
	status := ComponentStatus{HostID: hostID, Component: component, State: ComponentNotEnabled}
	if s == nil || s.DB == nil {
		return status
	}
	var state, taskID, reason string
	if err := s.DB.QueryRow(`SELECT state,task_id,reason FROM monitoring_components WHERE host_id=? AND component=?`, hostID, component).Scan(&state, &taskID, &reason); err != nil {
		return status
	}
	status.State, status.TaskID, status.Reason = ComponentState(state), taskID, reason
	return status
}

type Target struct {
	Targets []string          `json:"targets"`
	Labels  map[string]string `json:"labels"`
}
type TargetRegistry struct {
	path    string
	mu      sync.Mutex
	targets map[string]Target
	now     func() time.Time
}

func NewTargetRegistry(path string) (*TargetRegistry, error) {
	path = filepath.Clean(path)
	if path == "." || !filepath.IsAbs(path) {
		return nil, errors.New("target discovery path must be absolute")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("target discovery path must not be a symlink")
	}
	registry := &TargetRegistry{path: path, targets: map[string]Target{}, now: time.Now}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return registry, nil
	}
	if err != nil {
		return nil, err
	}
	var existing []Target
	if len(data) > 4<<20 || json.Unmarshal(data, &existing) != nil {
		return nil, errors.New("target discovery file is invalid")
	}
	for _, target := range existing {
		hostID := target.Labels["host_id"]
		if hostID == "" || len(hostID) > 128 || len(target.Targets) > 1 {
			return nil, errors.New("target discovery metadata is invalid")
		}
		registry.targets[hostID] = target
	}
	return registry, nil
}
func (r *TargetRegistry) Register(host hosts.Host, mode CollectionMode, port int) error {
	if r == nil {
		return errors.New("target registry unavailable")
	}
	if port < 1 || port > 65535 {
		return errors.New("target port is invalid")
	}
	if mode != CollectionAgent && mode != CollectionDirect {
		return errors.New("target collection mode is invalid")
	}
	if strings.TrimSpace(host.ID) == "" || strings.TrimSpace(host.Address) == "" || len(host.ID) > 128 || len(host.Name) > 200 || len(host.Address) > 255 || strings.ContainsAny(host.ID+host.Name+host.Address, "\r\n\x00") {
		return errors.New("target host identity is invalid")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	endpoints := []string{}
	if mode == CollectionDirect {
		if err := validateDirectAddress(host.Address); err != nil {
			return err
		}
		endpoints = []string{net.JoinHostPort(strings.TrimSpace(host.Address), strconv.Itoa(port))}
	}
	now := time.Now()
	if r.now != nil {
		now = r.now()
	}
	r.targets[host.ID] = Target{Targets: endpoints, Labels: map[string]string{"host_id": host.ID, "host_name": host.Name, "address": host.Address, "exporter_port": strconv.Itoa(port), "enabled": "true", "created_at": now.UTC().Format(time.RFC3339), "last_seen": now.UTC().Format(time.RFC3339), "collection_mode": string(mode), "managed_by": "server-panel"}}
	return r.writeLocked()
}
func (r *TargetRegistry) Unregister(hostID string) error {
	if r == nil {
		return errors.New("target registry unavailable")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.targets, hostID)
	return r.writeLocked()
}
func (r *TargetRegistry) writeLocked() error {
	keys := make([]string, 0, len(r.targets))
	for key := range r.targets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]Target, 0, len(keys))
	for _, key := range keys {
		out = append(out, r.targets[key])
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	temporary := r.path + ".tmp"
	if err := os.WriteFile(temporary, data, 0600); err != nil {
		return err
	}
	return os.Rename(temporary, r.path)
}
