//go:build windows

package agentclient

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
)

// Docker on Windows: Docker Desktop (Home/Pro) or Docker Engine / Mirantis
// (Server) through the same docker CLI as Linux. The Agent runs as SYSTEM,
// which may use the engine's named pipe, so no broker is needed.
//
// Compose files keep the panel's Linux paths: /opt/server-panel/compose/...
// and /etc/server-panel/compose/... live in %ProgramData%\ServerPanel\compose.

var dockerPathOnce sync.Once

// dockerDirs are where docker.exe lives when the Agent's PATH predates the
// install (Docker Desktop adds itself to PATH for new processes only).
var dockerDirs = []string{
	`C:\Program Files\Docker\Docker\resources\bin`,
	`C:\Program Files\Docker`,
	`C:\ProgramData\DockerDesktop\version-bin`,
}

// locateDocker returns docker.exe and puts its directory on this process's
// PATH so docker-compose and credential helpers next to it are found too.
func locateDocker() string {
	if path, err := exec.LookPath("docker"); err == nil {
		return path
	}
	for _, dir := range dockerDirs {
		candidate := filepath.Join(dir, "docker.exe")
		if fileExists(candidate) {
			dockerPathOnce.Do(func() {
				_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			})
			return candidate
		}
	}
	return ""
}

func composeAvailable(string) bool {
	_, _, err := installedCompose(context.Background())
	return err == nil
}

func windowsComposeRoot() string {
	return filepath.Join(os.Getenv("ProgramData"), "ServerPanel", "compose")
}

// windowsComposeFile maps a panel compose path to this host.
func windowsComposeFile(path string) string {
	clean := strings.TrimSpace(path)
	for _, root := range dockerservice.DefaultComposeRoots {
		if rest, ok := strings.CutPrefix(clean, root+"/"); ok && rest != "" && !strings.Contains(rest, "..") {
			return filepath.Join(windowsComposeRoot(), filepath.FromSlash(rest))
		}
	}
	return ""
}

func validateAgentDockerRequest(request protocol.DockerRequest) error {
	return dockerservice.ValidateRequest(request)
}

func runDockerRequest(ctx context.Context, request protocol.DockerRequest) protocol.DockerResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	if dockerservice.ValidateRequest(request) != nil {
		return protocol.DockerResponse{Error: "docker request is invalid"}
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	switch action {
	case "status":
		return windowsDockerStatus(ctx)
	case "health_http":
		return runHTTPHealth(ctx, request)
	case "health_tcp":
		return runTCPHealth(ctx, request)
	case "registry_mirrors":
		content, _ := os.ReadFile(windowsDockerDaemonConfig())
		active, _ := runCommandContext(ctx, "docker", "info", "--format", "{{json .RegistryConfig.Mirrors}}")
		response := protocol.DockerResponse{Success: true, Mirrors: dockerservice.ConfiguredMirrors(content), ActiveMirrors: dockerservice.ParseActiveMirrors(active)}
		response.RestartRequired = !dockerservice.SameMirrors(response.Mirrors, response.ActiveMirrors)
		return response
	case "compose_install", "compose_uninstall":
		return protocol.DockerResponse{Error: "Docker Compose ships with Docker Desktop / Docker Engine on Windows; install or update Docker instead"}
	}
	if locateDocker() == "" {
		return protocol.DockerResponse{Error: "docker is not installed"}
	}
	if request.ComposeFile != "" {
		mapped := windowsComposeFile(request.ComposeFile)
		if mapped == "" || !fileExists(mapped) {
			return protocol.DockerResponse{Error: "compose file not found under " + windowsComposeRoot()}
		}
		request.ComposeFile = mapped
	}
	args := dockerArgs(request)
	if len(args) == 0 {
		return protocol.DockerResponse{Error: "docker request is invalid"}
	}
	command := "docker"
	if isComposeAction(request.Action) {
		compose, err := composeCommand(ctx)
		if err != nil {
			return protocol.DockerResponse{Error: "docker compose is unavailable"}
		}
		command = compose
		if compose == "docker" {
			args = append([]string{"compose"}, args...)
		}
	}
	output, err := runCommandContext(ctx, command, args...)
	if err != nil {
		return protocol.DockerResponse{Error: safeDockerError(output)}
	}
	response := protocol.DockerResponse{Success: true, Output: output}
	switch action {
	case "containers":
		response.Containers = parseContainers(output)
		// When each container started and stopped; a failed read leaves them empty.
		if timeArgs := dockerservice.ContainerTimesArgs(response.Containers); timeArgs != nil {
			if times, timesErr := runCommandContext(ctx, "docker", timeArgs...); timesErr == nil {
				dockerservice.ApplyContainerTimes(response.Containers, times)
			}
		}
	case "images":
		response.Images = parseImages(output)
	case "volumes":
		response.Volumes = dockerservice.ParseVolumes(output)
	case "networks", "network_inspect":
		response.Networks = dockerservice.ParseNetworks(output)
		if action == "network_inspect" && len(response.Networks) == 0 {
			return protocol.DockerResponse{Error: "docker network inspect response is invalid"}
		}
	case "logs":
		response.Logs = splitDockerLogs(output)
	case "inspect":
		response.Output = sanitizeDockerInspect(output)
		if response.Output == "" {
			return protocol.DockerResponse{Error: "docker inspect response is invalid"}
		}
	case dockerservice.RecoveryInspectAction:
		response.Output = dockerservice.SanitizeRecoveryInspect(output)
		if response.Output == "" {
			return protocol.DockerResponse{Error: "docker inspect response is invalid"}
		}
	}
	return response
}

// windowsDockerDaemonConfig is Docker Engine's daemon.json on Windows
// (Docker Desktop keeps its own in the user's profile and settings UI).
func windowsDockerDaemonConfig() string {
	return filepath.Join(os.Getenv("ProgramData"), "docker", "config", "daemon.json")
}

func windowsDockerStatus(ctx context.Context) protocol.DockerResponse {
	if locateDocker() == "" {
		return protocol.DockerResponse{Success: false, Status: protocol.DockerStatus{Installed: false}, Error: "docker is not installed"}
	}
	client, err := runDockerContext(ctx, "--version")
	if err != nil {
		return protocol.DockerResponse{Success: false, Status: protocol.DockerStatus{Installed: false}, Error: "docker is not installed"}
	}
	status := protocol.DockerStatus{Installed: true, Version: parseDockerVersion(client)}
	if server, err := runDockerContext(ctx, "version", "--format", "{{.Server.Version}}"); err == nil && strings.TrimSpace(server) != "" {
		status.Running = true
		status.Version = strings.TrimSpace(server)
	}
	if _, version, err := installedCompose(ctx); err == nil {
		status.ComposeVersion = version
	}
	return protocol.DockerResponse{Success: true, Status: status}
}
