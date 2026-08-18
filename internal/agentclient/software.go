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

const softwareHelperBinary = "/usr/local/bin/server-panel-v4-agent"
const softwareDefaultTargetDir = "/opt/server-panel/software"

var softwareCatalogIDs = map[string]struct{}{
	"apache": {}, "php": {}, "java": {}, "python": {}, "nodejs": {}, "nginx": {}, "tomcat": {}, "mysql": {}, "postgresql": {}, "mongodb": {}, "redis": {}, "memcached": {}, "rabbitmq": {}, "kafka": {}, "zookeeper": {}, "elasticsearch": {}, "docker": {},
}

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
	command, args, err := softwareCommand(request)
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

func softwareCommand(request protocol.SoftwareRequest) (string, []string, error) {
	if err := validateSoftwareRequest(request); err != nil {
		return "", nil, err
	}
	if request.Operation == "preflight" {
		return fixedSoftwarePackageCommand(request)
	}
	if runtime.GOOS == "linux" {
		return "sudo", []string{"-n", softwareHelperBinary, "software-helper", request.Operation, strings.TrimSpace(request.Software), request.Version}, nil
	}
	return fixedSoftwarePackageCommand(request)
}

func fixedSoftwareCommand(request protocol.SoftwareRequest) (string, []string, error) {
	return fixedSoftwarePackageCommand(request)
}

func validateSoftwareRequest(request protocol.SoftwareRequest) error {
	if request.Operation != "install" && request.Operation != "uninstall" && request.Operation != "preflight" || request.Version != "system" {
		return errSoftwareInvalid
	}
	if target := strings.TrimSpace(request.TargetDir); target != "" && target != softwareDefaultTargetDir {
		return errSoftwareInvalid
	}
	if _, ok := softwareCatalogIDs[strings.TrimSpace(request.Software)]; !ok {
		return errSoftwareInvalid
	}
	return nil
}

func fixedSoftwarePackageCommand(request protocol.SoftwareRequest) (string, []string, error) {
	if err := validateSoftwareRequest(request); err != nil {
		return "", nil, err
	}
	if request.Operation == "preflight" {
		if runtime.GOOS == "windows" {
			return "winget", []string{"--version"}, nil
		}
		return "/bin/sh", []string{"-c", "command -v apt-get >/dev/null 2>&1 || command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1 || command -v apk >/dev/null 2>&1"}, nil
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

// ValidateSoftwareHelperArgs validates the only arguments accepted by the
// privileged helper. It intentionally accepts no command, package, or path
// supplied by a caller.
func ValidateSoftwareHelperArgs(args []string) (protocol.SoftwareRequest, error) {
	if len(args) != 3 {
		return protocol.SoftwareRequest{}, errSoftwareInvalid
	}
	request := protocol.SoftwareRequest{Operation: args[0], Software: args[1], Version: args[2]}
	if err := validateSoftwareRequest(request); err != nil {
		return protocol.SoftwareRequest{}, err
	}
	if _, _, err := fixedSoftwarePackageCommand(request); err != nil {
		return protocol.SoftwareRequest{}, err
	}
	return request, nil
}

// SoftwareHelperCommand returns the fixed package-manager command executed by
// the root-only helper, without invoking a shell on the caller's behalf.
func SoftwareHelperCommand(args []string) (string, []string, error) {
	request, err := ValidateSoftwareHelperArgs(args)
	if err != nil {
		return "", nil, err
	}
	return fixedSoftwarePackageCommand(request)
}

// SoftwareHelperSudoers returns exact sudoers command entries for the closed
// software catalog. No wildcard arguments are used.
func SoftwareHelperSudoers() string {
	ids := []string{"apache", "php", "java", "python", "nodejs", "nginx", "tomcat", "mysql", "postgresql", "mongodb", "redis", "memcached", "rabbitmq", "kafka", "zookeeper", "elasticsearch", "docker"}
	parts := make([]string, 0, len(ids)*2)
	for _, operation := range []string{"install", "uninstall"} {
		for _, id := range ids {
			parts = append(parts, softwareHelperBinary+" software-helper "+operation+" "+id+" system")
		}
	}
	return "server-panel-v4-agent ALL=(root) NOPASSWD: " + strings.Join(parts, ", ") + "\n"
}
