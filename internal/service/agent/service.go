// Package agent exposes the V8 read model for Agent identity, software
// discovery, and service capabilities. It reuses the existing Host access
// resolver and Agent inventory persistence; no new transport is introduced.
package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	agentmodel "github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	softwareservice "github.com/dapenginfo/server-panel-v4/internal/software"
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

type OperationsRunner interface {
	Run(context.Context, hosts.User, string, protocol.OperationRequest) (hostoperations.Result, error)
}

type MonitoringCollector interface {
	Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
}

type SoftwareInventoryReader interface {
	Installed(context.Context, hosts.User, string) ([]softwareservice.Installation, error)
}

type Options struct {
	Operations         OperationsRunner
	Monitor            MonitoringCollector
	Software           SoftwareInventoryReader
	Audit              audit.Recorder
	DirectCapabilities []string
	DirectFileAccess   interface{ Available(hostID string) bool }
}

type Service struct {
	access             HostAccess
	agents             AgentReader
	inventory          InventoryReader
	operations         OperationsRunner
	monitor            MonitoringCollector
	software           SoftwareInventoryReader
	audit              audit.Recorder
	directCapabilities map[string]struct{}
	directFileAccess   interface{ Available(hostID string) bool }
	probes             *probeCache
}

// directProbeKey changes whenever the host's connection target changes, so an
// edited host never answers from the previous target's probe.
func directProbeKey(kind string, host hosts.Host) string {
	return kind + "|" + host.ID + "|" + host.Address + "|" + strconv.Itoa(host.SSHPort)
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
	// Privilege reports a Direct SSH account's rights: root, sudo or none.
	Privilege string `json:"privilege,omitempty"`
}

type SoftwareCapability struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Status    string `json:"status"`
	Version   string `json:"version"`
	Source    string `json:"source"`
}

type ServiceCapability struct {
	Name                   string `json:"name"`
	Status                 string `json:"status"`
	CanViewLogs            bool   `json:"canViewLogs"`
	CanStart               bool   `json:"canStart"`
	CanStop                bool   `json:"canStop"`
	CanRestart             bool   `json:"canRestart"`
	CanReload              bool   `json:"canReload"`
	CanEnable              bool   `json:"canEnable"`
	CanDisable             bool   `json:"canDisable"`
	RestartRequiresConfirm bool   `json:"restartRequiresConfirmation"`
	// ManagementPolicy explains the action flags: "managed" (lifecycle
	// allowed), "protected" (never mutable from the panel) or "view-only".
	ManagementPolicy string `json:"managementPolicy"`
}

type Capabilities struct {
	HostID           string               `json:"hostId"`
	Agent            AgentStatus          `json:"agent"`
	System           SystemInfo           `json:"system"`
	Software         []SoftwareCapability `json:"software"`
	Services         []ServiceCapability  `json:"services"`
	CapabilityMatrix []Capability         `json:"capabilityMatrix"`
}

type Capability struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Source string `json:"source"`
	Reason string `json:"reason,omitempty"`
}

func NewService(access HostAccess, agents AgentReader, inventoryReader InventoryReader, options ...Options) *Service {
	service := &Service{access: access, agents: agents, inventory: inventoryReader, directCapabilities: map[string]struct{}{}, probes: newProbeCache()}
	if len(options) > 0 {
		service.operations, service.monitor, service.software, service.audit = options[0].Operations, options[0].Monitor, options[0].Software, options[0].Audit
		service.directFileAccess = options[0].DirectFileAccess
		for _, capability := range options[0].DirectCapabilities {
			capability = strings.ToLower(strings.TrimSpace(capability))
			if capability != "" {
				service.directCapabilities[capability] = struct{}{}
			}
		}
	}
	return service
}

func (s *Service) Capabilities(ctx context.Context, actor hosts.User, hostID string) (Capabilities, error) {
	if s == nil || s.access == nil || strings.TrimSpace(hostID) == "" {
		return Capabilities{}, hosts.ErrDenied
	}
	host, err := s.access.AuthorizeHost(actor, hostID)
	if err != nil {
		return Capabilities{}, err
	}
	result := Capabilities{HostID: hostID, Software: []SoftwareCapability{}, Services: []ServiceCapability{}}
	isDirect := strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct")
	loadSoftware := func(probeCtx context.Context) (any, error) {
		return s.software.Installed(probeCtx, actor, hostID)
	}
	if isDirect {
		// A direct host has no Agent heartbeat to describe. Probe the same
		// read-only overview operation used by the workspace so a successful
		// capabilities request also proves the configured SSH credential and
		// host key are usable.
		if s.software != nil {
			// Run the package inventory over SSH alongside the monitoring
			// sample instead of after it; the cache hands the result to the
			// read further down.
			go func() { _, _ = s.probes.get(ctx, directProbeKey("software", host), loadSoftware) }()
		}
		if s.monitor == nil && s.operations == nil {
			return Capabilities{}, hostoperations.ErrUnavailable
		}
		if s.monitor != nil {
			cached, monitorErr := s.probes.get(ctx, directProbeKey("monitor", host), func(probeCtx context.Context) (any, error) {
				return s.monitor.Collect(probeCtx, actor, hostID)
			})
			if monitorErr != nil {
				return Capabilities{}, monitorErr
			}
			sample := cached.(monitoring.Sample)
			result.System = systemFromMonitoringSample(sample, host)
			if !sample.CapturedAt.IsZero() {
				result.Agent.LastHeartbeat = sample.CapturedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
			}
		} else {
			if _, err := s.operations.Run(ctx, actor, hostID, protocol.OperationRequest{Area: "overview", Action: "get"}); err != nil {
				return Capabilities{}, err
			}
			result.System = SystemInfo{Hostname: host.Name, OS: host.OS, IPs: []string{host.Address}}
		}
		result.Agent.Status = "online"
		result.Agent.Version = "direct"
	}
	if s.agents != nil {
		record, err := s.agents.ByHost(ctx, hostID)
		if err != nil {
			// Direct SSH hosts are valid without an enrolled Agent. Their
			// operational capabilities are served by OperationsRunner; an
			// absent Agent record must not turn the V8 capabilities read model
			// into a 500 response.
			if !errors.Is(err, sql.ErrNoRows) || !strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") {
				return Capabilities{}, err
			}
		} else {
			result.Agent = AgentStatus{AgentID: record.AgentID, Version: record.Version, Status: record.Status, Capabilities: NormalizeCapabilities(record.Identity.Capabilities)}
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
		storedSoftware, storedServices := inventoryCapabilities(items)
		if len(storedSoftware) > 0 || len(result.Software) == 0 {
			result.Software = storedSoftware
		}
		result.Services = storedServices
		applySystemInventory(&result.System, items)
	}
	if isDirect && s.software != nil && len(result.Software) == 0 {
		// Direct hosts do not have Agent inventory rows. Use the existing
		// read-only software inventory executor so the V8 software page still
		// reports real package/service presence instead of an empty list.
		installed, inventoryErr := s.probes.get(ctx, directProbeKey("software", host), loadSoftware)
		if inventoryErr == nil {
			result.Software = softwareCapabilities(installed.([]softwareservice.Installation))
		}
	}
	directCapabilities := s.directCapabilities
	filesAvailable := isDirect && s.directFileAccess != nil && s.directFileAccess.Available(host.ID)
	if filesAvailable {
		directCapabilities = make(map[string]struct{}, len(s.directCapabilities)+1)
		for name := range s.directCapabilities {
			directCapabilities[name] = struct{}{}
		}
		directCapabilities["files"] = struct{}{}
	}
	result.CapabilityMatrix = buildCapabilityMatrix(host, result.Agent, directCapabilities)
	if isDirect && s.directFileAccess != nil && !filesAvailable {
		for index := range result.CapabilityMatrix {
			if result.CapabilityMatrix[index].Name == "files" {
				result.CapabilityMatrix[index].Status = "NOT_SUPPORTED"
				result.CapabilityMatrix[index].Reason = "server-owned Direct SFTP roots are not configured"
			}
		}
	}
	return result, nil
}

var capabilityNames = []string{
	"monitoring", "terminal", "files", "inventory", "transfers", "services", "processes", "ports",
	"network", "software", "cron", "docker", "compose", "websites", "databases",
	"applications", "backup", "restore", "monitoring-deployment",
}

func buildCapabilityMatrix(host hosts.Host, agent AgentStatus, direct map[string]struct{}) []Capability {
	result := make([]Capability, 0, len(capabilityNames))
	if !host.Enabled {
		for _, name := range capabilityNames {
			result = append(result, Capability{Name: name, Status: "NOT_SUPPORTED", Source: "host", Reason: "host is disabled"})
		}
		return result
	}
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") {
		available := map[string]struct{}{}
		for _, value := range agent.Capabilities {
			available[strings.ToLower(strings.TrimSpace(value))] = struct{}{}
		}
		for _, name := range capabilityNames {
			status, reason := "NOT_SUPPORTED", "agent did not advertise this capability"
			if agent.Status != "online" {
				status, reason = "REQUIRES_AGENT", "agent is not online"
			} else if capabilityAdvertised(available, name) {
				status, reason = "SUPPORTED", "agent capability advertised"
			}
			result = append(result, Capability{Name: name, Status: status, Source: "agent", Reason: reason})
		}
		return result
	}
	for _, name := range capabilityNames {
		status, reason := "REQUIRES_DIRECT_SSH", "direct SSH executor is not configured for this capability"
		if _, ok := direct[strings.ToLower(name)]; ok {
			status, reason = "SUPPORTED", "direct executor is configured"
		}
		result = append(result, Capability{Name: name, Status: status, Source: "direct-ssh", Reason: reason})
	}
	return result
}

func capabilityAdvertised(values map[string]struct{}, name string) bool {
	aliases := map[string][]string{
		"monitoring": {"monitoring", "monitor.realtime"},
		"terminal":   {"terminal", "terminal.open"},
		"files":      {"files", "files.list", "files.read", "files.write"},
		"inventory":  {"inventory", "system.info"},
		"transfers":  {"transfers", "transfer"},
		"services":   {"services", "systemd", "service.list"},
		"processes":  {"processes", "process.list"},
		// The Linux Agent serves listening ports from its network area and
		// advertised only "network" (audit 2026-12-05: ports read fine but
		// the matrix said NOT_SUPPORTED).
		"ports":                 {"ports", "network.ports", "network"},
		"network":               {"network", "network.status"},
		"software":              {"software", "software.list", "inventory"},
		"cron":                  {"cron", "cron.read"},
		"websites":              {"websites", "website", "website.read"},
		"docker":                {"docker", "docker_management", "docker.read"},
		"compose":               {"compose", "docker.compose", "docker_compose"},
		"databases":             {"databases", "database", "database_management", "database.read"},
		"backup":                {"backup"},
		"restore":               {"restore", "backup.restore"},
		"applications":          {"applications", "apps"},
		"monitoring-deployment": {"monitoring-deployment", "monitoring_deployment"},
	}
	for _, value := range aliases[name] {
		if _, ok := values[value]; ok {
			return true
		}
	}
	return false
}

func softwareCapabilities(items []softwareservice.Installation) []SoftwareCapability {
	result := make([]SoftwareCapability, 0, len(items))
	for _, item := range items {
		name := strings.TrimSpace(item.ID)
		if name == "" {
			name = strings.TrimSpace(item.Name)
		}
		if name == "" {
			continue
		}
		status := strings.TrimSpace(item.ServiceStatus)
		if status == "" {
			if item.Installed {
				status = "installed"
			} else if item.Available {
				status = "absent"
			} else {
				status = "unavailable"
			}
		}
		source := strings.TrimSpace(item.Source)
		if source == "" {
			source = "direct"
		}
		result = append(result, SoftwareCapability{Name: name, Installed: item.Installed, Status: status, Version: strings.TrimSpace(item.Version), Source: source})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func systemFromMonitoringSample(sample monitoring.Sample, host hosts.Host) SystemInfo {
	hostname := strings.TrimSpace(sample.Hostname)
	if hostname == "" {
		hostname = host.Name
	}
	osName := strings.TrimSpace(sample.OS)
	if osName == "" {
		osName = host.OS
	}
	ips := make([]string, 0, len(sample.Network)+1)
	loopbackIPs := make([]string, 0)
	for _, network := range sample.Network {
		for _, address := range network.Addresses {
			if parsed := net.ParseIP(strings.TrimSpace(strings.SplitN(address, "/", 2)[0])); parsed != nil && parsed.IsLoopback() {
				loopbackIPs = append(loopbackIPs, address)
				continue
			}
			ips = append(ips, address)
		}
	}
	if len(ips) == 0 {
		ips = append(ips, loopbackIPs...)
	}
	if len(ips) == 0 && strings.TrimSpace(host.Address) != "" {
		ips = append(ips, host.Address)
	}
	configuredAddress := strings.TrimSpace(host.Address)
	if configuredAddress != "" {
		for index, address := range ips {
			if strings.EqualFold(strings.TrimSpace(strings.SplitN(address, "/", 2)[0]), configuredAddress) {
				if index > 0 {
					ips = append([]string{address}, append(ips[:index], ips[index+1:]...)...)
				}
				break
			}
		}
	}
	memory := map[string]string{}
	if sample.Memory.TotalBytes > 0 {
		memory["total"] = formatBytes(sample.Memory.TotalBytes)
		memory["used"] = formatBytes(sample.Memory.UsedBytes)
		memory["available"] = formatBytes(sample.Memory.AvailableBytes)
		memory["usage"] = fmt.Sprintf("%.1f%%", sample.Memory.Usage)
		// Same raw keys as Agent inventory so every page reads one shape.
		memory["total_bytes"] = strconv.FormatInt(sample.Memory.TotalBytes, 10)
		memory["used_bytes"] = strconv.FormatInt(sample.Memory.UsedBytes, 10)
		memory["available_bytes"] = strconv.FormatInt(sample.Memory.AvailableBytes, 10)
	}
	disks := make([]map[string]any, 0, len(sample.Disk))
	for _, disk := range sample.Disk {
		// The Agent inventory keys (mount, device) plus mountpoint for older readers.
		disks = append(disks, map[string]any{
			"filesystem": disk.Filesystem,
			"device":     disk.Filesystem,
			"mount":      disk.Mount,
			"mountpoint": disk.Mount,
			"totalBytes": disk.TotalBytes,
			"usedBytes":  disk.UsedBytes,
			"freeBytes":  disk.FreeBytes,
			"usage":      disk.Usage,
		})
	}
	network := make([]map[string]any, 0, len(sample.Network))
	for _, item := range sample.Network {
		network = append(network, map[string]any{
			"key":           "interface:" + item.Interface,
			"name":          item.Interface,
			"interface":     item.Interface,
			"addresses":     item.Addresses,
			"receiveBytes":  item.ReceiveBytes,
			"transmitBytes": item.TransmitBytes,
		})
	}
	// "(N cores)" is how the overview reads the core count; never usage.
	cpuModel := strings.TrimSpace(sample.CPUModel)
	if sample.CPU.Cores > 0 {
		cpuModel = strings.TrimSpace(fmt.Sprintf("%s (%d cores)", cpuModel, sample.CPU.Cores))
	}
	return SystemInfo{
		Hostname: hostname, OS: osName, OSVersion: sample.OSVersion, Kernel: sample.Kernel,
		Architecture: sample.Architecture, IPs: ips, CPUModel: cpuModel,
		Memory: memory, Disks: disks, Network: network, Privilege: sample.Privilege,
	}
}

func formatBytes(value int64) string {
	if value < 0 {
		value = 0
	}
	const unit = int64(1024)
	if value >= unit*unit*unit {
		return fmt.Sprintf("%.1f GiB", float64(value)/float64(unit*unit*unit))
	}
	if value >= unit*unit {
		return fmt.Sprintf("%.1f MiB", float64(value)/float64(unit*unit))
	}
	if value >= unit {
		return fmt.Sprintf("%.1f KiB", float64(value)/float64(unit))
	}
	return strconv.FormatInt(value, 10) + " B"
}

func (s *Service) ListServices(ctx context.Context, actor hosts.User, hostID string) ([]ServiceCapability, error) {
	if err := s.authorize(actor, hostID); err != nil {
		return nil, err
	}
	if s.operations != nil {
		result, err := s.operations.Run(ctx, actor, hostID, protocol.OperationRequest{Area: "services", Action: "list"})
		if err != nil {
			return nil, err
		}
		services := parseServiceOutput(result.Output)
		if len(services) > 0 {
			rememberServices(hostID, services)
			return applyServicePermissions(actor, services), nil
		}
	}
	_, services := s.inventoryServices(ctx, hostID)
	return applyServicePermissions(actor, services), nil
}

// NormalizeCapabilities preserves the Agent's legacy capability names and
// adds the stable business-level names consumed by V8 clients. The mapping is
// deliberately closed: a capability is advertised only when its existing
// Agent operation family is present.
func NormalizeCapabilities(values []string) []string {
	aliases := map[string][]string{
		"inventory":           {"system.info", "software.list"},
		"monitoring":          {"monitor.realtime", "monitor.history"},
		"files":               {"files.list", "files.read", "files.write", "files.upload", "files.download"},
		"terminal":            {"terminal.open", "terminal.resize"},
		"docker_management":   {"docker.read", "docker.container.manage", "docker.image.read", "docker.network.read", "docker.volume.read"},
		"docker_compose":      {"docker.compose"},
		"systemd":             {"service.list", "service.status", "service.logs", "service.start", "service.stop", "service.restart", "service.reload", "service.enable", "service.disable"},
		"database_management": {"database.read", "database.manage"},
	}
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	appendValue := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		key := strings.ToLower(value)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		result = append(result, value)
	}
	for _, value := range values {
		appendValue(value)
		for _, alias := range aliases[strings.ToLower(strings.TrimSpace(value))] {
			appendValue(alias)
		}
	}
	sort.SliceStable(result, func(i, j int) bool { return strings.ToLower(result[i]) < strings.ToLower(result[j]) })
	return result
}

func applyServicePermissions(actor hosts.User, services []ServiceCapability) []ServiceCapability {
	if actor.Role == "admin" {
		return services
	}
	for index := range services {
		services[index].CanStart = false
		services[index].CanStop = false
		services[index].CanRestart = false
		services[index].CanReload = false
		services[index].CanEnable = false
		services[index].CanDisable = false
		services[index].RestartRequiresConfirm = false
	}
	return services
}

func (s *Service) ServiceLogs(ctx context.Context, actor hosts.User, hostID, serviceName string) ([]string, error) {
	if err := s.authorize(actor, hostID); err != nil {
		return nil, err
	}
	if !safeServiceName(serviceName) || s.operations == nil {
		return nil, hostoperations.ErrUnavailable
	}
	result, err := s.operations.Run(ctx, actor, hostID, protocol.OperationRequest{Area: "services", Action: "logs", Name: serviceName})
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(result.Output, "\r\n", "\n"), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return []string{}, nil
	}
	if len(lines) > 500 {
		lines = lines[len(lines)-500:]
	}
	return lines, nil
}

func (s *Service) RestartService(ctx context.Context, actor hosts.User, hostID, serviceName string, confirm bool) error {
	return s.ServiceAction(ctx, actor, hostID, serviceName, "restart", confirm)
}

// ServiceAction is the single V8 mutation seam for the allowlisted service
// lifecycle actions. Authorization, confirmation, the existing Operations
// vocabulary, and audit recording remain centralized here.
// ServiceActionReport is what one start/stop/restart did: the command's own
// output, the service's state right after it, and on failure its last log
// lines, so the page can say what happened without opening a terminal.
type ServiceActionReport struct {
	OK         bool     `json:"ok"`
	Error      string   `json:"error,omitempty"`
	Output     string   `json:"output,omitempty"`
	State      string   `json:"state,omitempty"`
	SubState   string   `json:"subState,omitempty"`
	Status     string   `json:"status,omitempty"`
	Logs       []string `json:"logs,omitempty"`
	DurationMS int64    `json:"durationMs"`
}

// ServiceActionWithReport runs the action like ServiceAction and then reads
// the service's status (and its recent logs when the action failed or the
// service is not where the action should have left it).
func (s *Service) ServiceActionWithReport(ctx context.Context, actor hosts.User, hostID, serviceName, action string, confirm bool) (ServiceActionReport, error) {
	started := time.Now()
	output, err := s.serviceAction(ctx, actor, hostID, serviceName, action, confirm)
	report := ServiceActionReport{OK: err == nil, Output: strings.TrimSpace(output), DurationMS: time.Since(started).Milliseconds()}
	if err != nil {
		if errors.Is(err, hosts.ErrDenied) || errors.Is(err, hostoperations.ErrInvalidRequest) || errors.Is(err, hostoperations.ErrConfirmation) || errors.Is(err, hostoperations.ErrUnavailable) {
			return report, err
		}
		report.Error = err.Error()
	}
	statusCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	status, _ := s.operations.Run(statusCtx, actor, hostID, protocol.OperationRequest{Area: "services", Action: "status", Name: serviceName})
	report.Status = clipLines(status.Output, 24)
	report.State, report.SubState = serviceStateFrom(status.Output)
	action = strings.ToLower(strings.TrimSpace(action))
	expected := map[string]string{"start": "active", "restart": "active", "reload": "active", "stop": "inactive"}[action]
	if report.OK && expected != "" && report.State != "" && report.State != expected && !(expected == "inactive" && report.State == "failed") {
		report.OK = false
		report.Error = "service is " + report.State + " after " + action
	}
	if !report.OK {
		logs, _ := s.operations.Run(statusCtx, actor, hostID, protocol.OperationRequest{Area: "services", Action: "logs", Name: serviceName})
		lines := strings.Split(strings.TrimSpace(logs.Output), "\n")
		if len(lines) > 30 {
			lines = lines[len(lines)-30:]
		}
		if len(lines) > 0 && lines[0] != "" {
			report.Logs = lines
		}
	}
	report.DurationMS = time.Since(started).Milliseconds()
	return report, nil
}

// serviceStateFrom reads "Active: active (running) since …" (systemd) or
// "Status : Running" (Windows) into a state and sub-state.
func serviceStateFrom(output string) (string, string) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "Active:"); ok {
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				return "", ""
			}
			sub := ""
			if len(fields) > 1 {
				sub = strings.Trim(fields[1], "()")
			}
			return fields[0], sub
		}
		if strings.HasPrefix(line, "Status") && strings.Contains(line, ":") {
			value := strings.ToLower(strings.TrimSpace(line[strings.Index(line, ":")+1:]))
			switch value {
			case "running":
				return "active", "running"
			case "stopped":
				return "inactive", "dead"
			}
			return value, ""
		}
	}
	return "", ""
}

func clipLines(text string, limit int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > limit {
		lines = lines[:limit]
	}
	return strings.Join(lines, "\n")
}

func (s *Service) ServiceAction(ctx context.Context, actor hosts.User, hostID, serviceName, action string, confirm bool) error {
	_, err := s.serviceAction(ctx, actor, hostID, serviceName, action, confirm)
	return err
}

func (s *Service) serviceAction(ctx context.Context, actor hosts.User, hostID, serviceName, action string, confirm bool) (string, error) {
	if err := s.authorize(actor, hostID); err != nil {
		return "", err
	}
	if actor.Role != "admin" {
		return "", hosts.ErrDenied
	}
	action = strings.ToLower(strings.TrimSpace(action))
	if action != "start" && action != "stop" && action != "restart" && action != "reload" && action != "enable" && action != "disable" && action != "manual" && action != "delayed" {
		return "", hostoperations.ErrInvalidRequest
	}
	if !confirm {
		return "", hostoperations.ErrConfirmation
	}
	if !safeServiceName(serviceName) || s.operations == nil {
		return "", hostoperations.ErrUnavailable
	}
	// The page has just listed the services; listing them again (seconds on
	// Windows) only to confirm the name made every action noticeably slower.
	services, ok := recentServices(hostID)
	if !ok {
		listed, err := s.ListServices(ctx, actor, hostID)
		if err != nil {
			return "", err
		}
		services = listed
	}
	if !serviceCapabilityAllows(services, serviceName, action) {
		return "", hosts.ErrDenied
	}
	result, err := s.operations.Run(ctx, actor, hostID, protocol.OperationRequest{Area: "services", Action: action, Name: serviceName, Confirm: true})
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "service." + action, HostID: hostID, Target: serviceName, Outcome: outcome, Message: serviceActionMessage(action, serviceName, err)})
	return result.Output, err
}

// serviceActionMessage says in words what the audit entry records.
func serviceActionMessage(action, serviceName string, err error) string {
	verb := map[string]string{"start": "启动", "stop": "停止", "restart": "重启", "reload": "重新加载配置", "enable": "设为自动启动", "manual": "设为手动启动", "delayed": "设为延迟自动启动", "disable": "禁用启动"}[action]
	if err != nil {
		return verb + "服务 " + serviceName + " 失败：" + err.Error()
	}
	return verb + "服务 " + serviceName
}

func (s *Service) authorize(actor hosts.User, hostID string) error {
	if s == nil || s.access == nil || strings.TrimSpace(hostID) == "" {
		return hosts.ErrDenied
	}
	_, err := s.access.AuthorizeHost(actor, hostID)
	return err
}

func (s *Service) inventoryServices(ctx context.Context, hostID string) ([]SoftwareCapability, []ServiceCapability) {
	if s == nil || s.inventory == nil {
		return nil, []ServiceCapability{}
	}
	items, err := s.inventory.List(ctx, hostID)
	if err != nil {
		return nil, []ServiceCapability{}
	}
	return inventoryCapabilities(items)
}

func parseServiceOutput(raw string) []ServiceCapability {
	services := []ServiceCapability{}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && (fields[0] == "●" || fields[0] == "*") {
			fields = fields[1:]
		}
		// A "not-found" unit's file is gone; systemd only remembers that it
		// once failed. It cannot be started, so it is not listed.
		if len(fields) < 3 || !strings.HasSuffix(fields[0], ".service") || fields[1] == "not-found" {
			continue
		}
		name := strings.TrimSuffix(fields[0], ".service")
		services = append(services, newServiceCapability(name, fields[2]))
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Name < services[j].Name })
	return services
}

type serviceListEntry struct {
	at       time.Time
	services []ServiceCapability
}

// knownServices remembers each host's last service listing. Management
// policy depends only on the name, so a listing a few minutes old is enough
// to check that a service exists and may be managed.
var knownServices sync.Map

func rememberServices(hostID string, services []ServiceCapability) {
	knownServices.Store(hostID, serviceListEntry{at: time.Now(), services: append([]ServiceCapability(nil), services...)})
}

func recentServices(hostID string) ([]ServiceCapability, bool) {
	value, ok := knownServices.Load(hostID)
	if !ok {
		return nil, false
	}
	entry := value.(serviceListEntry)
	if time.Since(entry.at) > 5*time.Minute {
		return nil, false
	}
	return append([]ServiceCapability(nil), entry.services...), true
}

func safeServiceName(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char == '-' || char == '_' || char == '.' || char == '@' || char == ':' || char == '$' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func applySystemInventory(system *SystemInfo, items []inventory.Item) {
	if system == nil {
		return
	}
	if len(items) == 0 {
		return
	}
	if system.Memory == nil {
		system.Memory = map[string]string{}
	}
	if system.Disks == nil {
		system.Disks = []map[string]any{}
	}
	if system.Network == nil {
		system.Network = []map[string]any{}
	}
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
				Version   string `json:"version"`
				Source    string `json:"source"`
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
			if value.Source == "" {
				value.Source = "agent-inventory"
			}
			software = append(software, SoftwareCapability{Name: name, Installed: value.Installed, Status: value.Status, Version: value.Version, Source: value.Source})
		case "service":
			if name == "unit_count" {
				continue
			}
			status := strings.TrimSpace(item.Value)
			services = append(services, newServiceCapability(name, status))
		}
	}
	sort.Slice(software, func(i, j int) bool { return software[i].Name < software[j].Name })
	sort.Slice(services, func(i, j int) bool { return services[i].Name < services[j].Name })
	return software, services
}

// defaultManagedServices are application services an operator routinely
// restarts. A trailing "*" matches a prefix (php7.4-fpm, tomcat9, ...).
var defaultManagedServices = []string{
	"docker", "containerd", "nginx", "openresty", "httpd", "apache2", "caddy",
	"mysql", "mysqld", "mariadb", "postgresql*", "mongod", "redis", "redis-server", "memcached",
	"php-fpm", "php*-fpm", "tomcat*", "supervisord", "supervisor", "pm2*",
	"rabbitmq-server", "elasticsearch", "kafka", "zookeeper", "crond", "cron", "vsftpd", "named",
}

// defaultProtectedServices keep the host reachable and the panel running;
// they are never mutable from the panel, whatever the managed list says.
var defaultProtectedServices = []string{
	"sshd", "ssh", "systemd-*", "dbus*", "networkmanager", "network", "networking", "firewalld",
	"iptables", "nftables", "auditd", "polkit", "getty*", "serial-getty*", "server-panel*", "rh-postgresql*",
	// Windows: the Agent itself and services the system or remote access
	// cannot run without.
	"serverpanelagent", "rpcss", "rpceptmapper", "dcomlaunch", "lsm", "samss", "eventlog", "winmgmt",
	"termservice", "brokerinfrastructure", "systemeventsbroker", "mpssvc", "bfe", "plugplay", "power", "profsvc",
}

func servicePatterns(defaults []string, env string) []string {
	patterns := append([]string{}, defaults...)
	for _, value := range strings.FieldsFunc(os.Getenv(env), func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			patterns = append(patterns, value)
		}
	}
	return patterns
}

func matchesServicePattern(name string, patterns []string) bool {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".service"))
	for _, pattern := range patterns {
		pattern = strings.ToLower(pattern)
		if prefix, suffix, glob := strings.Cut(pattern, "*"); glob {
			if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix) && len(name) >= len(prefix)+len(suffix) {
				return true
			}
		} else if name == pattern {
			return true
		}
	}
	return false
}

// serviceManagementPolicy decides whether lifecycle actions are offered.
// A personal panel manages every installed service except the protected set
// that keeps the host reachable and the panel itself running.
// PANEL_V8_PROTECTED_SERVICES extends that set; PANEL_V8_SERVICE_POLICY=strict
// restores the older allowlist (defaults plus PANEL_V8_MANAGED_SERVICES).
func serviceManagementPolicy(name, status string) string {
	if matchesServicePattern(name, servicePatterns(defaultProtectedServices, "PANEL_V8_PROTECTED_SERVICES")) {
		return "protected"
	}
	if strings.EqualFold(strings.TrimSpace(status), "unavailable") {
		return "view-only"
	}
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("PANEL_V8_SERVICE_POLICY")), "strict") {
		return "managed"
	}
	if matchesServicePattern(name, servicePatterns(defaultManagedServices, "PANEL_V8_MANAGED_SERVICES")) {
		return "managed"
	}
	return "view-only"
}

func restartableService(name, status string) bool {
	return serviceManagementPolicy(name, status) == "managed"
}

func newServiceCapability(name, status string) ServiceCapability {
	policy := serviceManagementPolicy(name, status)
	allowed := policy == "managed"
	return ServiceCapability{Name: name, Status: status, CanViewLogs: true, CanStart: allowed, CanStop: allowed, CanRestart: allowed, CanReload: allowed, CanEnable: allowed, CanDisable: allowed, RestartRequiresConfirm: allowed, ManagementPolicy: policy}
}

func serviceCapabilityAllows(services []ServiceCapability, name, action string) bool {
	for _, service := range services {
		if !strings.EqualFold(service.Name, strings.TrimSpace(name)) {
			continue
		}
		switch action {
		case "start":
			return service.CanStart
		case "stop":
			return service.CanStop
		case "restart":
			return service.CanRestart
		case "reload":
			return service.CanReload
		case "enable", "manual", "delayed":
			return service.CanEnable
		case "disable":
			return service.CanDisable
		}
		return false
	}
	return false
}
