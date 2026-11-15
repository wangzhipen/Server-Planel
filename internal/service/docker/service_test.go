package docker

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/dockerbroker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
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

type projectRetryController struct {
	*fakeController
	projectName  string
	owner        string
	serviceState string
}

func (f *projectRetryController) ExecuteWithMode(_ context.Context, _ hosts.User, _ string, _ string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	f.request = request
	f.acted = true
	switch request.Action {
	case "project_read":
		return protocol.DockerResponse{Success: true, Output: `{"composeContent":"services:\n  web: {}\n  worker: {}\n"}`}, nil
	case "project_ps":
		name, _ := dockerbroker.ProjectRuntimeName(f.owner, f.projectName)
		return protocol.DockerResponse{Success: true, Output: fmt.Sprintf(`[{"Name":"web-1","Service":"web","Project":%q,"State":%q},{"Name":"worker-1","Service":"worker","Project":%q,"State":"running"}]`, name, f.serviceState, name)}, nil
	default:
		return protocol.DockerResponse{Success: true}, nil
	}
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

type deniedAccess struct{}

func (deniedAccess) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{}, core.ErrDenied
}

func TestPolicyReadStillRequiresHostAuthorization(t *testing.T) {
	c := &fakeController{}
	s := NewService(c, deniedAccess{}, nil, nil)
	for _, role := range []string{"member", "admin"} {
		_, err := s.Action(context.Background(), hosts.User{ID: "unauthorized", Role: role}, "private-host", protocol.DockerRequest{Action: "project_policy_get"})
		if !errors.Is(err, core.ErrDenied) || c.acted {
			t.Fatal("policy read bypassed host authorization")
		}
	}
}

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

func TestManagedProjectRestartIsTrackedAndVerified(t *testing.T) {
	if !IsTrackedMutation("project_restart") {
		t.Fatal("managed project restart must have a durable Task Center record")
	}
	request := protocol.DockerRequest{
		Action: "project_restart", ProjectOwner: "u1", ProjectName: "site",
		ComposeContent: "services:\n  web: {}\n  worker: {}\n",
	}
	runtimeName, err := dockerbroker.ProjectRuntimeName(request.ProjectOwner, request.ProjectName)
	if err != nil {
		t.Fatal(err)
	}
	allRunning := fmt.Sprintf(`[{"Name":"web-1","Service":"web","Project":%q,"State":"running"},{"Name":"worker-1","Service":"worker","Project":%q,"State":"running"}]`, runtimeName, runtimeName)
	if err := VerifyProjectMutation(request, allRunning); err != nil {
		t.Fatalf("verified restart was rejected: %v", err)
	}
	for _, output := range []string{
		`[]`,
		fmt.Sprintf(`[{"Name":"web-1","Service":"web","Project":%q,"State":"running"}]`, runtimeName),
		fmt.Sprintf(`[{"Name":"web-1","Service":"web","Project":%q,"State":"exited"},{"Name":"worker-1","Service":"worker","Project":%q,"State":"running"}]`, runtimeName, runtimeName),
	} {
		if err := VerifyProjectMutation(request, output); err == nil {
			t.Fatalf("unverified restart state was accepted: %s", output)
		}
	}
}

func TestDockerRetryUsesProjectLifecycleVerification(t *testing.T) {
	for _, test := range []struct {
		name         string
		serviceState string
		want         taskcenter.Status
	}{
		{name: "running services succeed", serviceState: "running", want: taskcenter.Success},
		{name: "stopped service fails", serviceState: "exited", want: taskcenter.Failed},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			db, err := migration.Open(filepath.Join(t.TempDir(), "tasks.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('app-owner','app-owner','admin','salt','hash',1,'now','now')`); err != nil {
				t.Fatal(err)
			}
			tasks := taskcenter.NewService(taskcenter.NewSQLiteStore(db.Database()))
			request := protocol.DockerRequest{Action: "project_restart", ProjectName: "app-site", Confirm: true}
			sourceID := taskcenter.EncodeDockerSourceWithMode("host-1", "ssh", request)
			previous, err := tasks.Create(ctx, taskcenter.Task{UserID: "app-owner", Source: taskcenter.SourceDocker, SourceID: sourceID, HostID: "host-1", Name: "Application restart"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tasks.Transition(ctx, "app-owner", "admin", previous.ID, taskcenter.Running, "started"); err != nil {
				t.Fatal(err)
			}
			if _, err = tasks.Transition(ctx, "app-owner", "admin", previous.ID, taskcenter.Failed, "previous verification failed"); err != nil {
				t.Fatal(err)
			}
			controller := &projectRetryController{fakeController: &fakeController{}, projectName: request.ProjectName, owner: "app-owner", serviceState: test.serviceState}
			runtime := NewService(controller, fakeAccess{}, tasks, nil)
			tasks.RetrySource = func(retryCtx context.Context, _ taskcenter.Task, reserved taskcenter.Task) (taskcenter.Task, error) {
				return runtime.RunRetry(retryCtx, hosts.User{ID: "app-owner", Role: "admin"}, reserved)
			}
			retried, err := tasks.Retry(ctx, "app-owner", "admin", previous.ID)
			if err != nil {
				t.Fatalf("Retry() error=%v", err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				retried, err = tasks.Get(ctx, "app-owner", "admin", retried.ID)
				if err != nil {
					t.Fatal(err)
				}
				if retried.Terminal() {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if retried.Status != test.want {
				t.Fatalf("retry status=%s want=%s task=%+v", retried.Status, test.want, retried)
			}
			if !controller.acted || controller.request.Action != "project_read" {
				t.Fatalf("retry did not use the verified project execution path: %+v", controller)
			}
		})
	}
}

func TestManagedProjectDeleteRequiresVerifiedAbsence(t *testing.T) {
	if !IsTrackedMutation("project_delete") {
		t.Fatal("managed project data deletion must have a durable Task Center record")
	}
	request := protocol.DockerRequest{Action: "project_delete", ProjectOwner: "u1", ProjectName: "site", Confirm: true}
	if err := VerifyProjectMutation(request, `{"exists":false}`); err != nil {
		t.Fatalf("verified absence was rejected: %v", err)
	}
	for _, output := range []string{`{"exists":true}`, `{}`, `not-json`, ""} {
		if err := VerifyProjectMutation(request, output); err == nil {
			t.Fatalf("unverified deletion was accepted: %s", output)
		}
	}
}

func TestManagedProjectUninstallRequiresTheRequestedFinalState(t *testing.T) {
	if !IsTrackedMutation("project_uninstall") {
		t.Fatal("managed project uninstall must have a durable Task Center record")
	}
	request := protocol.DockerRequest{Action: "project_uninstall", ProjectOwner: "u1", ProjectName: "site", Confirm: true, DeleteData: true}
	if err := VerifyProjectMutation(request, `{"exists":false}`); err != nil {
		t.Fatalf("deleted project state was rejected: %v", err)
	}
	for _, output := range []string{`{"exists":true}`, `{}`, `not-json`, ""} {
		if VerifyProjectMutation(request, output) == nil {
			t.Fatalf("data deletion was accepted without verified absence: %s", output)
		}
	}

	request.DeleteData = false
	if err := VerifyProjectMutation(request, `[]`); err != nil {
		t.Fatalf("containers-down state was rejected: %v", err)
	}
	for _, output := range []string{`[{"Name":"worker","Project":"server-panel-managed","State":"running"}]`, `not-json`, `{}`} {
		if VerifyProjectMutation(request, output) == nil {
			t.Fatalf("uninstall with running or unknown containers was accepted: %s", output)
		}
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
		{name: "managed budget", err: errors.New("Live memory or cumulative managed resource budget is insufficient"), want: "Live memory or cumulative managed resource budget is insufficient"},
		{name: "managed image policy", err: errors.New("Container exceeds the approved image, resource, port or data directory policy"), want: "Container exceeds the approved image, resource, port or data directory policy"},
		{name: "appended private policy output", err: errors.New("Container exceeds the approved image, resource, port or data directory policy: token=secret"), want: "Docker operation failed"},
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

func TestProjectPrincipalIsServerOwnedAndPolicyWriteAdminOnly(t *testing.T) {
	c := &fakeController{}
	s := NewService(c, fakeAccess{}, nil, nil)
	_, err := s.Action(context.Background(), hosts.User{ID: "current", Role: "member"}, "host-1", protocol.DockerRequest{Action: "project_read", ProjectOwner: "victim", ProjectName: "site"})
	if err != nil || c.request.ProjectOwner != "current" {
		t.Fatalf("principal not overwritten: %v %+v", err, c.request)
	}
	c.acted = false
	_, err = s.Action(context.Background(), hosts.User{ID: "current", Role: "member"}, "host-1", protocol.DockerRequest{Action: "project_policy_get"})
	if err != nil || !c.acted {
		t.Fatal("authorized member cannot inspect approved resource policy")
	}
	c.acted = false
	_, err = s.Action(context.Background(), hosts.User{ID: "current", Role: "member"}, "host-1", protocol.DockerRequest{Action: "project_policy_set", Confirm: true})
	if !errors.Is(err, core.ErrDenied) || c.acted {
		t.Fatal("member policy write bypass")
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

// A container task was titled by its id ("停止容器 106481e282fa", found in
// acceptance, r390). The name the page sends is used for container actions
// only; without one the id stays.
func TestDockerTaskNamesContainersByName(t *testing.T) {
	cases := map[string]protocol.DockerRequest{
		"Docker stop sp-test-bb":    {Action: "stop", ContainerID: "106481e282fa", ContainerName: "sp-test-bb"},
		"Docker stop 106481e282fa":  {Action: "stop", ContainerID: "106481e282fa"},
		"Docker create web":         {Action: "create", ContainerName: "web"},
		"Docker network_create lan": {Action: "network_create", ContainerName: "ignored", NetworkName: "lan"},
	}
	for want, request := range cases {
		if got := dockerTaskName(request); got != want {
			t.Errorf("%+v: %q, want %q", request, got, want)
		}
	}
}
