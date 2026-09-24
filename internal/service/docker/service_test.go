package docker

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type fakeController struct {
	validated bool
	refreshed bool
	acted     bool
}

func (f *fakeController) ValidateRequest(protocol.DockerRequest) error {
	f.validated = true
	return nil
}

func (f *fakeController) Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error) {
	f.acted = true
	return protocol.DockerResponse{Success: true, Output: "ok"}, nil
}

func (f *fakeController) Refresh(context.Context, hosts.User, string) (core.Snapshot, error) {
	f.refreshed = true
	return core.Snapshot{Host: core.Host{Status: "running", Running: true}}, nil
}
func (f *fakeController) ExecuteWithMode(ctx context.Context, user hosts.User, hostID, _ string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	return f.Execute(ctx, user, hostID, request)
}
func (f *fakeController) RefreshWithMode(ctx context.Context, user hosts.User, hostID, _ string) (core.Snapshot, error) {
	return f.Refresh(ctx, user, hostID)
}

type fakeAccess struct{}

func (fakeAccess) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host-1", Enabled: true}, nil
}

func TestServiceKeepsAuthorizationAndControllerBehindSmallInterface(t *testing.T) {
	controller := &fakeController{}
	service := NewService(controller, fakeAccess{}, nil, nil)

	if _, err := service.Snapshot(context.Background(), hosts.User{ID: "u1"}, "host-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Action(context.Background(), hosts.User{ID: "u1"}, "host-1", protocol.DockerRequest{Action: "status"}); err != nil {
		t.Fatal(err)
	}
	if !controller.refreshed || !controller.validated || !controller.acted {
		t.Fatalf("service did not use the controller seam: %+v", controller)
	}
}

func TestVerifyMutationRejectsUnverifiedDockerState(t *testing.T) {
	created := protocol.DockerRequest{Action: "create", ContainerName: "server-panel-acceptance-test"}
	if err := VerifyMutation(core.Snapshot{Containers: []core.Container{{ContainerID: "abc", Name: "server-panel-acceptance-test", Status: "Created"}}}, created); err != nil {
		t.Fatalf("created acceptance container was not verified: %v", err)
	}
	if err := VerifyMutation(core.Snapshot{}, created); err == nil {
		t.Fatal("missing created container was accepted")
	}
	if err := VerifyMutation(core.Snapshot{Containers: []core.Container{{ContainerID: "abc", Name: "server-panel-acceptance-test", Status: "Exited (0)"}}}, protocol.DockerRequest{Action: "start", ContainerID: "abc"}); err == nil {
		t.Fatal("stopped container was accepted as started")
	}
	if err := VerifyMutation(core.Snapshot{Containers: []core.Container{{ContainerID: "abc", Name: "server-panel-acceptance-test", Status: "Up 2 seconds"}}}, protocol.DockerRequest{Action: "remove", ContainerID: "abc"}); err == nil {
		t.Fatal("remaining container was accepted as removed")
	}
}

func TestSafeDockerExecutionFailureAllowsOnlyClosedDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "broker ownership", err: errors.New("container is not Panel-managed or is unavailable"), want: "Docker container is not managed by Server Panel or is unavailable"},
		{name: "safe broker classification", err: errors.New("Docker host denied the operation"), want: "Docker host denied the operation"},
		{name: "broker policy denial", err: errors.New("restricted Docker broker rejected the request"), want: "Restricted Docker broker rejected the request"},
		{name: "broker action denial", err: errors.New("Docker operation is not allowed by the restricted broker"), want: "Docker broker rejected the requested action"},
		{name: "agent unavailable", err: errors.New("docker agent is unavailable"), want: "Docker Agent is unavailable"},
		{name: "untrusted host error", err: errors.New("OCI runtime failed at /private/path token=secret"), want: "Docker operation failed"},
		{name: "nil", err: nil, want: "Docker operation failed"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := safeDockerExecutionFailure(test.err); got != test.want {
				t.Fatalf("safeDockerExecutionFailure() = %q, want %q", got, test.want)
			}
		})
	}
}
