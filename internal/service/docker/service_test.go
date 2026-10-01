package docker

import (
	"context"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/dockerbroker"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type fakeController struct {
	validated bool
	refreshed bool
	acted     bool
	request   protocol.DockerRequest
	response  protocol.DockerResponse
}

type hostAwareFakeController struct {
	*fakeController
	hostValidated bool
	validatedHost string
}

func (f *hostAwareFakeController) ValidateRequestForHost(_ context.Context, _ hosts.User, hostID string, _ protocol.DockerRequest) error {
	f.hostValidated = true
	f.validatedHost = hostID
	return nil
}

func (f *fakeController) ValidateRequest(protocol.DockerRequest) error {
	f.validated = true
	return nil
}

func (f *fakeController) Execute(_ context.Context, _ hosts.User, _ string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	f.request = request
	f.acted = true
	if f.response.Success || f.response.Logs != nil {
		return f.response, nil
	}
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

func TestServiceUsesHostAwareComposeValidationWhenAvailable(t *testing.T) {
	controller := &hostAwareFakeController{fakeController: &fakeController{}}
	service := NewService(controller, fakeAccess{}, nil, nil)
	request := protocol.DockerRequest{Action: "compose_ps", ComposeFile: "/home/ubuntu/.local/share/server-panel/compose/demo/compose.yaml"}
	if _, err := service.Action(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "host-1", request); err != nil {
		t.Fatalf("host-aware Docker action error: %v", err)
	}
	if !controller.hostValidated || controller.validatedHost != "host-1" || controller.fakeController.validated {
		t.Fatalf("service did not use host-aware validation: %+v", controller)
	}
}

func TestServiceLogsReturnsEmptyArrayWhenContainerHasNoOutput(t *testing.T) {
	controller := &fakeController{response: protocol.DockerResponse{Success: true}}
	service := NewService(controller, fakeAccess{}, nil, nil)

	logs, err := service.Logs(context.Background(), hosts.User{ID: "u1"}, "host-1", "container-1", 100)
	if err != nil {
		t.Fatal(err)
	}
	if logs == nil || len(logs) != 0 {
		t.Fatalf("Logs() = %#v, want non-nil empty slice", logs)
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

func TestVerifyComposeMutationRequiresObservedProjectLifecycle(t *testing.T) {
	request := protocol.DockerRequest{Action: "compose_up", ComposeFile: "/opt/server-panel/compose/server-panel-acceptance-smoke/compose.yml"}
	cases := []struct {
		name    string
		action  string
		output  string
		wantErr bool
	}{
		{name: "running project", action: "compose_up", output: `[{"Name":"worker","Project":"server-panel-acceptance-smoke","State":"running"}]`},
		{name: "stopped project", action: "compose_stop", output: `[{"Name":"worker","Project":"server-panel-acceptance-smoke","State":"exited"}]`},
		{name: "down project", action: "compose_down", output: `[]`},
		{name: "up missing container", action: "compose_up", output: `[]`, wantErr: true},
		{name: "down leaves container", action: "compose_down", output: `[{"Name":"worker","Project":"server-panel-acceptance-smoke","State":"exited"}]`, wantErr: true},
		{name: "wrong project", action: "compose_up", output: `[{"Name":"worker","Project":"business","State":"running"}]`, wantErr: true},
		{name: "wrong state", action: "compose_stop", output: `[{"Name":"worker","Project":"server-panel-acceptance-smoke","State":"running"}]`, wantErr: true},
		{name: "invalid output", action: "compose_up", output: `not-json`, wantErr: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request.Action = test.action
			err := VerifyComposeMutation(request, test.output)
			if (err != nil) != test.wantErr {
				t.Fatalf("VerifyComposeMutation() error = %v, wantErr %v", err, test.wantErr)
			}
		})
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
		{name: "registry diagnostic", err: errors.New("Container image registry is unreachable; check DNS and outbound HTTPS or select an approved reachable image"), want: "Container image registry is unreachable; check DNS and outbound HTTPS or select an approved reachable image"},
		{name: "untrusted registry output", err: errors.New("registry.example token=secret connection refused"), want: "Docker operation failed"},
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

func TestProjectVerificationRejectsFalseSuccess(t *testing.T) {
	r := protocol.DockerRequest{Action: "project_up", ProjectOwner: "u1", ProjectName: "site"}
	for _, output := range []string{`[]`, `not-json`, `[{"Name":"other","Project":"business","State":"running"}]`} {
		if VerifyProjectMutation(r, output) == nil {
			t.Fatal("invalid live project marked success")
		}
	}
	r.Action = "project_save"
	r.ComposeContent = "expected"
	if VerifyProjectMutation(r, `{"composeContent":"different"}`) == nil {
		t.Fatal("wrong persisted source accepted")
	}
	r.Action = "project_policy_set"
	r.BrokerPolicy = `{"images":["busybox:1.36"]}`
	if VerifyProjectMutation(r, `{"images":["unapproved:1"]}`) == nil {
		t.Fatal("wrong persisted policy accepted")
	}
}

func TestProjectSaveVerifiesUploadedFiles(t *testing.T) {
	r := protocol.DockerRequest{Action: "project_save", ComposeContent: "config", ProjectFiles: map[string]string{"index.html": "saved"}}
	for _, output := range []string{`{"composeContent":"config"}`, `{"composeContent":"config","projectFiles":{"index.html":"wrong"}}`} {
		if VerifyProjectMutation(r, output) == nil {
			t.Fatal("file mismatch marked success")
		}
	}
	if err := VerifyProjectMutation(r, `{"composeContent":"config","projectFiles":{"index.html":"saved"}}`); err != nil {
		t.Fatal(err)
	}
}

func TestProjectPrincipalIsServerOwnedAndPolicyAdminOnly(t *testing.T) {
	c := &fakeController{}
	s := NewService(c, fakeAccess{}, nil, nil)
	_, err := s.Action(context.Background(), hosts.User{ID: "current", Role: "member"}, "host-1", protocol.DockerRequest{Action: "project_read", ProjectOwner: "victim", ProjectName: "site"})
	if err != nil || c.request.ProjectOwner != "current" {
		t.Fatalf("principal not overwritten: %v %+v", err, c.request)
	}
	c.acted = false
	_, err = s.Action(context.Background(), hosts.User{ID: "current", Role: "member"}, "host-1", protocol.DockerRequest{Action: "project_policy_get"})
	if !errors.Is(err, core.ErrDenied) || c.acted {
		t.Fatal("member policy access bypass")
	}
}

func TestProjectVerificationRequiresEveryConfiguredService(t *testing.T) {
	r := protocol.DockerRequest{Action: "project_up", ProjectOwner: "u1", ProjectName: "site", ComposeContent: "services:\n  web: {}\n  worker: {}\n"}
	name, _ := dockerbroker.ProjectRuntimeName(r.ProjectOwner, r.ProjectName)
	one := fmt.Sprintf(`[{"Name":"web-1","Service":"web","Project":%q,"State":"running"}]`, name)
	if VerifyProjectMutation(r, one) == nil {
		t.Fatal("missing worker marked success")
	}
	both := fmt.Sprintf(`[{"Name":"web-1","Service":"web","Project":%q,"State":"running"},{"Name":"worker-1","Service":"worker","Project":%q,"State":"running"}]`, name, name)
	if err := VerifyProjectMutation(r, both); err != nil {
		t.Fatal(err)
	}
}
