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

type LinuxConnector struct{ Operations OperationsRunner }

func NewLinuxConnector(operations OperationsRunner) *LinuxConnector {
	return &LinuxConnector{Operations: operations}
}

func (c *LinuxConnector) Manifest() Manifest { return linuxManifest() }

func (c *LinuxConnector) Call(ctx context.Context, request Request) (any, error) {
	if c == nil || c.Operations == nil || strings.TrimSpace(request.HostID) == "" {
		return nil, errors.New("linux connector unavailable")
	}
	tool := request.Tool.Name
	operation := protocol.OperationRequest{}
	page, pageSize := pageArguments(request.Arguments)
	switch tool {
	case "linux.host.info":
		operation = protocol.OperationRequest{Area: "overview", Action: "get"}
	case "linux.process.list":
		operation = protocol.OperationRequest{Area: "processes", Action: "list"}
	case "linux.service.list":
		operation = protocol.OperationRequest{Area: "services", Action: "list"}
	case "linux.disk.usage":
		operation = protocol.OperationRequest{Area: "overview", Action: "get"}
	case "linux.log.read":
		unit, _ := request.Arguments["unit"].(string)
		operation = protocol.OperationRequest{Area: "services", Action: "logs", Name: unit}
	default:
		return nil, ErrToolMissing
	}
	result, err := c.Operations.Run(ctx, hosts.User{ID: request.User.ID, Role: request.User.Role}, request.HostID, operation)
	if err != nil {
		return nil, err
	}
	output := pageLines(result.Output, page, pageSize)
	response := map[string]any{
		"hostId": request.HostID, "tool": tool, "readOnly": true,
		"source": result.Source, "output": output, "page": page, "pageSize": pageSize,
	}
	if tool == "linux.host.info" {
		response["os"] = "linux"
		response["kernel"] = output
		response["cpu"] = output
		response["memory"] = output
		response["disk"] = output
		response["network"] = output
	}
	return response, nil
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
	case "docker.container.list":
		return map[string]any{"hostId": request.HostID, "containers": snapshot.Containers, "readOnly": true}, nil
	case "docker.container.status":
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
	logInput := Schema{Type: "object", Required: []string{"unit"}, Properties: map[string]SchemaProperty{"unit": {Type: "string"}, "page": {Type: "integer"}, "pageSize": {Type: "integer"}}}
	return Manifest{ID: "linux-host", Name: "Linux Host MCP", Version: "1.0.0", Type: ConnectorHost, Capabilities: []string{"system.read", "process.read", "service.read", "log.read"}, Permissions: []string{"host.read"}, Tools: []ToolDefinition{
		{Name: "linux.host.info", Description: "Read OS, kernel, CPU, memory, disk and network information", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
		{Name: "linux.process.list", Description: "List running processes", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: paged, OutputSchema: Schema{Type: "object"}},
		{Name: "linux.service.list", Description: "List systemd services and status", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: paged, OutputSchema: Schema{Type: "object"}},
		{Name: "linux.disk.usage", Description: "Read filesystem usage", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: paged, OutputSchema: Schema{Type: "object"}},
		{Name: "linux.log.read", Description: "Read a bounded paginated service journal", Connector: "linux-host", Permission: "host.read", ReadOnly: true, InputSchema: logInput, OutputSchema: Schema{Type: "object"}},
	}}
}

func dockerManifest() Manifest {
	object := Schema{Type: "object", Properties: map[string]SchemaProperty{}}
	logInput := Schema{Type: "object", Required: []string{"containerId"}, Properties: map[string]SchemaProperty{"containerId": {Type: "string"}, "tail": {Type: "integer"}}}
	return Manifest{ID: "docker", Name: "Docker MCP", Version: "1.0.0", Type: ConnectorDocker, Capabilities: []string{"container.read", "image.read", "compose.read"}, Permissions: []string{"host.read"}, Tools: []ToolDefinition{
		{Name: "docker.container.list", Description: "List containers without environment values", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.container.status", Description: "Read Docker host status", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.container.logs", Description: "Read bounded container logs", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: logInput, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.image.list", Description: "List Docker images", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
		{Name: "docker.compose.status", Description: "Read compose status", Connector: "docker", Permission: "host.read", ReadOnly: true, InputSchema: object, OutputSchema: Schema{Type: "object"}},
	}}
}

func NewBuiltinRegistry(db *sql.DB, operations OperationsRunner, snapshots DockerSnapshotter, docker DockerCaller) (*Registry, error) {
	registry := NewRegistry(db)
	if err := registry.Register(NewLinuxConnector(operations)); err != nil {
		return nil, err
	}
	if err := registry.Register(NewDockerConnector(snapshots, docker)); err != nil {
		return nil, err
	}
	return registry, nil
}

// String is used by tests and diagnostics to show connector capabilities
// without including connector arguments or output.
func (m Manifest) String() string {
	return fmt.Sprintf("%s/%s (%s)", m.ID, m.Version, strconv.Itoa(len(m.Tools)))
}
