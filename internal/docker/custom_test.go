package docker

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestCustomCreatePolicy(t *testing.T) {
	ok := protocol.DockerRequest{Action: "create", CommandProfile: CustomCommandProfile, Confirm: true, ContainerName: "my-web", ImageRef: "nginx:1.27", Ports: []string{"8080:80", "127.0.0.1:9000:9000/tcp"}, Env: []string{"TZ=Asia/Shanghai"}, Binds: []string{"/srv/www:/usr/share/nginx/html:ro", "webdata:/data"}, RestartPolicy: "unless-stopped", MemoryMiB: 512}
	if err := ValidateRequest(ok); err != nil {
		t.Fatalf("ordinary container rejected: %v", err)
	}
	args := strings.Join(CustomRunArgs(ok), " ")
	for _, want := range []string{"run -d --name my-web", "--restart unless-stopped", "--publish 8080:80", "--env TZ=Asia/Shanghai", "--volume /srv/www:/usr/share/nginx/html:ro", "--volume webdata:/data:rw", "--memory 512m", "nginx:1.27"} {
		if !strings.Contains(args, want) {
			t.Fatalf("args %q missing %q", args, want)
		}
	}
	bad := map[string]func(*protocol.DockerRequest){
		"root mount":     func(r *protocol.DockerRequest) { r.Binds = []string{"/:/host"} },
		"etc mount":      func(r *protocol.DockerRequest) { r.Binds = []string{"/etc:/x"} },
		"socket":         func(r *protocol.DockerRequest) { r.Binds = []string{"/srv/docker.sock:/var/run/docker.sock"} },
		"panel data":     func(r *protocol.DockerRequest) { r.Binds = []string{"/opt/server-panel/data:/x"} },
		"dotdot":         func(r *protocol.DockerRequest) { r.Binds = []string{"/srv/../etc:/x"} },
		"panel name":     func(r *protocol.DockerRequest) { r.ContainerName = "server-panel-postgres" },
		"bad port":       func(r *protocol.DockerRequest) { r.Ports = []string{"70000:80"} },
		"env newline":    func(r *protocol.DockerRequest) { r.Env = []string{"A=b\nc"} },
		"restart":        func(r *protocol.DockerRequest) { r.RestartPolicy = "sometimes" },
		"unconfirmed":    func(r *protocol.DockerRequest) { r.Confirm = false },
		"image url":      func(r *protocol.DockerRequest) { r.ImageRef = "https://x/y" },
		"flag injection": func(r *protocol.DockerRequest) { r.ImageRef = "--privileged" },
	}
	for name, mutate := range bad {
		request := ok
		request.Binds = append([]string(nil), ok.Binds...)
		mutate(&request)
		if err := ValidateRequest(request); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if !PanelInfrastructureContainer("/server-panel-postgres", false) || PanelInfrastructureContainer("server-panel-app", true) || PanelInfrastructureContainer("mysql", false) {
		t.Fatal("panel infrastructure detection is wrong")
	}
	if ComposeProjectName("/srv/My.App/compose.yml") != "myapp" {
		t.Fatalf("project name = %q", ComposeProjectName("/srv/My.App/compose.yml"))
	}
}
