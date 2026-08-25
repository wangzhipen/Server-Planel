// Package agent exposes the V8 read model for Agent identity, software
// discovery, and service capabilities. It reuses the existing Host access
// resolver and Agent inventory persistence; no new transport is introduced.
package agent

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	agentmodel "github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

type HostAccess interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type AgentReader interface {
	ByHost(context.Context, string) (agentmodel.Record, error)
}

type InventoryReader interface {
	List(context.Context, string) ([]inventory.Item, error)
}

type Service struct {
	access    HostAccess
	agents    AgentReader
	inventory InventoryReader
}

type AgentStatus struct {
	AgentID       string   `json:"agentId"`
	Version       string   `json:"version"`
	Status        string   `json:"status"`
	LastHeartbeat string   `json:"lastHeartbeat,omitempty"`
	Capabilities  []string `json:"capabilities,omitempty"`
}

type SystemInfo struct {
	Hostname     string            `json:"hostname"`
	OS           string            `json:"os"`
	OSVersion    string            `json:"osVersion"`
	Kernel       string            `json:"kernel"`
	Architecture string            `json:"architecture"`
	IPs          []string          `json:"ips,omitempty"`
	CPUModel     string            `json:"cpuModel,omitempty"`
	Memory       map[string]string `json:"memory,omitempty"`
	Disks        []map[string]any  `json:"disks,omitempty"`
	Network      []map[string]any  `json:"network,omitempty"`
}

type SoftwareCapability struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Status    string `json:"status"`
}

type ServiceCapability struct {
	Name                   string `json:"name"`
	Status                 string `json:"status"`
	CanViewLogs            bool   `json:"canViewLogs"`
	CanRestart             bool   `json:"canRestart"`
	RestartRequiresConfirm bool   `json:"restartRequiresConfirmation"`
}

type Capabilities struct {
	HostID   string               `json:"hostId"`
	Agent    AgentStatus          `json:"agent"`
	System   SystemInfo           `json:"system"`
	Software []SoftwareCapability `json:"software"`
	Services []ServiceCapability  `json:"services"`
}

func NewService(access HostAccess, agents AgentReader, inventoryReader InventoryReader) *Service {
	return &Service{access: access, agents: agents, inventory: inventoryReader}
}

func (s *Service) Capabilities(ctx context.Context, actor hosts.User, hostID string) (Capabilities, error) {
	if s == nil || s.access == nil || strings.TrimSpace(hostID) == "" {
		return Capabilities{}, hosts.ErrDenied
	}
	if _, err := s.access.AuthorizeHost(actor, hostID); err != nil {
		return Capabilities{}, err
	}
	result := Capabilities{HostID: hostID, Software: []SoftwareCapability{}, Services: []ServiceCapability{}}
	if s.agents != nil {
		record, err := s.agents.ByHost(ctx, hostID)
		if err == nil {
			result.Agent = AgentStatus{AgentID: record.AgentID, Version: record.Version, Status: record.Status, Capabilities: append([]string(nil), record.Identity.Capabilities...)}
			if !record.LastHeartbeat.IsZero() {
				result.Agent.LastHeartbeat = record.LastHeartbeat.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
			}
			result.System = SystemInfo{Hostname: record.Identity.Hostname, OS: record.Identity.OS, OSVersion: record.Identity.OSVersion, Kernel: record.Identity.Kernel, Architecture: record.Identity.Architecture}
			for _, ip := range record.Identity.IPs {
				if strings.TrimSpace(ip.Address) != "" {
					result.System.IPs = append(result.System.IPs, ip.Address)
				}
			}
		}
	}
	if s.inventory != nil {
		items, err := s.inventory.List(ctx, hostID)
		if err != nil {
			return Capabilities{}, err
		}
		result.Software, result.Services = inventoryCapabilities(items)
		applySystemInventory(&result.System, items)
	}
	return result, nil
}

func applySystemInventory(system *SystemInfo, items []inventory.Item) {
	if system == nil {
		return
	}
	system.Memory = map[string]string{}
	system.Disks = []map[string]any{}
	system.Network = []map[string]any{}
	for _, item := range items {
		category, key := strings.ToLower(strings.TrimSpace(item.Category)), strings.TrimSpace(item.Key)
		value := strings.TrimSpace(item.Value)
		switch category {
		case "cpu":
			if strings.EqualFold(key, "model") {
				system.CPUModel = value
			}
		case "memory":
			system.Memory[key] = value
		case "disk":
			var disk map[string]any
			if json.Unmarshal([]byte(value), &disk) == nil {
				system.Disks = append(system.Disks, disk)
			}
		case "network":
			var network map[string]any
			if json.Unmarshal([]byte(value), &network) == nil {
				network["key"] = key
				system.Network = append(system.Network, network)
			} else if value != "" {
				system.Network = append(system.Network, map[string]any{"key": key, "value": value})
			}
		}
	}
	if len(system.Memory) == 0 {
		system.Memory = nil
	}
	if len(system.Disks) == 0 {
		system.Disks = nil
	}
	if len(system.Network) == 0 {
		system.Network = nil
	}
}

func inventoryCapabilities(items []inventory.Item) ([]SoftwareCapability, []ServiceCapability) {
	software := make([]SoftwareCapability, 0)
	services := make([]ServiceCapability, 0)
	for _, item := range items {
		name := strings.TrimSpace(item.Key)
		if name == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(item.Category)) {
		case "software":
			var value struct {
				Installed bool   `json:"installed"`
				Status    string `json:"status"`
			}
			if json.Unmarshal([]byte(item.Value), &value) != nil {
				value.Installed = strings.EqualFold(strings.TrimSpace(item.Value), "installed")
				value.Status = strings.TrimSpace(item.Value)
			}
			if value.Status == "" {
				if value.Installed {
					value.Status = "installed"
				} else {
					value.Status = "unavailable"
				}
			}
			software = append(software, SoftwareCapability{Name: name, Installed: value.Installed, Status: value.Status})
		case "service":
			services = append(services, ServiceCapability{Name: name, Status: strings.TrimSpace(item.Value), CanViewLogs: true, CanRestart: true, RestartRequiresConfirm: true})
		}
	}
	sort.Slice(software, func(i, j int) bool { return software[i].Name < software[j].Name })
	sort.Slice(services, func(i, j int) bool { return services[i].Name < services[j].Name })
	return software, services
}
