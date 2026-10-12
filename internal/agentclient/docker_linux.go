//go:build linux

package agentclient

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/dockerbroker"
)

const maxDockerOutput = 512 << 10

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
	if dockerbroker.IsMutation(request.Action) {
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
	output, err := runCommandContext(ctx, command, args...)
	if err != nil {
		return protocol.DockerResponse{Error: safeDockerError(output)}
	}
	response := protocol.DockerResponse{Success: true, Output: output}
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "containers":
		response.Containers = parseContainers(output)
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
	}
	return response
}

func runHTTPHealth(ctx context.Context, request protocol.DockerRequest) protocol.DockerResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := time.Duration(request.HealthTimeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	method := strings.ToUpper(strings.TrimSpace(request.HealthMethod))
	if method == "" {
		method = http.MethodGet
	}
	requestContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	healthRequest, err := http.NewRequestWithContext(requestContext, method, request.HealthURL, nil)
	if err != nil {
		return protocol.DockerResponse{Error: "health probe failed"}
	}
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(healthRequest)
	if err != nil {
		return protocol.DockerResponse{Error: "health probe failed"}
	}
	defer response.Body.Close()
	result := protocol.DockerResponse{Success: response.StatusCode == request.ExpectedStatus, StatusCode: response.StatusCode}
	if !result.Success {
		result.Error = "health probe returned unexpected status"
	}
	return result
}

func runTCPHealth(ctx context.Context, request protocol.DockerRequest) protocol.DockerResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	parsed, err := url.Parse(request.HealthURL)
	if err != nil {
		return protocol.DockerResponse{Error: "health probe failed"}
	}
	timeout := time.Duration(request.HealthTimeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	probeContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(probeContext, "tcp", parsed.Host)
	if err != nil {
		return protocol.DockerResponse{Error: "health probe failed"}
	}
	_ = connection.Close()
	return protocol.DockerResponse{Success: true}
}

func safeDockerError(output string) string {
	// Docker stderr is uncontrolled host output. Even when it does not contain
	// a recognizable field name, it may include credentials, registry URLs,
	// tokens, or vendor-specific secrets. Never reflect it through the Agent
	// protocol; callers receive a stable, non-sensitive summary instead.
	lower := strings.ToLower(output)
	if strings.Contains(lower, "active endpoints") || strings.Contains(lower, "network is in use") {
		return "docker network is in use; disconnect containers before removal"
	}
	if strings.Contains(lower, "no such network") {
		return "docker network was not found"
	}
	return "docker operation failed"
}

func hasURLCredentials(value string) bool {
	lower := strings.ToLower(value)
	for _, scheme := range []string{"http://", "https://", "oci://"} {
		for start := 0; ; {
			index := strings.Index(lower[start:], scheme)
			if index < 0 {
				break
			}
			index += start + len(scheme)
			end := strings.IndexAny(lower[index:], " \t\r\n)")
			if end < 0 {
				end = len(lower) - index
			}
			userinfo := lower[index : index+end]
			if at := strings.IndexByte(userinfo, '@'); at >= 0 && strings.Contains(userinfo[:at], ":") {
				return true
			}
			start = index + end
			if start >= len(lower) {
				break
			}
		}
	}
	return false
}

func agentComposeRoots() []string {
	raw := strings.TrimSpace(os.Getenv("PANEL_AGENT_DOCKER_COMPOSE_ROOTS"))
	if raw == "" {
		return nil
	}
	return strings.FieldsFunc(raw, func(value rune) bool { return value == ';' || value == '\n' || value == '\r' })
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
	roots := agentComposeRoots()
	if len(roots) == 0 {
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

func dockerArgs(request protocol.DockerRequest) []string {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	id := strings.TrimSpace(request.ContainerID)
	switch action {
	case "create":
		cpu := strconv.FormatFloat(float64(request.CPUMilli)/1000, 'f', 3, 64)
		memory := strconv.Itoa(request.MemoryMiB) + "m"
		return []string{"create", "--name", request.ContainerName, "--cpus", cpu, "--memory", memory, "--pids-limit", "128", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=16m", "--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--user", "65534:65534", "--entrypoint", "/bin/sh", request.ImageRef, "-c", "trap 'exit 0' TERM INT; while :; do sleep 3600; done"}
	case "containers":
		return []string{"ps", "-a", "--format", dockerservice.ContainerListFormat}
	case "images":
		return []string{"images", "--format", dockerservice.ImageListFormat}
	case "volumes":
		return []string{"volume", "ls", "--format", dockerservice.VolumeListFormat}
	case "networks":
		return []string{"network", "ls", "--format", dockerservice.NetworkListFormat}
	case "network_inspect":
		networkID := strings.TrimSpace(request.NetworkID)
		if networkID == "" {
			networkID = strings.TrimSpace(request.NetworkName)
		}
		return []string{"network", "inspect", "--format", "{{json .}}", networkID}
	case "network_create":
		driver := strings.TrimSpace(request.NetworkDriver)
		if driver == "" {
			driver = "bridge"
		}
		return []string{"network", "create", "--driver", driver, strings.TrimSpace(request.NetworkName)}
	case "network_remove":
		networkID := strings.TrimSpace(request.NetworkID)
		if networkID == "" {
			networkID = strings.TrimSpace(request.NetworkName)
		}
		return []string{"network", "rm", networkID}
	case "image_remove":
		return []string{"rmi", strings.TrimSpace(request.ImageID)}
	case "logs":
		tail := request.Tail
		if tail <= 0 {
			tail = 200
		}
		return []string{"logs", "--tail", strconv.Itoa(tail), id}
	case "inspect":
		return []string{"inspect", "--format", "{{json .}}", id}
	case "start", "stop", "restart":
		return []string{action, id}
	case "remove":
		return []string{"rm", id}
	case "compose_ps":
		return []string{"-f", request.ComposeFile, "ps"}
	case "compose_up":
		return []string{"-f", request.ComposeFile, "up", "-d"}
	case "compose_down":
		return []string{"-f", request.ComposeFile, "down"}
	case "compose_pull":
		return []string{"-f", request.ComposeFile, "pull"}
	case "compose_start":
		return []string{"-f", request.ComposeFile, "start"}
	case "compose_stop":
		return []string{"-f", request.ComposeFile, "stop"}
	case "compose_restart":
		return []string{"-f", request.ComposeFile, "restart"}
	case "compose_validate":
		return []string{"-f", request.ComposeFile, "config"}
	default:
		return nil
	}
}

func runDocker(args ...string) (string, error) {
	return runDockerContext(context.Background(), args...)
}

func runCommand(command string, args ...string) (string, error) {
	return runCommandContext(context.Background(), command, args...)
}

func runDockerContext(ctx context.Context, args ...string) (string, error) {
	return runCommandContext(ctx, "docker", args...)
}

func runCommandContext(ctx context.Context, command string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	commandContext, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	process := exec.CommandContext(commandContext, command, args...)
	var stdout, stderr limitedDockerBuffer
	process.Stdout, process.Stderr = &stdout, &stderr
	err := process.Run()
	if commandContext.Err() != nil {
		return "", commandContext.Err()
	}
	if err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func composeCommand(ctx context.Context) (string, error) {
	command, _, err := installedCompose(ctx)
	if err != nil {
		return "", err
	}
	return command, nil
}

func isComposeAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "compose_validate", "compose_ps", "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
		return true
	default:
		return false
	}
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

func installedCompose(ctx context.Context) (string, string, error) {
	checks := []struct {
		command string
		args    []string
	}{
		{command: "docker-compose", args: []string{"--version"}},
		{command: "docker", args: []string{"compose", "version", "--short"}},
	}
	var lastErr error = exec.ErrNotFound
	for _, check := range checks {
		if _, err := exec.LookPath(check.command); err != nil {
			lastErr = err
			continue
		}
		version, err := runCommandContext(ctx, check.command, check.args...)
		if err == nil && strings.TrimSpace(version) != "" {
			return check.command, strings.TrimSpace(version), nil
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = exec.ErrNotFound
		}
	}
	return "", "", lastErr
}

type limitedDockerBuffer struct{ bytes.Buffer }

func (b *limitedDockerBuffer) Write(value []byte) (int, error) {
	if b.Len() >= maxDockerOutput {
		return len(value), nil
	}
	remaining := maxDockerOutput - b.Len()
	if len(value) > remaining {
		value = value[:remaining]
	}
	return b.Buffer.Write(value)
}

func parseDockerVersion(value string) string {
	value = strings.TrimSpace(value)
	const prefix = "Docker version "
	if strings.HasPrefix(value, prefix) {
		value = strings.TrimPrefix(value, prefix)
		if comma := strings.IndexByte(value, ','); comma >= 0 {
			value = value[:comma]
		}
	}
	return strings.TrimSpace(value)
}

func parseContainers(value string) []protocol.DockerContainer {
	return dockerservice.ParseContainers(value)
}
func parseImages(value string) []protocol.DockerImage { return dockerservice.ParseImages(value) }
func sanitizeDockerInspect(value string) string       { return dockerservice.SanitizeInspect(value) }
func splitDockerLogs(value string) []string           { return dockerservice.SplitLogs(value) }
