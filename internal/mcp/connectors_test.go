package mcp

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
)

type operationCall struct {
	user    hosts.User
	hostID  string
	request protocol.OperationRequest
}

type operationFake struct {
	call operationCall
}

func (f *operationFake) Run(_ context.Context, user hosts.User, hostID string, request protocol.OperationRequest) (hostoperations.Result, error) {
	f.call = operationCall{user: user, hostID: hostID, request: request}
	return hostoperations.Result{Area: request.Area, Action: request.Action, Source: "agent", Output: "line-1\nline-2\nline-3"}, nil
}

type dockerFake struct{}

func (dockerFake) Snapshot(context.Context, string) (dockerservice.Snapshot, error) {
	return dockerservice.Snapshot{Host: dockerservice.Host{Status: "running", Running: true, ComposeVersion: "2"}, Containers: []dockerservice.Container{{ContainerID: "c1", Name: "/server-panel-acceptance-ai-check", Image: "busybox", Status: "Up", Ports: "80/tcp"}}, Images: []dockerservice.Image{{ImageID: "i1", Repository: "busybox", Tag: "latest", Size: "1MB"}}}, nil
}

func TestLinuxConnectorUsesClosedOperationVocabularyAndPagination(t *testing.T) {
	fake := &operationFake{}
	connector := NewLinuxConnector(fake)
	value, err := connector.Call(context.Background(), Request{User: User{ID: "u1"}, HostID: "h1", Tool: connector.Manifest().Tools[1], Arguments: map[string]any{"page": float64(2), "pageSize": float64(1)}})
	if err != nil {
		t.Fatal(err)
	}
	if fake.call.request.Area != "processes" || fake.call.request.Action != "list" || fake.call.hostID != "h1" {
		t.Fatalf("operation call = %#v", fake.call)
	}
	result := value.(map[string]any)
	if result["output"] != "line-2" || result["page"] != 2 || result["pageSize"] != 1 {
		t.Fatalf("paginated result = %#v", result)
	}
}

func TestV81LinuxServiceToolsKeepStatusAndLogsReadOnly(t *testing.T) {
	fake := &operationFake{}
	connector := NewLinuxConnector(fake)
	var serviceList, serviceLogs ToolDefinition
	for _, tool := range connector.Manifest().Tools {
		switch tool.Name {
		case "linux.service.list":
			serviceList = tool
		case "linux.log.read":
			serviceLogs = tool
		}
	}
	if !serviceList.ReadOnly || !serviceLogs.ReadOnly {
		t.Fatal("service status and logs tools must remain read-only")
	}
	if _, err := connector.Call(context.Background(), Request{User: User{ID: "u1"}, HostID: "h1", Tool: serviceList, Arguments: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if fake.call.request.Area != "services" || fake.call.request.Action != "list" {
		t.Fatalf("service list operation = %#v", fake.call.request)
	}
	if _, err := connector.Call(context.Background(), Request{User: User{ID: "u1"}, HostID: "h1", Tool: serviceLogs, Arguments: map[string]any{"unit": "nginx"}}); err != nil {
		t.Fatal(err)
	}
	if fake.call.request.Area != "services" || fake.call.request.Action != "logs" || fake.call.request.Name != "nginx" {
		t.Fatalf("service logs operation = %#v", fake.call.request)
	}
}

func TestDockerManifestExcludesEnvironmentAndConnectorReturnsSnapshotOnly(t *testing.T) {
	connector := NewDockerConnector(dockerFake{}, nil)
	if err := ValidateManifest(connector.Manifest()); err != nil {
		t.Fatal(err)
	}
	value, err := connector.Call(context.Background(), Request{HostID: "h1", Tool: connector.Manifest().Tools[0]})
	if err != nil {
		t.Fatal(err)
	}
	if err := AssertNoSensitiveData(value); err != nil {
		t.Fatal(err)
	}
	result := value.(map[string]any)
	if len(result["containers"].([]dockerservice.Container)) != 1 {
		t.Fatalf("container result = %#v", result)
	}
}

func TestDockerContainerListVerifiesNamedAcceptanceContainer(t *testing.T) {
	connector := NewDockerConnector(dockerFake{}, nil)
	tool := connector.Manifest().Tools[0]
	value, err := connector.Call(context.Background(), Request{HostID: "h1", Tool: tool, Arguments: map[string]any{"containerName": "missing"}})
	if err != nil {
		t.Fatal(err)
	}
	if value.(map[string]any)["verified"] != false {
		t.Fatalf("missing acceptance container was incorrectly verified: %#v", value)
	}
	value, err = connector.Call(context.Background(), Request{HostID: "h1", Tool: tool, Arguments: map[string]any{"containerName": "server-panel-acceptance-ai-check"}})
	if err != nil {
		t.Fatal(err)
	}
	if value.(map[string]any)["verified"] != true {
		t.Fatalf("observed acceptance container was not verified: %#v", value)
	}
}
