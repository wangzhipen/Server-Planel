package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

var errSoftwareInvalid = errors.New("software request is not allowed")

func (o *Operations) software(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	o.mu.Lock()
	_, active := o.softwareSessions[frame.SessionID]
	o.mu.Unlock()
	if !active {
		softwareResponse(frame, send, protocol.SoftwareResponse{Error: "software session is unavailable"})
		return
	}
	var request protocol.SoftwareRequest
	if err := json.Unmarshal(frame.Payload, &request); err != nil {
		softwareResponse(frame, send, protocol.SoftwareResponse{Error: errSoftwareInvalid.Error()})
		return
	}
	command, args, err := fixedSoftwareCommand(request)
	if err != nil {
		softwareResponse(frame, send, protocol.SoftwareResponse{Operation: request.Operation, Software: request.Software, Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	var output limitedOperationBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	response := protocol.SoftwareResponse{Success: err == nil, Operation: request.Operation, Software: request.Software, Output: output.String()}
	if err != nil {
		if ctx.Err() != nil {
			response.Error = "software deployment timed out"
		} else {
			response.Error = "software deployment failed"
		}
	}
	softwareResponse(frame, send, response)
}

func softwareResponse(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error, response protocol.SoftwareResponse) {
	payload, _ := json.Marshal(response)
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: payload})
}

func fixedSoftwareCommand(request protocol.SoftwareRequest) (string, []string, error) {
	if request.Operation != "install" && request.Operation != "uninstall" || request.Version != "system" {
		return "", nil, errSoftwareInvalid
	}
	if runtime.GOOS == "windows" {
		ids := map[string]string{
			"java": "EclipseAdoptium.Temurin.21.JDK", "python": "Python.Python.3.12", "nodejs": "OpenJS.NodeJS.LTS", "nginx": "nginx.nginx", "mysql": "Oracle.MySQL", "postgresql": "PostgreSQL.PostgreSQL", "redis": "Redis.Redis", "docker": "Docker.DockerDesktop",
		}
		id := ids[strings.TrimSpace(request.Software)]
		if id == "" {
			return "", nil, errSoftwareInvalid
		}
		action := "install"
		if request.Operation == "uninstall" {
			action = "uninstall"
		}
		return "winget", []string{action, "--id", id, "--exact", "--silent", "--accept-source-agreements", "--accept-package-agreements"}, nil
	}
	packages := map[string]string{"apache": "apache2", "php": "php", "java": "openjdk", "python": "python3", "nodejs": "nodejs", "nginx": "nginx", "tomcat": "tomcat", "mysql": "mysql-server", "postgresql": "postgresql", "mongodb": "mongodb", "redis": "redis-server", "memcached": "memcached", "rabbitmq": "rabbitmq-server", "kafka": "kafka", "zookeeper": "zookeeper", "elasticsearch": "elasticsearch", "docker": "docker.io"}
	name := packages[strings.TrimSpace(request.Software)]
	if name == "" {
		return "", nil, errSoftwareInvalid
	}
	verb := "install"
	if request.Operation == "uninstall" {
		verb = "remove"
	}
	command := "if command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive apt-get " + verb + " -y -- " + name + "; elif command -v dnf >/dev/null 2>&1; then dnf " + verb + " -y -- " + name + "; elif command -v yum >/dev/null 2>&1; then yum " + verb + " -y -- " + name + "; elif command -v apk >/dev/null 2>&1; then apk " + map[string]string{"install": "add --no-cache", "remove": "del"}[verb] + " " + name + "; else exit 127; fi"
	return "/bin/sh", []string{"-c", command}, nil
}
