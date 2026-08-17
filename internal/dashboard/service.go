// Package dashboard builds server-owned estate aggregates for the production
// overview. It never accepts host IDs from the browser without authorization.
package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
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

type Service struct {
	Hosts     *hosts.AccessResolver
	Agents    agentReader
	Monitor   monitorReader
	Transfers transferReader
	Desktop   desktopReader
	Now       func() time.Time
}

type Snapshot struct {
	CapturedAt    time.Time         `json:"capturedAt"`
	Hosts         HostAggregate     `json:"hosts"`
	Monitoring    MetricAggregate   `json:"monitoring"`
	Transfers     TransferAggregate `json:"transfers"`
	AgentStatus   StatusAggregate   `json:"agentStatus"`
	TunnelStatus  StatusAggregate   `json:"tunnelStatus"`
	RemoteDesktop StatusAggregate   `json:"remoteDesktopStatus"`
	HostDetails   []HostDetail      `json:"hostDetails"`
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
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Address       string    `json:"address"`
	Mode          string    `json:"mode"`
	OS            string    `json:"os"`
	Status        string    `json:"status"`
	AgentID       string    `json:"agentId"`
	AgentVersion  string    `json:"agentVersion"`
	LastHeartbeat time.Time `json:"lastHeartbeat,omitempty"`
	Monitoring    string    `json:"monitoring"`
	Tunnel        string    `json:"tunnel"`
	RemoteDesktop string    `json:"remoteDesktop"`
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
	result := Snapshot{CapturedAt: now, HostDetails: make([]HostDetail, 0, len(items))}
	result.Hosts.Total = len(items)
	for _, host := range items {
		detail := HostDetail{ID: host.ID, Name: host.Name, Address: host.Address, Mode: host.ConnectionMode, OS: host.OS, Status: "offline", Monitoring: "unavailable", Tunnel: "unavailable", RemoteDesktop: "unavailable"}
		if strings.Contains(strings.ToLower(host.OS), "windows") {
			result.Hosts.Windows++
		} else {
			result.Hosts.Linux++
		}
		if host.ConnectionMode == "agent" {
			result.Hosts.Agent++
			if s.Agents != nil {
				if record, readErr := s.Agents.ByHost(ctx, host.ID); readErr == nil {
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
		if s.Monitor != nil {
			if sample, collectErr := s.Monitor.Collect(ctx, user, host.ID); collectErr == nil {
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
		if s.Desktop != nil {
			if capability, capabilityErr := s.Desktop.Capability(ctx, user, host.ID); capabilityErr == nil && capability.Supported {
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
	return result, nil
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
