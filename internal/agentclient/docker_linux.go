//go:build linux

package agentclient

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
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
	if strings.EqualFold(strings.TrimSpace(request.Action), "compose_install") {
		return installCompose(ctx)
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

func safeDockerError(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "docker operation failed"
	}
	lower := strings.ToLower(value)
	for _, marker := range []string{"password", "token", "secret", "credential", "api_key", "api-key", "apikey", "authorization"} {
		if strings.Contains(lower, marker) {
			return "docker operation failed"
		}
	}
	if strings.Contains(lower, "-----begin") || strings.Contains(lower, "bearer ") || strings.Contains(lower, "basic ") || hasURLCredentials(value) {
		return "docker operation failed"
	}
	if len(value) > 512 {
		value = value[:512]
	}
	return value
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
	if action != "compose_validate" && action != "compose_ps" && action != "compose_up" && action != "compose_down" {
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
	case "containers":
		return []string{"ps", "-a", "--format", "{{json .}}"}
	case "images":
		return []string{"images", "--format", "{{json .}}"}
	case "volumes":
		return []string{"volume", "ls", "--format", "{{json .}}"}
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
	if _, err := exec.LookPath("docker-compose"); err == nil {
		return "docker-compose", nil
	}
	if _, err := exec.LookPath("docker"); err != nil {
		return "", err
	}
	if _, err := runDockerContext(ctx, "compose", "version", "--short"); err == nil {
		return "docker", nil
	}
	return "", exec.ErrNotFound
}

func isComposeAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "compose_validate", "compose_ps", "compose_up", "compose_down":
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

func installedCompose(ctx context.Context) (string, string, error) {
	command := "docker-compose"
	args := []string{"--version"}
	if _, err := exec.LookPath(command); err != nil {
		if _, err := exec.LookPath("docker"); err != nil {
			return "", "", err
		}
		command = "docker"
		args = []string{"compose", "version", "--short"}
	}
	version, err := runCommandContext(ctx, command, args...)
	if err != nil || strings.TrimSpace(version) == "" {
		if err == nil {
			err = exec.ErrNotFound
		}
		return "", "", err
	}
	return command, strings.TrimSpace(version), nil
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
