package dockerbroker

import (
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
	"strings"
	"testing"
)

func TestNormalManagedContainerSharesAdministratorPolicy(t *testing.T) {
	r := protocol.DockerRequest{Action: "create", Confirm: true, ContainerName: "my-site", ProjectOwner: "member-1", ImageRef: "busybox:1.36", CommandProfile: dockerpolicy.ManagedCommandProfile, CPUMilli: 100, MemoryMiB: 64, Ports: []string{"127.0.0.1:43128:8080"}, Command: []string{"httpd", "-f", "-p", "8080", "-h", "/data"}, DataTarget: "/data"}
	args, _, directory, err := ManagedContainerPlan(r, DefaultProjectPolicy(), "/protected")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, value := range []string{"--name my-site", "--cap-drop ALL", "--user 65534:65534", "--publish 127.0.0.1:43128:8080", "--volume " + directory + "/data:/data:rw", "busybox:1.36 httpd -f"} {
		if !strings.Contains(joined, value) {
			t.Fatalf("missing %q in %q", value, joined)
		}
	}
	if strings.Contains(joined, "--entrypoint /bin/sh") || strings.Contains(joined, "acceptance-hold") {
		t.Fatal("normal application replaced by test hold loop")
	}
	other := r
	other.ProjectOwner = "member-2"
	_, _, otherDir, err := ManagedContainerPlan(other, DefaultProjectPolicy(), "/protected")
	if err != nil || otherDir == directory {
		t.Fatal("data directories not owner-bound")
	}
	for _, mutate := range []func(*protocol.DockerRequest){
		func(r *protocol.DockerRequest) { r.ImageRef = "attacker.example/image:1" },
		func(r *protocol.DockerRequest) { r.Ports = []string{"127.0.0.1:22:8080"} },
		func(r *protocol.DockerRequest) { r.Ports = []string{"127.0.0.1:43128:8080", "127.0.0.1:43128:8081"} },
		func(r *protocol.DockerRequest) { r.DataTarget = "/var/run/docker.sock" },
		func(r *protocol.DockerRequest) { r.DataTarget = "/proc" },
		func(r *protocol.DockerRequest) { r.CPUMilli = 501 },
		func(r *protocol.DockerRequest) { r.ProjectOwner = "" },
	} {
		unsafe := r
		mutate(&unsafe)
		if _, _, _, err := ManagedContainerPlan(unsafe, DefaultProjectPolicy(), "/protected"); err == nil {
			t.Fatalf("unsafe configuration accepted: %+v", unsafe)
		}
	}
}
