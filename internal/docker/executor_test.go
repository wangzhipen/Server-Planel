package docker

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestDockerExecutorUsesClosedStructuredActions(t *testing.T) {
	executor := &SSHDockerExecutor{}
	if _, err := executor.StartContainer(context.Background(), protocol.DockerRequest{Action: "start", ContainerID: "web;uname", Confirm: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsafe SSH container action error = %v, want %v", err, ErrInvalid)
	}
	if _, err := executor.StartContainer(context.Background(), protocol.DockerRequest{Action: "start", ContainerID: "web", Confirm: false}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unconfirmed SSH container action error = %v, want %v", err, ErrInvalid)
	}
	if _, err := executor.ComposeAction(context.Background(), "compose_up", "/etc/other/compose.yml"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("uncontrolled SSH compose path error = %v, want %v", err, ErrInvalid)
	}
	if _, err := executor.Status(context.Background()); !errors.Is(err, ErrSSHUnavailable) {
		t.Fatalf("missing SSH configuration error = %v, want %v", err, ErrSSHUnavailable)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "create", ContainerName: "server-panel-acceptance-safe", ImageRef: "alpine:3.20", CommandProfile: AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 64, Confirm: true}); err != nil {
		t.Fatalf("safe acceptance create rejected: %v", err)
	}
	for _, request := range []protocol.DockerRequest{
		{Action: "create", ContainerName: "business-container", ImageRef: "alpine:3.20", CommandProfile: AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 64, Confirm: true},
		{Action: "create", ContainerName: "server-panel-acceptance-safe", ImageRef: "registry.example/x:1", CommandProfile: AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 64, Confirm: true},
		{Action: "create", ContainerName: "server-panel-acceptance-safe", ImageRef: "alpine:3.20", CommandProfile: "shell", CPUMilli: 100, MemoryMiB: 64, Confirm: true},
	} {
		if ValidateRequest(request) == nil {
			t.Fatalf("unsafe acceptance create accepted: %#v", request)
		}
	}
}

func TestDirectHealthProbeCommandsAreLoopbackBoundAndShellQuoted(t *testing.T) {
	request := protocol.DockerRequest{Action: "health_http", HealthURL: "http://127.0.0.1:38080/?q=$(id);echo", HealthMethod: "GET", ExpectedStatus: 200, HealthTimeout: 5}
	command, err := directHealthProbeCommand(request)
	if err != nil {
		t.Fatalf("valid loopback health request rejected: %v", err)
	}
	if !strings.Contains(command, "--noproxy '*' ") || !strings.Contains(command, "--max-time 5") || !strings.Contains(command, "'http://127.0.0.1:38080/?q=$(id);echo'") || !strings.Contains(command, directHTTPProbeStatusMarker) || !strings.Contains(command, "|| true") || strings.Contains(command, "--location") {
		t.Fatalf("health probe is not bounded, loopback-only, and quoted: %s", command)
	}
	for _, test := range []struct {
		output string
		want   string
	}{
		{output: directHTTPProbeStatusMarker + "000", want: "direct host health probe could not connect (HTTP 000)"},
		{output: directHTTPProbeStatusMarker + "502", want: "direct host health probe returned HTTP 502; expected 200"},
		{output: "unstructured output", want: "direct host health probe failed"},
	} {
		if got := directHealthProbeFailure("health_http", test.output, 200); got != test.want {
			t.Errorf("health probe diagnostic for %q = %q, want %q", test.output, got, test.want)
		}
	}
	for _, invalid := range []protocol.DockerRequest{
		{Action: "health_http", HealthURL: "http://169.254.169.254/latest/meta-data", HealthMethod: "GET", ExpectedStatus: 200, HealthTimeout: 5},
		{Action: "health_tcp", HealthURL: "tcp://127.0.0.1:9/path", HealthTimeout: 5},
	} {
		if _, err := directHealthProbeCommand(invalid); !errors.Is(err, ErrInvalid) {
			t.Errorf("unsafe probe %q accepted: %v", invalid.HealthURL, err)
		}
	}
	tcpCommand, err := directHealthProbeCommand(protocol.DockerRequest{Action: "health_tcp", HealthURL: "tcp://[::1]:5432", HealthTimeout: 4})
	if err != nil || !strings.Contains(tcpCommand, "timeout 4s bash -c") || !strings.Contains(tcpCommand, "exec 3<>/dev/tcp/::1/5432") {
		t.Fatalf("IPv6 loopback TCP probe is not bounded: command=%q error=%v", tcpCommand, err)
	}
}

func TestSSHExecutorInspectAndLogsRemainSecretFreeAndBounded(t *testing.T) {
	inspect := SanitizeInspect(`{"Id":"abc","Name":"/web","Config":{"Image":"nginx","Env":["TOKEN=secret"]},"State":{"Status":"running"}}`)
	if inspect == "" || !strings.Contains(inspect, `"image":"nginx"`) || strings.Contains(inspect, "TOKEN") || strings.Contains(inspect, "secret") {
		t.Fatalf("inspect summary leaked or lost fields: %s", inspect)
	}
	lines := SplitLogs(strings.Repeat("line\n", MaxLogLines+10))
	if len(lines) != MaxLogLines || lines[0] != "line" {
		t.Fatalf("logs were not bounded: len=%d first=%q", len(lines), lines[0])
	}
	if len(boundOutput(strings.Repeat("x", MaxLogBytes+10))) != MaxLogBytes {
		t.Fatalf("SSH output was not byte-bounded")
	}
}

func TestParseDockerServerPartDistinguishesSocketPermissionFromStoppedDaemon(t *testing.T) {
	server, err := parseDockerServerPart("permission denied while trying to connect to the Docker daemon socket\n__PANEL_SERVER_EXIT__1", "__PANEL_SERVER_EXIT__")
	if !errors.Is(err, ErrSocketDenied) || server != "" {
		t.Fatalf("permission failure = %q, %v; want socket-denied error", server, err)
	}
	server, err = parseDockerServerPart("Cannot connect to the Docker daemon\n__PANEL_SERVER_EXIT__1", "__PANEL_SERVER_EXIT__")
	if err != nil || server != "" {
		t.Fatalf("stopped daemon = %q, %v; want no server version and no permission error", server, err)
	}
}

func TestParseContainersMarksOnlyPanelOwnedLabelPair(t *testing.T) {
	rows := `{"ID":"a1","Names":"panel-app","Image":"nginx","Status":"Up 1 minute","Labels":"com.server-panel.managed=true,com.server-panel.owner=server-panel"}
{"ID":"a2","Names":"lookalike","Image":"nginx","Status":"Up 1 minute","Labels":"com.server-panel.managed=true,com.server-panel.owner=other"}
{"ID":"a3","Names":"unmarked","Image":"nginx","Status":"Up 1 minute","Labels":""}`
	items := ParseContainers(rows)
	if len(items) != 3 || !items[0].Managed || items[1].Managed || items[2].Managed {
		t.Fatalf("managed labels parsed incorrectly: %+v", items)
	}
}

func TestExecuteRequestDispatchesThroughDockerExecutorInterface(t *testing.T) {
	fake := &recordingExecutor{}
	if _, err := executeRequest(context.Background(), fake, protocol.DockerRequest{Action: "status"}); err != nil || fake.last != "status" {
		t.Fatalf("status dispatch = %q, %v", fake.last, err)
	}
	if _, err := executeRequest(context.Background(), fake, protocol.DockerRequest{Action: "create", ContainerName: "server-panel-acceptance-test", ImageRef: "alpine:3.20", CommandProfile: AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 64, Confirm: true}); err != nil || fake.last != "create" {
		t.Fatalf("create dispatch = %q, %v", fake.last, err)
	}
	if _, err := executeRequest(context.Background(), fake, protocol.DockerRequest{Action: "compose_ps", ComposeFile: "/opt/server-panel/compose/app.yml"}); err != nil || fake.last != "compose_ps" {
		t.Fatalf("compose dispatch = %q, %v", fake.last, err)
	}
	if _, err := executeRequest(context.Background(), fake, protocol.DockerRequest{Action: "compose_install", Confirm: true}); err != nil || fake.last != "compose_install" {
		t.Fatalf("compose install dispatch = %q, %v", fake.last, err)
	}
	if _, err := executeRequest(context.Background(), fake, protocol.DockerRequest{Action: "compose_uninstall", Confirm: true}); err != nil || fake.last != "compose_uninstall" {
		t.Fatalf("compose uninstall dispatch = %q, %v", fake.last, err)
	}
}

func TestExecuteRequestPreservesStartConfirmationForAgentBroker(t *testing.T) {
	fake := &recordingExecutor{}
	request := protocol.DockerRequest{Action: "start", ContainerID: "0123456789ab", Confirm: true}
	if _, err := executeRequest(context.Background(), fake, request); err != nil {
		t.Fatalf("confirmed start dispatch failed: %v", err)
	}
	if fake.lastRequest.Action != "start" || fake.lastRequest.ContainerID != request.ContainerID || !fake.lastRequest.Confirm {
		t.Fatalf("start dispatch lost confirmation or target: got %+v want %+v", fake.lastRequest, request)
	}
}

type recordingExecutor struct {
	last        string
	lastRequest protocol.DockerRequest
}

func (r *recordingExecutor) AccessMode() string { return "test" }
func (r *recordingExecutor) response(action string) (protocol.DockerResponse, error) {
	r.last = action
	return protocol.DockerResponse{Success: true}, nil
}
func (r *recordingExecutor) Status(context.Context) (protocol.DockerResponse, error) {
	return r.response("status")
}
func (r *recordingExecutor) ListContainers(context.Context) (protocol.DockerResponse, error) {
	return r.response("containers")
}
func (r *recordingExecutor) InspectContainer(context.Context, string) (protocol.DockerResponse, error) {
	return r.response("inspect")
}
func (r *recordingExecutor) CreateContainer(context.Context, protocol.DockerRequest) (protocol.DockerResponse, error) {
	return r.response("create")
}
func (r *recordingExecutor) StartContainer(_ context.Context, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	r.lastRequest = request
	return r.response("start")
}
func (r *recordingExecutor) StopContainer(context.Context, string) (protocol.DockerResponse, error) {
	return r.response("stop")
}
func (r *recordingExecutor) RestartContainer(context.Context, string) (protocol.DockerResponse, error) {
	return r.response("restart")
}
func (r *recordingExecutor) RemoveContainer(context.Context, string) (protocol.DockerResponse, error) {
	return r.response("remove")
}
func (r *recordingExecutor) RemoveImage(context.Context, string) (protocol.DockerResponse, error) {
	return r.response("image_remove")
}
func (r *recordingExecutor) ListImages(context.Context) (protocol.DockerResponse, error) {
	return r.response("images")
}
func (r *recordingExecutor) ListVolumes(context.Context) (protocol.DockerResponse, error) {
	return r.response("volumes")
}
func (r *recordingExecutor) ListNetworks(context.Context) (protocol.DockerResponse, error) {
	return r.response("networks")
}
func (r *recordingExecutor) InspectNetwork(context.Context, string) (protocol.DockerResponse, error) {
	return r.response("network_inspect")
}
func (r *recordingExecutor) CreateNetwork(context.Context, string, string) (protocol.DockerResponse, error) {
	return r.response("network_create")
}
func (r *recordingExecutor) RemoveNetwork(context.Context, string) (protocol.DockerResponse, error) {
	return r.response("network_remove")
}
func (r *recordingExecutor) ContainerLogs(context.Context, string, int) (protocol.DockerResponse, error) {
	return r.response("logs")
}
func (r *recordingExecutor) InstallCompose(context.Context) (protocol.DockerResponse, error) {
	return r.response("compose_install")
}
func (r *recordingExecutor) UninstallCompose(context.Context) (protocol.DockerResponse, error) {
	return r.response("compose_uninstall")
}
func (r *recordingExecutor) ComposeAction(context.Context, string, string) (protocol.DockerResponse, error) {
	return r.response("compose_ps")
}
