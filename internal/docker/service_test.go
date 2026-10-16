package docker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestValidateRequestRejectsShellAndUnsafeTargets(t *testing.T) {
	for _, request := range []protocol.DockerRequest{
		{Action: "docker ps"},
		{Action: "logs", ContainerID: "id;rm"},
		{Action: "start", ContainerID: "container-id"},
		{Action: "stop", ContainerID: "container-id"},
		{Action: "restart", ContainerID: "container-id"},
		{Action: "compose_ps", ComposeFile: "../compose.yml"},
		{Action: "remove", ContainerID: "safe"},
	} {
		if ValidateRequest(request) == nil {
			t.Fatalf("request %#v must be rejected", request)
		}
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "remove", ContainerID: "safe", Confirm: true}); err != nil {
		t.Fatalf("safe remove rejected: %v", err)
	}
	for _, action := range []string{"start", "stop", "restart"} {
		if err := ValidateRequest(protocol.DockerRequest{Action: action, ContainerID: "container-id", Confirm: true}); err != nil {
			t.Fatalf("confirmed %s rejected: %v", action, err)
		}
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "compose_ps", ComposeFile: "/opt/server-panel/compose/stack.yml"}); err != nil {
		t.Fatalf("default compose root rejected: %v", err)
	}
	// Existing projects elsewhere are managed in place, but only standard
	// compose file names outside system directories.
	if err := ValidateRequest(protocol.DockerRequest{Action: "compose_up", ComposeFile: "/srv/other/compose.yml", Confirm: true}); err != nil {
		t.Fatalf("existing compose project rejected: %v", err)
	}
	for _, path := range []string{"/srv/other/stack.yml", "/etc/app/compose.yml", "/compose.yml", "/root/app/docker-compose.yml", "/srv/../etc/compose.yml"} {
		if err := ValidateRequest(protocol.DockerRequest{Action: "compose_up", ComposeFile: path, Confirm: true}); err == nil {
			t.Fatalf("compose path %s was accepted", path)
		}
	}
	if err := ValidateRequestWithRoots(protocol.DockerRequest{Action: "compose_down", ComposeFile: "/srv/panel/compose.yml", Confirm: true}, []string{"/srv/panel"}); err != nil {
		t.Fatalf("configured compose root rejected: %v", err)
	}
	for _, action := range []string{"compose_services", "compose_pull", "compose_start", "compose_stop", "compose_restart"} {
		request := protocol.DockerRequest{Action: action, ComposeFile: "/srv/panel/compose.yml", Confirm: action != "compose_services"}
		if err := ValidateRequestWithRoots(request, []string{"/srv/panel"}); err != nil {
			t.Fatalf("%s validation=%v", action, err)
		}
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "image_remove", ImageID: "sha256:abc", Confirm: true}); err != nil {
		t.Fatalf("image removal rejected: %v", err)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "volumes"}); err != nil {
		t.Fatalf("volume listing rejected: %v", err)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "networks"}); err != nil {
		t.Fatalf("network listing rejected: %v", err)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "network_create", NetworkName: "panel-net", NetworkDriver: "bridge", Confirm: true}); err != nil {
		t.Fatalf("network creation rejected: %v", err)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "network_remove", NetworkID: "panel-net", Confirm: true}); err != nil {
		t.Fatalf("network removal rejected: %v", err)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "network_remove", NetworkID: "panel-net"}); err == nil {
		t.Fatal("network removal without confirmation was accepted")
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "compose_install"}); err == nil {
		t.Fatal("compose installation without confirmation was accepted")
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "compose_install", Confirm: true}); err != nil {
		t.Fatalf("confirmed compose installation rejected: %v", err)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "compose_validate", ComposeFile: "/opt/server-panel/compose/stack.yml"}); err != nil {
		t.Fatalf("compose validation rejected: %v", err)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "health_http", HealthURL: "http://127.0.0.1:8088/", HealthMethod: "GET", ExpectedStatus: 200, HealthTimeout: 5}); err != nil {
		t.Fatalf("loopback HTTP health probe rejected: %v", err)
	}
	if err := ValidateRequest(protocol.DockerRequest{Action: "health_tcp", HealthURL: "tcp://127.0.0.1:8088", HealthTimeout: 5}); err != nil {
		t.Fatalf("loopback TCP health probe rejected: %v", err)
	}
	for _, request := range []protocol.DockerRequest{
		{Action: "health_http", HealthURL: "http://10.0.0.1:8088/", ExpectedStatus: 200},
		{Action: "health_http", HealthURL: "http://127.0.0.1:8088/", ExpectedStatus: 200, HealthMethod: "POST"},
		{Action: "health_tcp", HealthURL: "tcp://127.0.0.1:8088/path"},
	} {
		if ValidateRequest(request) == nil {
			t.Fatalf("unsafe health probe %#v was accepted", request)
		}
	}
}

func TestManagedImageValidationUsesSyntaxWithoutLegacyAcceptanceAllowlist(t *testing.T) {
	r := protocol.DockerRequest{Action: "create", Confirm: true, ContainerName: "my-project", CommandProfile: ManagedCommandProfile, ProjectOwner: "member", ImageRef: "registry.example/team/web:1.2.3", CPUMilli: 100, MemoryMiB: 64}
	if err := ValidateRequest(r); err != nil {
		t.Fatalf("normal managed image syntax rejected before broker policy: %v", err)
	}
	for _, image := range []string{"https://registry.example/web:1", "registry.example/../web:1", "web:1;id", "web", "web:1?token=secret", " web:1"} {
		r.ImageRef = image
		if err := ValidateRequest(r); err == nil {
			t.Fatalf("unsafe image accepted: %q", image)
		}
	}
	r.ImageRef = "registry.example/team/web:1.2.3"
	r.CommandProfile = AcceptanceCommandProfile
	r.ContainerName = AcceptanceContainerPrefix + "test"
	if err := ValidateRequest(r); err == nil {
		t.Fatal("legacy acceptance profile lost its closed allowlist")
	}
}

func TestManagedProjectRestartAndDeleteValidation(t *testing.T) {
	base := protocol.DockerRequest{ProjectName: "user-app", Confirm: true}
	for _, action := range []string{"project_restart", "project_delete", "project_uninstall"} {
		request := base
		request.Action = action
		if err := ValidateRequest(request); err != nil {
			t.Fatalf("confirmed %s was rejected: %v", action, err)
		}
		request.Confirm = false
		if err := ValidateRequest(request); err == nil {
			t.Fatalf("%s without confirmation was accepted", action)
		}
	}
	uninstall := base
	uninstall.Action = "project_uninstall"
	uninstall.DeleteData = true
	if err := ValidateRequest(uninstall); err != nil {
		t.Fatalf("confirmed project data deletion was rejected: %v", err)
	}
	unsafe := uninstall
	unsafe.Action = "project_down"
	if err := ValidateRequest(unsafe); err == nil {
		t.Fatal("deleteData was accepted outside project_uninstall")
	}
	read := base
	read.Action = "project_exists"
	read.Confirm = false
	if err := ValidateRequest(read); err != nil {
		t.Fatalf("read-only project existence probe was rejected: %v", err)
	}
}

func TestAcceptanceCreateAllowsOnlyExactCachedMirrorImage(t *testing.T) {
	base := protocol.DockerRequest{
		Action: "create", Confirm: true, ContainerName: AcceptanceContainerPrefix + "fixture",
		CommandProfile: AcceptanceCommandProfile, CPUMilli: MinAcceptanceCPUMilli, MemoryMiB: MinAcceptanceMemoryMiB,
	}
	base.ImageRef = "docker.m.daocloud.io/library/nginx:1.13.12-alpine"
	if err := ValidateRequest(base); err != nil {
		t.Fatalf("exact reviewed mirror image rejected: %v", err)
	}
	base.ImageRef = "docker.m.daocloud.io/library/nginx:latest"
	if err := ValidateRequest(base); err == nil {
		t.Fatal("unreviewed mirror image tag was accepted")
	}
}

func TestParseNetworksKeepsDriverScopeAndContainerIDs(t *testing.T) {
	networks := ParseNetworks(`{"ID":"abc","Name":"panel-net","Driver":"bridge","Scope":"local","Containers":{"container-1":{"Name":"web"}}}`)
	if len(networks) != 1 || networks[0].NetworkID != "abc" || networks[0].Driver != "bridge" || len(networks[0].Containers) != 1 || networks[0].Containers[0] != "container-1" {
		t.Fatalf("networks=%#v", networks)
	}
}

func TestServiceReplacesSnapshotAndRetainsRealFields(t *testing.T) {
	store := NewMemoryStore()
	service := NewService(store)
	service.Now = func() time.Time { return time.Unix(10, 0) }
	if err := service.Replace(context.Background(), "host-1", Host{Status: "running", Installed: true, Running: true, DockerVersion: "26.0", ComposeVersion: "2.27"}, []Container{{ContainerID: "abc", Name: "web", Image: "nginx", Status: "Up", Ports: "80/tcp"}}, []Image{{ImageID: "img", Repository: "nginx", Tag: "latest", Size: "10MB"}}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Snapshot(context.Background(), "host-1")
	if err != nil || !snapshot.Host.Running || snapshot.Host.AccessMode != "agent" || len(snapshot.Containers) != 1 || len(snapshot.Images) != 1 {
		t.Fatalf("snapshot=%#v err=%v", snapshot, err)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil || !strings.Contains(string(raw), `"dockerVersion":"26.0"`) || !strings.Contains(string(raw), `"accessMode":"agent"`) || !strings.Contains(string(raw), `"containerId":"abc"`) {
		t.Fatalf("snapshot JSON=%s err=%v", raw, err)
	}
}
