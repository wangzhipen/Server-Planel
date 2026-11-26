// Package dashboard builds server-owned estate aggregates for the production
// overview. It never accepts host IDs from the browser without authorization.
package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
)

type agentReader interface {
	ByHost(context.Context, string) (agent.Record, error)
}

type monitorReader interface {
	Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
}

type transferReader interface {
	List(context.Context, string, transfer.Status) ([]transfer.Task, error)
}

type desktopReader interface {
	Capability(context.Context, hosts.User, string) (remote.Capability, error)
}

type inventoryReader interface {
	List(context.Context, string) ([]inventory.Item, error)
}

type dockerReader interface {
	Snapshot(context.Context, string) (dockerservice.Snapshot, error)
}

type Service struct {
	Hosts     *hosts.AccessResolver
	Agents    agentReader
	Monitor   monitorReader
	Transfers transferReader
	Desktop   desktopReader
	Inventory inventoryReader
	Docker    dockerReader
	Now       func() time.Time
	// MaxRemoteFanout prevents opening one remote connection per host from a
	// dashboard request. Detailed pages refresh the selected host separately.
	MaxRemoteFanout int
}

type Snapshot struct {
	CapturedAt           time.Time         `json:"capturedAt"`
	Hosts                HostAggregate     `json:"hosts"`
	Monitoring           MetricAggregate   `json:"monitoring"`
	Transfers            TransferAggregate `json:"transfers"`
	AgentStatus          StatusAggregate   `json:"agentStatus"`
	TunnelStatus         StatusAggregate   `json:"tunnelStatus"`
	RemoteDesktop        StatusAggregate   `json:"remoteDesktopStatus"`
	RemoteRefreshSkipped bool              `json:"remoteRefreshSkipped"`
	HostDetails          []HostDetail      `json:"hostDetails"`
	RecentTasks          []RecentItem      `json:"recentTasks"`
	RecentAlerts         []RecentItem      `json:"recentAlerts"`
	RecentBackups        []RecentItem      `json:"recentBackups"`
	Health               HealthSummary     `json:"health"`
}

type HealthSummary struct {
	Score        int          `json:"score"`
	Status       string       `json:"status"`
	Risks        []HealthRisk `json:"risks"`
	AISuggestion AISuggestion `json:"aiSuggestion"`
}

type HealthRisk struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type AISuggestion struct {
	Enabled  bool   `json:"enabled"`
	Endpoint string `json:"endpoint"`
	Kind     string `json:"kind"`
	ReadOnly bool   `json:"readOnly"`
}

type HostAggregate struct {
	Total   int `json:"total"`
	Online  int `json:"online"`
	Offline int `json:"offline"`
	Unknown int `json:"unknown"`
	Direct  int `json:"direct"`
	Agent   int `json:"agent"`
	Windows int `json:"windows"`
	Linux   int `json:"linux"`
}

type MetricAggregate struct {
	HostsReporting int     `json:"hostsReporting"`
	CPUUsage       float64 `json:"cpuUsage"`
	MemoryUsage    float64 `json:"memoryUsage"`
	DiskUsage      float64 `json:"diskUsage"`
}

type TransferAggregate struct {
	Total       int `json:"total"`
	Active      int `json:"active"`
	Failed      int `json:"failed"`
	Interrupted int `json:"interrupted"`
}

type StatusAggregate struct {
	Ready       int `json:"ready"`
	Unavailable int `json:"unavailable"`
}

type HostDetail struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Address         string    `json:"address"`
	Mode            string    `json:"mode"`
	OS              string    `json:"os"`
	Status          string    `json:"status"`
	AgentID         string    `json:"agentId"`
	AgentVersion    string    `json:"agentVersion"`
	LastHeartbeat   time.Time `json:"lastHeartbeat,omitempty"`
	Monitoring      string    `json:"monitoring"`
	Tunnel          string    `json:"tunnel"`
	RemoteDesktop   string    `json:"remoteDesktop"`
	Kernel          string    `json:"kernel,omitempty"`
	Uptime          string    `json:"uptime,omitempty"`
	Load            float64   `json:"load,omitempty"`
	Network         float64   `json:"networkBytesPerSecond,omitempty"`
	Docker          string    `json:"docker,omitempty"`
	WebsiteCount    int       `json:"websiteCount,omitempty"`
	DatabaseCount   int       `json:"databaseCount,omitempty"`
	RunningServices int       `json:"runningServices,omitempty"`
}

type RecentItem struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
	At     time.Time `json:"at,omitempty"`
}

func (s *Service) Snapshot(ctx context.Context, user hosts.User) (Snapshot, error) {
	if s == nil || s.Hosts == nil {
		return Snapshot{}, errors.New("dashboard service is not configured")
	}
	items, err := s.Hosts.AccessibleHosts(user)
	if err != nil {
		return Snapshot{}, err
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	result := Snapshot{CapturedAt: now, HostDetails: make([]HostDetail, 0, len(items)), RecentTasks: []RecentItem{}, RecentAlerts: []RecentItem{}, RecentBackups: []RecentItem{}}
	maxRemote := s.MaxRemoteFanout
	if maxRemote <= 0 {
		maxRemote = 32
	}
	allowRemote := len(items) <= maxRemote
	if !allowRemote {
		result.RemoteRefreshSkipped = true
	}
	result.Hosts.Total = len(items)
	// Collect monitoring samples concurrently: done one host at a time, every
	// unreachable host added its full SSH timeout to the dashboard response.
	type collected struct {
		sample monitoring.Sample
		err    error
	}
	samples := make(map[string]collected, len(items))
	if allowRemote && s.Monitor != nil {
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
				sample, collectErr := s.Monitor.Collect(collectCtx, user, hostID)
				cancel()
				mu.Lock()
				samples[hostID] = collected{sample: sample, err: collectErr}
				mu.Unlock()
			}(host.ID)
		}
		wg.Wait()
	}
	// Pre-fetch per-host Agent, Inventory, Docker, and Desktop states
	// concurrently instead of running 4 sequential DB/service calls per host.
	type hostExtras struct {
		agentRec   agent.Record
		agentOK    bool
		inventory  []inventory.Item
		dockerSnap dockerservice.Snapshot
		dockerOK   bool
		desktopCap remote.Capability
		desktopOK  bool
	}
	extras := make([]hostExtras, len(items))
	if len(items) > 0 {
		var ewg sync.WaitGroup
		eslots := make(chan struct{}, 8)
		for idx, h := range items {
			ewg.Add(1)
			go func(i int, host hosts.Host) {
				defer ewg.Done()
				eslots <- struct{}{}
				defer func() { <-eslots }()
				var ex hostExtras
				if host.ConnectionMode == "agent" && s.Agents != nil {
					if rec, err := s.Agents.ByHost(ctx, host.ID); err == nil {
						ex.agentRec = rec
						ex.agentOK = true
					}
				}
				if allowRemote && s.Inventory != nil {
					if inv, err := s.Inventory.List(ctx, host.ID); err == nil {
						ex.inventory = inv
					}
				}
				if allowRemote && s.Docker != nil {
					if snap, err := s.Docker.Snapshot(ctx, host.ID); err == nil {
						ex.dockerSnap = snap
						ex.dockerOK = true
					}
				}
				if allowRemote && s.Desktop != nil {
					capCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
					if capInfo, err := s.Desktop.Capability(capCtx, user, host.ID); err == nil {
						ex.desktopCap = capInfo
						ex.desktopOK = true
					}
					cancel()
				}
				extras[i] = ex
			}(idx, h)
		}
		ewg.Wait()
	}
	for idx, host := range items {
		ex := extras[idx]
		detail := HostDetail{ID: host.ID, Name: host.Name, Address: host.Address, Mode: host.ConnectionMode, OS: host.OS, Status: "offline", Monitoring: "unavailable", Tunnel: "unavailable", RemoteDesktop: "unavailable"}
		if strings.Contains(strings.ToLower(host.OS), "windows") {
			result.Hosts.Windows++
		} else {
			result.Hosts.Linux++
		}
		if host.ConnectionMode == "agent" {
			result.Hosts.Agent++
			if s.Agents != nil {
				if ex.agentOK {
					record := ex.agentRec
					detail.AgentID, detail.AgentVersion, detail.LastHeartbeat = record.AgentID, record.Version, record.LastHeartbeat
					if record.Status == "online" {
						result.Hosts.Online++
						detail.Status, detail.Tunnel = "online", "ready"
						result.AgentStatus.Ready++
						result.TunnelStatus.Ready++
					} else {
						result.Hosts.Offline++
						result.AgentStatus.Unavailable++
						result.TunnelStatus.Unavailable++
					}
				} else {
					result.Hosts.Offline++
					result.AgentStatus.Unavailable++
					result.TunnelStatus.Unavailable++
				}
			}
		} else {
			result.Hosts.Direct++
			result.AgentStatus.Unavailable++
			result.TunnelStatus.Unavailable++
			result.Hosts.Unknown++
			detail.Status, detail.Tunnel = "unknown", "direct"
		}
		if allowRemote && s.Monitor != nil {
			if entry := samples[host.ID]; entry.err == nil {
				sample := entry.sample
				if host.ConnectionMode == "direct" {
					result.Hosts.Unknown--
					result.Hosts.Online++
					detail.Status = "online"
				}
				result.Monitoring.HostsReporting++
				result.Monitoring.CPUUsage += sample.CPU.Usage
				result.Monitoring.MemoryUsage += sample.Memory.Usage
				var disk float64
				for _, value := range sample.Disk {
					if value.Usage > disk {
						disk = value.Usage
					}
				}
				result.Monitoring.DiskUsage += disk
				detail.Monitoring = "ready"
			} else {
				detail.Monitoring = "unavailable"
			}
		}
		if allowRemote && s.Inventory != nil && len(ex.inventory) > 0 {
			applyInventory(&detail, ex.inventory)
		}
		if allowRemote && s.Docker != nil && ex.dockerOK {
			snapshot := ex.dockerSnap
			if snapshot.Host.Installed {
				detail.Docker = snapshot.Host.Status
				if detail.Docker == "" {
					detail.Docker = "installed"
				}
			}
			for _, container := range snapshot.Containers {
				if strings.Contains(strings.ToLower(container.Status), "up") || strings.Contains(strings.ToLower(container.Status), "running") {
					detail.RunningServices++
				}
			}
		}
		if allowRemote && s.Desktop != nil {
			if ex.desktopOK && ex.desktopCap.Supported {
				detail.RemoteDesktop = "ready"
				result.RemoteDesktop.Ready++
			} else {
				detail.RemoteDesktop = "unsupported"
				result.RemoteDesktop.Unavailable++
			}
		} else if host.ConnectionMode == "direct" {
			detail.RemoteDesktop = "unsupported"
			result.RemoteDesktop.Unavailable++
		} else {
			detail.RemoteDesktop = "capability unavailable"
			result.RemoteDesktop.Unavailable++
		}
		result.HostDetails = append(result.HostDetails, detail)
	}
	if result.Monitoring.HostsReporting > 0 {
		count := float64(result.Monitoring.HostsReporting)
		result.Monitoring.CPUUsage /= count
		result.Monitoring.MemoryUsage /= count
		result.Monitoring.DiskUsage /= count
	}
	if s.Transfers != nil {
		items, listErr := s.Transfers.List(ctx, user.ID, "")
		if listErr == nil {
			result.Transfers.Total = len(items)
			for _, item := range items {
				if len(result.RecentTasks) < 10 {
					result.RecentTasks = append(result.RecentTasks, RecentItem{ID: item.ID, Name: "文件传输", Status: string(item.Status), At: item.UpdatedAt})
				}
				switch item.Status {
				case transfer.Queued, transfer.Running, transfer.Paused:
					result.Transfers.Active++
				case transfer.Failed:
					result.Transfers.Failed++
				case transfer.Interrupted:
					result.Transfers.Interrupted++
				}
			}
		}
	}
	applyHealthSummary(&result)
	return result, nil
}

func applyHealthSummary(snapshot *Snapshot) {
	if snapshot == nil {
		return
	}
	snapshot.Health = HealthSummary{Risks: []HealthRisk{}, AISuggestion: AISuggestion{Enabled: true, Endpoint: "/api/v8/ai/diagnostics", Kind: "host", ReadOnly: true}}
	if snapshot.Hosts.Total == 0 {
		snapshot.Health.Score = 0
		snapshot.Health.Status = "unknown"
		snapshot.Health.Risks = append(snapshot.Health.Risks, HealthRisk{Code: "no-hosts", Severity: "info", Message: "当前账号没有可分析的主机"})
		return
	}
	score := 100
	if snapshot.Hosts.Offline > 0 {
		score -= minHealthPenalty(snapshot.Hosts.Offline*20, 50)
		snapshot.Health.Risks = append(snapshot.Health.Risks, HealthRisk{Code: "host-offline", Severity: "high", Message: "存在离线主机"})
	}
	if snapshot.Hosts.Unknown > 0 {
		score -= minHealthPenalty(snapshot.Hosts.Unknown*10, 30)
		snapshot.Health.Risks = append(snapshot.Health.Risks, HealthRisk{Code: "host-unknown", Severity: "medium", Message: "存在没有可用监控信号的主机"})
	}
	for _, threshold := range []struct {
		value         float64
		code, message string
		penalty       int
	}{
		{snapshot.Monitoring.CPUUsage, "cpu-high", "平均 CPU 使用率偏高", 15},
		{snapshot.Monitoring.MemoryUsage, "memory-high", "平均内存使用率偏高", 15},
		{snapshot.Monitoring.DiskUsage, "disk-high", "存在高磁盘使用率", 15},
	} {
		if threshold.value >= 85 {
			score -= threshold.penalty
			severity := "medium"
			if threshold.value >= 95 {
				severity = "high"
			}
			snapshot.Health.Risks = append(snapshot.Health.Risks, HealthRisk{Code: threshold.code, Severity: severity, Message: threshold.message})
		}
	}
	if snapshot.Transfers.Failed > 0 {
		score -= minHealthPenalty(snapshot.Transfers.Failed*5, 15)
		snapshot.Health.Risks = append(snapshot.Health.Risks, HealthRisk{Code: "transfer-failed", Severity: "medium", Message: "存在失败的传输任务"})
	}
	if score < 0 {
		score = 0
	}
	snapshot.Health.Score = score
	switch {
	case score < 50:
		snapshot.Health.Status = "critical"
	case score < 75:
		snapshot.Health.Status = "warning"
	default:
		snapshot.Health.Status = "healthy"
	}
}

func minHealthPenalty(value, maximum int) int {
	if value > maximum {
		return maximum
	}
	return value
}

func applyInventory(detail *HostDetail, items []inventory.Item) {
	if detail == nil {
		return
	}
	for _, item := range items {
		value := strings.TrimSpace(item.Value)
		switch strings.ToLower(strings.TrimSpace(item.Category)) + ":" + strings.ToLower(strings.TrimSpace(item.Key)) {
		case "system:kernel":
			detail.Kernel = value
		case "system:uptime":
			detail.Uptime = value
		case "cpu:load":
			if fields := strings.Fields(value); len(fields) > 0 {
				_, _ = fmt.Sscanf(fields[0], "%f", &detail.Load)
			}
		}
		if strings.EqualFold(item.Category, "network") && detail.Network == 0 {
			var sample struct {
				BytesPerSecond float64 `json:"bytesPerSecond"`
			}
			if json.Unmarshal([]byte(value), &sample) == nil {
				detail.Network = sample.BytesPerSecond
			}
		}
	}
}

// DecodeLatestSample is kept small and strict for callers displaying an Agent
// status card; malformed Agent payloads are treated as unavailable data.
func DecodeLatestSample(raw json.RawMessage) (monitoring.Sample, error) {
	var sample monitoring.Sample
	if len(raw) == 0 || !json.Valid(raw) {
		return sample, errors.New("latest agent sample is unavailable")
	}
	if err := json.Unmarshal(raw, &sample); err != nil {
		return monitoring.Sample{}, err
	}
	return sample, nil
}
