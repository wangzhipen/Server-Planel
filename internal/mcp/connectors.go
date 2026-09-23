package mcp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
)

type OperationsRunner interface {
	Run(context.Context, hosts.User, string, protocol.OperationRequest) (hostoperations.Result, error)
}

type DockerSnapshotter interface {
	Snapshot(context.Context, string) (dockerservice.Snapshot, error)
}

type DockerCaller interface {
	Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
}

type LinuxConnector struct {
	Operations        OperationsRunner
	MonitoringCurrent func(context.Context, User, string) (any, error)
	MonitoringHistory func(context.Context, User, string, string) (any, error)
	AlertsList        func(context.Context, User, string, string, int, int) (any, int, error)
	PrometheusStatus  func(context.Context) (any, error)
}

func NewLinuxConnector(operations OperationsRunner) *LinuxConnector {
	return &LinuxConnector{Operations: operations}
}

func (c *LinuxConnector) Manifest() Manifest { return linuxManifest() }

func (c *LinuxConnector) Call(ctx context.Context, request Request) (any, error) {
	if c == nil || (strings.TrimSpace(request.HostID) == "" && request.Tool.Name != "monitor.prometheus.status") {
		return nil, errors.New("linux connector unavailable")
	}
	tool := request.Tool.Name
	operation := protocol.OperationRequest{}
	page, pageSize := pageArguments(request.Arguments)
	if tool == "monitor.current" && c.MonitoringCurrent != nil {
		sample, err := c.MonitoringCurrent(ctx, request.User, request.HostID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"hostId": request.HostID, "tool": tool, "readOnly": true, "sample": sample}, nil
	}
	if tool == "monitor.range" && c.MonitoringHistory != nil {
		rawRange, _ := request.Arguments["range"].(string)
		if strings.TrimSpace(rawRange) == "" {
			rawRange = "1h"
		}
		points, err := c.MonitoringHistory(ctx, request.User, request.HostID, rawRange)
		if err != nil {
			return nil, err
		}
		return map[string]any{"hostId": request.HostID, "tool": tool, "readOnly": true, "range": rawRange, "points": points}, nil
	}
	if tool == "monitor.alerts" && c.AlertsList != nil {
		state, _ := request.Arguments["state"].(string)
		items, total, err := c.AlertsList(ctx, request.User, request.HostID, state, pageSize, (page-1)*pageSize)
		if err != nil {
			return nil, err
		}
		return map[string]any{"hostId": request.HostID, "tool": tool, "readOnly": true, "page": page, "pageSize": pageSize, "total": total, "alerts": items}, nil
	}
	if tool == "monitor.prometheus.status" && c.PrometheusStatus != nil {
		status, err := c.PrometheusStatus(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"tool": tool, "readOnly": true, "prometheus": status}, nil
	}
	if c.Operations == nil {
		return nil, errors.New("linux connector unavailable")
	}
	switch tool {
	case "linux.host.info", "host.info", "host.capabilities", "monitor.current":
		operation = protocol.OperationRequest{Area: "overview", Action: "get"}
	case "linux.process.list", "process.list":
		operation = protocol.OperationRequest{Area: "processes", Action: "list"}
	case "process.inspect":
		pid, _ := request.Arguments["pid"].(string)
		if strings.TrimSpace(pid) == "" {
			return nil, ErrInvalidArguments
		}
		operation = protocol.OperationRequest{Area: "processes", Action: "inspect", Name: pid}
	case "linux.service.list", "service.list":
		operation = protocol.OperationRequest{Area: "services", Action: "list"}
	case "service.status":
		service, _ := request.Arguments["service"].(string)
		if strings.TrimSpace(service) == "" {
			return nil, ErrInvalidArguments
		}
		operation = protocol.OperationRequest{Area: "services", Action: "status", Name: service}
	case "port.list":
		operation = protocol.OperationRequest{Area: "network", Action: "list"}
	case "task.list":
		operation = protocol.OperationRequest{Area: "tasks", Action: "list"}
	case "task.get":
		taskID, _ := request.Arguments["taskId"].(string)
		if strings.TrimSpace(taskID) == "" {
			return nil, ErrInvalidArguments
		}
		operation = protocol.OperationRequest{Area: "tasks", Action: "get", Name: taskID}
	case "monitor.range", "monitor.alerts":
		return nil, errors.New("monitoring connector unavailable")
	case "linux.disk.usage":
		operation = protocol.OperationRequest{Area: "overview", Action: "get"}
	case "linux.log.read":
		unit, _ := request.Arguments["unit"].(string)
		scope, _ := request.Arguments["scope"].(string)
		if strings.EqualFold(strings.TrimSpace(scope), "application") {
			operation = protocol.OperationRequest{Area: "logs", Action: "read"}
		} else {
			operation = protocol.OperationRequest{Area: "services", Action: "logs", Name: unit}
		}
	default:
		return nil, ErrToolMissing
	}
	result, err := c.Operations.Run(ctx, hosts.User{ID: request.User.ID, Role: request.User.Role}, request.HostID, operation)
	if err != nil {
		return nil, err
	}
	output := pageLines(result.Output, page, pageSize)
	response := map[string]any{"hostId": request.HostID, "tool": tool, "readOnly": true, "source": result.Source, "page": page, "pageSize": pageSize, "output": output}
	switch tool {
	case "linux.host.info", "host.info", "host.capabilities", "monitor.current", "monitor.range", "monitor.alerts":
		response["os"], response["kernel"], response["cpu"], response["memory"], response["disk"], response["network"] = parseOverview(result.Output)
	case "linux.process.list", "process.list", "process.inspect":
		response["processes"] = parseProcessList(output)
	case "linux.service.list", "service.list", "service.status":
		response["services"] = parseServiceList(output)
	case "linux.disk.usage":
		response["filesystems"] = parseDiskUsage(result.Output)
	case "port.list":
		response["ports"] = parseLineRecords(output)
	case "task.list", "task.get":
		response["tasks"] = parseLineRecords(output)
	case "linux.log.read":
		scope, _ := request.Arguments["scope"].(string)
		if strings.TrimSpace(scope) == "" {
			scope = "service"
		}
		response["scope"] = scope
		response["lines"] = strings.Split(strings.TrimSuffix(output, "\n"), "\n")
		response["output"] = output
	}
	return response, nil
}

func parseLineRecords(value string) []map[string]any {
	lines := nonEmptyLines(value)
	result := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		result = append(result, map[string]any{"value": line})
	}
	return result
}

func parseOverview(value string) (string, string, []map[string]any, []map[string]any, []map[string]any, []map[string]any) {
	lines := nonEmptyLines(value)
	osName, kernel := "linux", ""
	if len(lines) > 0 {
		kernel = lines[0]
	}
	for _, line := range lines {
		if strings.Contains(line, "Linux ") {
			osName = "linux"
			break
		}
	}
	cpu := []map[string]any{}
	for _, line := range lines[1:] {
		if isInteger(line) {
			cpu = append(cpu, map[string]any{"cores": line})
			break
		}
	}
	if len(cpu) == 0 {
		cpu = append(cpu, map[string]any{"cores": "unknown"})
	}
	memory := []map[string]any{}
	for i, line := range lines {
		if strings.HasPrefix(strings.ToLower(line), "total") && i+1 < len(lines) {
			memory = append(memory, map[string]any{"header": line, "values": strings.Fields(lines[i+1])})
			break
		}
	}
	if len(memory) == 0 {
		memory = append(memory, map[string]any{"lines": lines})
	}
	disk := parseDiskUsage(value)
	if len(disk) == 0 {
		disk = append(disk, map[string]any{"lines": lines})
	}
	network := []map[string]any{}
	if len(lines) > 0 {
		network = append(network, map[string]any{"summary": lines[len(lines)-1]})
	}
	return osName, kernel, cpu, memory, disk, network
}

func parseProcessList(value string) []map[string]any {
	result := []map[string]any{}
	for _, line := range nonEmptyLines(value) {
		fields := strings.Fields(line)
		if len(fields) < 5 || !isInteger(fields[0]) || strings.EqualFold(fields[0], "pid") {
			continue
		}
		result = append(result, map[string]any{"pid": fields[0], "user": fields[1], "name": fields[2], "cpu": fields[3], "memory": fields[4]})
	}
	return result
}

func parseServiceList(value string) []map[string]any {
	result := []map[string]any{}
	for _, line := range nonEmptyLines(value) {
		fields := strings.Fields(line)
		if len(fields) < 4 || !strings.HasSuffix(fields[0], ".service") || strings.EqualFold(fields[0], "unit") {
			continue
		}
		result = append(result, map[string]any{"unit": fields[0], "load": fields[1], "active": fields[2], "sub": fields[3], "description": strings.Join(fields[4:], " ")})
	}
	return result
}

func parseDiskUsage(value string) []map[string]any {
	result := []map[string]any{}
	for _, line := range nonEmptyLines(value) {
		fields := strings.Fields(line)
		if len(fields) < 6 || !strings.HasSuffix(fields[0], "%") && !strings.HasSuffix(fields[4], "%") {
			continue
		}
		if strings.EqualFold(fields[0], "filesystem") {
			continue
		}
		if strings.HasSuffix(fields[4], "%") && len(fields) >= 6 {
			result = append(result, map[string]any{"filesystem": fields[0], "size": fields[1], "used": fields[2], "available": fields[3], "usePercent": fields[4], "mount": strings.Join(fields[5:], " ")})
		}
	}
	return result
}

func nonEmptyLines(value string) []string {
	result := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func isInteger(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

type DockerConnector struct {
	Snapshots DockerSnapshotter
	Caller    DockerCaller
}

func NewDockerConnector(snapshots DockerSnapshotter, caller DockerCaller) *DockerConnector {
	return &DockerConnector{Snapshots: snapshots, Caller: caller}
}

func (c *DockerConnector) Manifest() Manifest { return dockerManifest() }

func (c *DockerConnector) Call(ctx context.Context, request Request) (any, error) {
	if c == nil || c.Snapshots == nil || strings.TrimSpace(request.HostID) == "" {
		return nil, errors.New("docker connector unavailable")
	}
	snapshot, err := c.Snapshots.Snapshot(ctx, request.HostID)
	if err != nil {
		return nil, err
	}
	switch request.Tool.Name {
	case "docker.container.list", "docker.list":
		if raw, requested := request.Arguments["containerName"]; requested {
			name, ok := raw.(string)
			name = strings.TrimSpace(name)
			if !ok || name == "" {
				return nil, ErrInvalidArguments
			}
			matched := make([]dockerservice.Container, 0, 1)
			for _, container := range snapshot.Containers {
				if strings.TrimPrefix(strings.TrimSpace(container.Name), "/") == strings.TrimPrefix(name, "/") {
					matched = append(matched, container)
				}
			}
			return map[string]any{"hostId": request.HostID, "containers": matched, "verified": len(matched) == 1, "readOnly": true}, nil
		}
		return map[string]any{"hostId": request.HostID, "containers": snapshot.Containers, "readOnly": true}, nil
	case "docker.container.status", "docker.inspect":
		return map[string]any{"hostId": request.HostID, "status": snapshot.Host.Status, "running": snapshot.Host.Running, "installed": snapshot.Host.Installed, "readOnly": true}, nil
	case "docker.image.list":
		return map[string]any{"hostId": request.HostID, "images": snapshot.Images, "readOnly": true}, nil
	case "docker.compose.status":
		return map[string]any{"hostId": request.HostID, "status": snapshot.Host.Status, "version": snapshot.Host.ComposeVersion, "readOnly": true}, nil
	case "docker.container.logs":
		if c.Caller == nil {
			return nil, errors.New("docker logs connector unavailable")
		}
		containerID, _ := request.Arguments["containerId"].(string)
		if strings.TrimSpace(containerID) == "" {
			return nil, ErrInvalidArguments
		}
		tail := 100
		if raw, ok := numberInt(request.Arguments["tail"]); ok {
			tail = raw
		}
		if tail < 1 {
			tail = 1
		}
		if tail > 500 {
			tail = 500
		}
		response, callErr := c.Caller.Execute(ctx, hosts.User{ID: request.User.ID, Role: request.User.Role}, request.HostID, protocol.DockerRequest{Action: "logs", ContainerID: containerID, Tail: tail})
		if callErr != nil {
			return nil, callErr
		}
		return map[string]any{"hostId": request.HostID, "containerId": containerID, "logs": response.Output, "tail": tail, "readOnly": true}, nil
	default:
		return nil, ErrToolMissing
	}
}

func pageArguments(arguments map[string]any) (int, int) {
	page, pageSize := 1, 100
	if value, ok := numberInt(arguments["page"]); ok && value > 0 {
		page = value
	}
	if value, ok := numberInt(arguments["pageSize"]); ok && value > 0 {
		pageSize = value
	}
	if pageSize > 200 {
		pageSize = 200
	}
	return page, pageSize
}

func numberInt(value any) (int, bool) {
	switch number := value.(type) {
	case int:
		return number, true
	case int64:
		return int(number), true
	case float64:
		return int(number), number == float64(int(number))
	case float32:
		return int(number), number == float32(int(number))
	default:
		return 0, false
	}
}

func pageLines(value string, page, pageSize int) string {
	lines := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	start := (page - 1) * pageSize
	if start >= len(lines) {
		return ""
	}
	end := start + pageSize
	if end > len(lines) {
		end = len(lines)
	}
	return strings.Join(lines[start:end], "\n")
}

func linuxManifest() Manifest {
	object := Schema{Type: "object", Properties: map[string]SchemaProperty{}}
	paged := Schema{Type: "object", Properties: map[string]SchemaProperty{"page": {Type: "integer"}, "pageSize": {Type: "integer"}}}
	logInput := Schema{Type: "object", Required: []string{"unit"}, Properties: map[string]SchemaProperty{"unit": {Type: "string"}, "scope": {Type: "string"}, "page": {Type: "integer"}, "pageSize": {Type: "integer"}}}
	tools := []ToolDefinition{
		{Name: "linux.host.info", Description: "Read OS, kernel, CPU, memory, disk and network information", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
		{Name: "linux.process.list", Description: "List running processes", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: paged, OutputSchema: Schema{Type: "object"}},
		{Name: "linux.service.list", Description: "List systemd services and status", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: paged, OutputSchema: Schema{Type: "object"}},
		{Name: "linux.disk.usage", Description: "Read filesystem usage", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: paged, OutputSchema: Schema{Type: "object"}},
		{Name: "linux.log.read", Description: "Read a bounded paginated service journal", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: logInput, OutputSchema: Schema{Type: "object"}},
	}
	for _, item := range []struct {
		name, desc string
		input      Schema
	}{
		{"host.info", "Read the current host overview", object}, {"host.capabilities", "Read host capabilities", object},
		{"monitor.current", "Read current normalized monitoring data", object}, {"monitor.range", "Read bounded monitoring history", paged}, {"monitor.alerts", "Read active monitoring alerts", paged},
		{"service.list", "List services", paged},
		{"process.list", "List running processes", paged}, {"process.inspect", "Inspect one process", Schema{Type: "object", Required: []string{"pid"}, Properties: map[string]SchemaProperty{"pid": {Type: "string"}}}},
		{"port.list", "List listening ports", paged}, {"task.list", "List tasks", paged}, {"task.get", "Read one task", Schema{Type: "object", Required: []string{"taskId"}, Properties: map[string]SchemaProperty{"taskId": {Type: "string"}}}},
	} {
		tools = append(tools, ToolDefinition{Name: item.name, Description: item.desc, Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: item.input, OutputSchema: Schema{Type: "object"}})
	}
	tools = append(tools, ToolDefinition{Name: "monitor.prometheus.status", Description: "Read Prometheus runtime status", Connector: "linux-host", Permission: "monitor.read", ReadOnly: true, HostRequired: false, InputSchema: object, OutputSchema: Schema{Type: "object"}})
	return Manifest{ID: "linux-host", Name: "Linux Host MCP", Version: "1.0.0", Type: ConnectorHost, Capabilities: []string{"system.read", "process.read", "service.read", "log.read", "monitor.read", "task.read"}, Permissions: []string{"host.read"}, Tools: tools}
}

func dockerManifest() Manifest {
	object := Schema{Type: "object", Properties: map[string]SchemaProperty{}}
	listInput := Schema{Type: "object", Properties: map[string]SchemaProperty{"containerName": {Type: "string"}}}
	logInput := Schema{Type: "object", Required: []string{"containerId"}, Properties: map[string]SchemaProperty{"containerId": {Type: "string"}, "tail": {Type: "integer"}}}
	tools := []ToolDefinition{
		{Name: "docker.container.list", Description: "List containers or verify one named container without environment values", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: listInput, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.container.status", Description: "Read Docker host status", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.container.logs", Description: "Read bounded container logs", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: logInput, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.image.list", Description: "List Docker images", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.compose.status", Description: "Read compose status", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.list", Description: "List containers through the Docker runtime", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: listInput, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.inspect", Description: "Inspect Docker runtime status", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
	}
	return Manifest{ID: "docker", Name: "Docker MCP", Version: "1.0.0", Type: ConnectorDocker, Capabilities: []string{"container.read", "image.read", "compose.read"}, Permissions: []string{"host.read"}, Tools: tools}
}

func NewBuiltinRegistry(db *sql.DB, operations OperationsRunner, snapshots DockerSnapshotter, docker DockerCaller) (*Registry, error) {
	registry := NewRegistry(db)
	if err := registry.Register(NewLinuxConnector(operations)); err != nil {
		return nil, err
	}
	if err := registry.Register(NewDockerConnector(snapshots, docker)); err != nil {
		return nil, err
	}
	if err := registry.Register(NewMutatingConnector(nil)); err != nil {
		return nil, err
	}
	return registry, nil
}

// String is used by tests and diagnostics to show connector capabilities
// without including connector arguments or output.
func (m Manifest) String() string {
	return fmt.Sprintf("%s/%s (%s)", m.ID, m.Version, strconv.Itoa(len(m.Tools)))
}
