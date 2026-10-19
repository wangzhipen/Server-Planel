package docker

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestControllerAuthorizesHostBeforeAgentAvailability(t *testing.T) {
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "allowed", Name: "Allowed", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "denied", Name: "Denied", ConnectionMode: "agent", Enabled: true},
	)
	resolver := hosts.NewAccessResolver(repository, map[string][]string{"member": {"allowed"}})
	controller := &Controller{Hosts: resolver}

	if _, err := controller.Execute(context.Background(), hosts.User{ID: "member", Role: "member"}, "denied", protocol.DockerRequest{Action: "status"}); !errors.Is(err, ErrDenied) {
		t.Fatalf("unauthorized Docker host error = %v, want %v", err, ErrDenied)
	}
	if _, err := controller.Refresh(context.Background(), hosts.User{ID: "member", Role: "member"}, "denied"); !errors.Is(err, ErrDenied) {
		t.Fatalf("unauthorized Docker refresh error = %v, want %v", err, ErrDenied)
	}
	if _, err := controller.Execute(context.Background(), hosts.User{ID: "member", Role: "member"}, "allowed", protocol.DockerRequest{Action: "status"}); !errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("authorized host without Agent error = %v, want %v", err, ErrAgentUnavailable)
	}
}

func TestControllerRejectsUnknownContainerBeforeAgentExecution(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "allowed", Name: "Allowed", ConnectionMode: "agent", Enabled: true})
	resolver := hosts.NewAccessResolver(repository, nil)
	store := NewMemoryStore()
	service := NewService(store)
	if err := service.Replace(context.Background(), "allowed", Host{Status: "running", Installed: true, Running: true}, []Container{{ContainerID: "known", Name: "web"}}, nil); err != nil {
		t.Fatal(err)
	}
	controller := &Controller{Hosts: resolver, Store: service}
	_, err := controller.Execute(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "allowed", protocol.DockerRequest{Action: "stop", ContainerID: "forged", Confirm: true})
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("unknown container error = %v, want %v", err, ErrDenied)
	}
}

func TestControllerRejectsNonLinuxAgentEvenIfCapabilityIsForged(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "windows", Name: "Windows", ConnectionMode: "agent", OS: "windows", Enabled: true})
	resolver := hosts.NewAccessResolver(repository, nil)
	controller := &Controller{Hosts: resolver, Agents: agentReader{record: agent.Record{HostID: "windows", Status: "online", Identity: protocol.Identity{OS: "windows", Capabilities: []string{Capability}}}}}
	if _, err := controller.Execute(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "windows", protocol.DockerRequest{Action: "status"}); !errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("Windows Agent Docker error = %v, want %v", err, ErrAgentUnavailable)
	}
}

func TestControllerSelectsDirectSSHExecutorForDirectHost(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "direct", Name: "Direct", ConnectionMode: "direct", OS: "linux", Enabled: true})
	resolver := hosts.NewAccessResolver(repository, nil)
	controller := &Controller{Hosts: resolver}
	if _, err := controller.Execute(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct", protocol.DockerRequest{Action: "status"}); !errors.Is(err, ErrSSHUnavailable) {
		t.Fatalf("direct Docker executor error = %v, want %v", err, ErrSSHUnavailable)
	}
}

func TestControllerAllowsUnknownOSForDirectSSHHost(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "direct-unknown", Name: "Direct", ConnectionMode: "direct", OS: "unknown", Enabled: true})
	resolver := hosts.NewAccessResolver(repository, nil)
	controller := &Controller{Hosts: resolver}
	if _, err := controller.Execute(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct-unknown", protocol.DockerRequest{Action: "status"}); !errors.Is(err, ErrSSHUnavailable) {
		t.Fatalf("unknown-OS direct Docker error = %v, want %v", err, ErrSSHUnavailable)
	}
}

func TestControllerValidatesDirectComposeAgainstAuthenticatedHomeRoot(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "direct", Name: "Direct", ConnectionMode: "direct", OS: "linux", Enabled: true})
	resolver := hosts.NewAccessResolver(repository, nil)
	controller := &Controller{
		Hosts:        resolver,
		ComposeRoots: []string{"/opt/server-panel/compose"},
		ComposeRootResolver: func(_ context.Context, _ hosts.User, hostID string) (string, error) {
			if hostID != "direct" {
				t.Fatalf("resolver received unexpected host %q", hostID)
			}
			return "/home/ubuntu/.local/share/server-panel/compose", nil
		},
	}
	user := hosts.User{ID: "admin", Role: "admin"}
	request := protocol.DockerRequest{Action: "compose_up", ComposeFile: "/home/ubuntu/.local/share/server-panel/compose/deployments/task/compose.yaml", Confirm: true}
	if err := controller.ValidateRequestForHost(context.Background(), user, "direct", request); err != nil {
		t.Fatalf("authenticated home compose path rejected: %v", err)
	}
	request.ComposeFile = "/home/ubuntu/.local/share/server-panel/compose/../.ssh/authorized_keys"
	if err := controller.ValidateRequestForHost(context.Background(), user, "direct", request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("traversal compose path error = %v, want ErrInvalid", err)
	}
	request.ComposeFile = "/home/ubuntu/.ssh/authorized_keys"
	if err := controller.ValidateRequestForHost(context.Background(), user, "direct", request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("outside managed root error = %v, want ErrInvalid", err)
	}
}

func TestControllerRejectsDockerTaskWhenAccessModeDrifts(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "direct", Name: "Direct", ConnectionMode: "direct", OS: "linux", Enabled: true})
	resolver := hosts.NewAccessResolver(repository, nil)
	controller := &Controller{Hosts: resolver}
	if _, err := controller.ExecuteWithMode(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct", "agent", protocol.DockerRequest{Action: "status"}); !errors.Is(err, ErrAccessModeChanged) {
		t.Fatalf("mode drift error = %v, want %v", err, ErrAccessModeChanged)
	}
	if _, err := controller.RefreshWithMode(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct", "agent"); !errors.Is(err, ErrAccessModeChanged) {
		t.Fatalf("refresh mode drift error = %v, want %v", err, ErrAccessModeChanged)
	}
}

type auditCapture struct{ events []audit.Event }

type agentReader struct{ record agent.Record }

func (r agentReader) ByHost(context.Context, string) (agent.Record, error) { return r.record, nil }

func (s *auditCapture) Record(_ context.Context, event audit.Event) error {
	s.events = append(s.events, event)
	return nil
}

func (s *auditCapture) Summary(context.Context, audit.Filter) (audit.Summary, error) {
	return audit.Summary{}, nil
}

func (s *auditCapture) List(context.Context, audit.Filter) ([]audit.Event, error) {
	return append([]audit.Event(nil), s.events...), nil
}

func TestDockerAuditActionsStoreOnlySecretFreeMetadata(t *testing.T) {
	capture := &auditCapture{}
	service := audit.NewService(capture)
	for _, action := range []string{"docker.view", "docker.start", "docker.stop", "docker.remove", "docker.logs.view"} {
		if err := service.Record(context.Background(), audit.Event{UserID: "member", Action: action, HostID: "host-1", Target: "container-1", Outcome: "success", Message: "docker operation completed"}); err != nil {
			t.Fatalf("audit %s: %v", action, err)
		}
	}
	if len(capture.events) != 5 {
		t.Fatalf("captured Docker audit events = %d", len(capture.events))
	}
	for _, event := range capture.events {
		if strings.Contains(strings.ToLower(event.Message+event.Target), "password") || strings.Contains(strings.ToLower(event.Message+event.Target), "token") || strings.Contains(strings.ToLower(event.Message+event.Target), "secret") {
			t.Fatalf("secret leaked into Docker audit event: %#v", event)
		}
	}
}

func TestLinuxIdentityAcceptsConcreteDistributions(t *testing.T) {
	for _, value := range []string{"CentOS 7 x86_64", "Ubuntu 24.04", "Rocky Linux 9", "Alpine 3.20"} {
		if !linuxIdentity(value, "") {
			t.Fatalf("linuxIdentity(%q) = false", value)
		}
	}
	if linuxIdentity("Windows Server 2022", "") {
		t.Fatal("Windows identity must not be treated as Linux")
	}
}
