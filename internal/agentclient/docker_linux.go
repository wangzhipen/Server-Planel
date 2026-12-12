//go:build linux

package agentclient

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/dockerbroker"
)

func validateAgentDockerRequest(request protocol.DockerRequest) error {
	return dockerservice.ValidateRequestWithRoots(request, agentComposeRoots())
}

func runDockerRequest(ctx context.Context, request protocol.DockerRequest) protocol.DockerResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	if dockerservice.ValidateRequestWithRoots(request, agentComposeRoots()) != nil || !agentComposePathValid(request) {
		return protocol.DockerResponse{Error: "docker request is invalid"}
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "status") {
		return dockerStatus(ctx)
	}
	if action := strings.ToLower(strings.TrimSpace(request.Action)); action != "health_http" && action != "health_tcp" {
		if response, handled := dockerbroker.Request(ctx, dockerbroker.SocketPath, request); handled {
			return response
		}
	}
	// Changes, and the managed projects (their files and policy live in the
	// broker), need the broker; say that instead of an unknown action.
	if dockerbroker.IsMutation(request.Action) || strings.HasPrefix(strings.ToLower(strings.TrimSpace(request.Action)), "project_") {
		return protocol.DockerResponse{Error: "restricted Docker broker is unavailable"}
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "registry_mirrors") {
		// Without the broker the mirrors are read with the Agent account's
		// own permissions; changing them always requires the broker.
		content, _ := os.ReadFile(dockerservice.DaemonConfigPath)
		active, _ := runCommandContext(ctx, "docker", "info", "--format", "{{json .RegistryConfig.Mirrors}}")
		response := protocol.DockerResponse{Success: true, Mirrors: dockerservice.ConfiguredMirrors(content), ActiveMirrors: dockerservice.ParseActiveMirrors(active)}
		response.RestartRequired = !dockerservice.SameMirrors(response.Mirrors, response.ActiveMirrors)
		return response
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "compose_install") {
		return installCompose(ctx)
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "compose_uninstall") {
		return uninstallCompose(ctx)
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "health_http") {
		return runHTTPHealth(ctx, request)
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "health_tcp") {
		return runTCPHealth(ctx, request)
	}
	args := dockerArgs(request)
	if len(args) == 0 {
		return protocol.DockerResponse{Error: "docker request is invalid"}
	}
	command := "docker"
	if isComposeAction(request.Action) {
		compose, composeErr := composeCommand(ctx)
		if composeErr != nil {
			return protocol.DockerResponse{Error: "docker compose is unavailable"}
		}
		command = compose
		if compose == "docker" {
			args = append([]string{"compose"}, args...)
		}
	}
	if extended := dockerservice.RegistryActionTimeout(request.Action); extended > 0 {
		longContext, cancel := context.WithTimeout(ctx, extended)
		defer cancel()
		ctx = longContext
	}
	output, err := runCommandContext(ctx, command, args...)
	if err != nil {
		return protocol.DockerResponse{Error: safeDockerError(output)}
	}
	response := protocol.DockerResponse{Success: true, Output: output}
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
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
	case "networks":
		response.Networks = dockerservice.ParseNetworks(output)
	case "network_inspect":
		response.Networks = dockerservice.ParseNetworks(output)
		if len(response.Networks) == 0 {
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

func agentComposePathValid(request protocol.DockerRequest) bool {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action != "compose_validate" && action != "compose_ps" && action != "compose_up" && action != "compose_down" && action != "compose_pull" && action != "compose_start" && action != "compose_stop" && action != "compose_restart" {
		return true
	}
	resolved, err := filepath.EvalSymlinks(request.ComposeFile)
	if err != nil {
		return false
	}
	// When the operator configured PANEL_AGENT_DOCKER_COMPOSE_ROOTS, that list
	// is the allowlist: only compose files that resolve inside one of those
	// roots are accepted. Without it, existing projects anywhere outside the
	// system directories are managed in place, as well as the default roots.
	roots := agentComposeRoots()
	if len(roots) == 0 {
		if dockerservice.GeneralComposePath(filepath.Clean(resolved)) {
			return true
		}
		roots = dockerservice.DefaultComposeRoots
	}
	for _, root := range roots {
		canonicalRoot, rootErr := filepath.EvalSymlinks(root)
		if rootErr != nil {
			continue
		}
		relative, relErr := filepath.Rel(canonicalRoot, resolved)
		if relErr == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func dockerStatus(ctx context.Context) protocol.DockerResponse {
	if response, handled := dockerbroker.Request(ctx, dockerbroker.SocketPath, protocol.DockerRequest{Action: "status"}); handled {
		return response
	}
	if _, err := exec.LookPath("docker"); err != nil {
		return protocol.DockerResponse{Success: false, Status: protocol.DockerStatus{Installed: false}, Error: "docker is not installed"}
	}
	client, clientErr := runDockerContext(ctx, "--version")
	if clientErr != nil {
		return protocol.DockerResponse{Success: false, Status: protocol.DockerStatus{Installed: false}, Error: "docker is not installed"}
	}
	status := protocol.DockerStatus{Installed: true, Version: parseDockerVersion(client)}
	server, serverErr := runDockerContext(ctx, "version", "--format", "{{.Server.Version}}")
	if serverErr == nil && strings.TrimSpace(server) != "" {
		status.Running = true
		status.Version = strings.TrimSpace(server)
	}
	if _, version, composeErr := installedCompose(ctx); composeErr == nil {
		status.ComposeVersion = version
	}
	return protocol.DockerResponse{Success: true, Status: status}
}

func installCompose(ctx context.Context) protocol.DockerResponse {
	if _, version, err := installedCompose(ctx); err == nil {
		return protocol.DockerResponse{Success: true, Status: protocol.DockerStatus{Installed: true, ComposeVersion: version}}
	}
	manager := ""
	for _, candidate := range []string{"apt-get", "dnf", "yum"} {
		if _, err := exec.LookPath(candidate); err == nil {
			manager = candidate
			break
		}
	}
	if manager == "" {
		return protocol.DockerResponse{Error: "supported package manager not found for Docker Compose"}
	}
	args := []string{"install", "-y", "docker-compose"}
	command := manager
	if os.Geteuid() != 0 {
		if _, err := exec.LookPath("sudo"); err != nil {
			return protocol.DockerResponse{Error: "superuser privileges are required to install Docker Compose"}
		}
		command = "sudo"
		args = append([]string{"-n", manager}, args...)
	}
	if manager == "apt-get" {
		updateArgs := []string{"update"}
		if command == "sudo" {
			updateArgs = []string{"-n", manager, "update"}
		}
		if _, err := runCommandContext(ctx, command, updateArgs...); err != nil {
			return protocol.DockerResponse{Error: "Docker Compose package index update failed"}
		}
	}
	output, err := runCommandContext(ctx, command, args...)
	if err != nil {
		return protocol.DockerResponse{Output: output, Error: "Docker Compose installation failed"}
	}
	status := dockerStatus(ctx)
	if !status.Success || strings.TrimSpace(status.Status.ComposeVersion) == "" {
		return protocol.DockerResponse{Output: output, Error: "Docker Compose verification failed"}
	}
	status.Output = output
	return status
}

func uninstallCompose(ctx context.Context) protocol.DockerResponse {
	commandName, _, err := installedCompose(ctx)
	if err != nil {
		return protocol.DockerResponse{Success: true}
	}
	manager := ""
	for _, candidate := range []string{"apt-get", "dnf", "yum"} {
		if _, lookPathErr := exec.LookPath(candidate); lookPathErr == nil {
			manager = candidate
			break
		}
	}
	if manager == "" {
		return protocol.DockerResponse{Error: "supported package manager not found for Docker Compose removal"}
	}
	packageName := "docker-compose"
	if commandName == "docker" {
		packageName = "docker-compose-plugin"
	}
	args := []string{"remove", "-y", packageName}
	command := manager
	if os.Geteuid() != 0 {
		if _, lookPathErr := exec.LookPath("sudo"); lookPathErr != nil {
			return protocol.DockerResponse{Error: "superuser privileges are required to remove Docker Compose"}
		}
		command = "sudo"
		args = append([]string{"-n", manager}, args...)
	}
	output, runErr := runCommandContext(ctx, command, args...)
	if runErr != nil {
		return protocol.DockerResponse{Output: output, Error: "Docker Compose removal failed"}
	}
	if _, _, verifyErr := installedCompose(ctx); verifyErr == nil {
		return protocol.DockerResponse{Error: "Docker Compose removal verification failed"}
	}
	return protocol.DockerResponse{Success: true, Output: output}
}
