//go:build linux

package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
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

func runDockerRequest(request protocol.DockerRequest) protocol.DockerResponse {
	if dockerservice.ValidateRequestWithRoots(request, agentComposeRoots()) != nil || !agentComposePathValid(request) {
		return protocol.DockerResponse{Error: "docker request is invalid"}
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "status") {
		return dockerStatus()
	}
	args := dockerArgs(request)
	if len(args) == 0 {
		return protocol.DockerResponse{Error: "docker request is invalid"}
	}
	output, err := runDocker(args...)
	if err != nil {
		return protocol.DockerResponse{Error: "docker operation failed"}
	}
	response := protocol.DockerResponse{Success: true, Output: output}
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "containers":
		response.Containers = parseContainers(output)
	case "images":
		response.Images = parseImages(output)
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

func agentComposeRoots() []string {
	raw := strings.TrimSpace(os.Getenv("PANEL_AGENT_DOCKER_COMPOSE_ROOTS"))
	if raw == "" {
		return nil
	}
	return strings.FieldsFunc(raw, func(value rune) bool { return value == ';' || value == '\n' || value == '\r' })
}

func agentComposePathValid(request protocol.DockerRequest) bool {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action != "compose_ps" && action != "compose_up" && action != "compose_down" {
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

func dockerStatus() protocol.DockerResponse {
	if _, err := exec.LookPath("docker"); err != nil {
		return protocol.DockerResponse{Success: false, Status: protocol.DockerStatus{Installed: false}, Error: "docker is not installed"}
	}
	client, clientErr := runDocker("--version")
	if clientErr != nil {
		return protocol.DockerResponse{Success: false, Status: protocol.DockerStatus{Installed: false}, Error: "docker is not installed"}
	}
	status := protocol.DockerStatus{Installed: true, Version: parseDockerVersion(client)}
	server, serverErr := runDocker("version", "--format", "{{.Server.Version}}")
	if serverErr == nil && strings.TrimSpace(server) != "" {
		status.Running = true
		status.Version = strings.TrimSpace(server)
	}
	if compose, composeErr := runDocker("compose", "version", "--short"); composeErr == nil {
		status.ComposeVersion = strings.TrimSpace(compose)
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
		return []string{"compose", "-f", request.ComposeFile, "ps"}
	case "compose_up":
		return []string{"compose", "-f", request.ComposeFile, "up", "-d"}
	case "compose_down":
		return []string{"compose", "-f", request.ComposeFile, "down"}
	default:
		return nil
	}
}

func runDocker(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "docker", args...)
	var stdout, stderr limitedDockerBuffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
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
	items := []protocol.DockerContainer{}
	for _, line := range strings.Split(strings.TrimSpace(value), "\n") {
		var row struct {
			ID        string `json:"ID"`
			Names     string `json:"Names"`
			Image     string `json:"Image"`
			Status    string `json:"Status"`
			Ports     string `json:"Ports"`
			CreatedAt string `json:"CreatedAt"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.ID == "" {
			continue
		}
		items = append(items, protocol.DockerContainer{ContainerID: row.ID, Name: row.Names, Image: row.Image, Status: row.Status, Ports: row.Ports, CreatedAt: row.CreatedAt})
	}
	return items
}

func parseImages(value string) []protocol.DockerImage {
	items := []protocol.DockerImage{}
	for _, line := range strings.Split(strings.TrimSpace(value), "\n") {
		var row struct {
			ID         string `json:"ID"`
			Repository string `json:"Repository"`
			Tag        string `json:"Tag"`
			Size       string `json:"Size"`
			CreatedAt  string `json:"CreatedAt"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.ID == "" {
			continue
		}
		items = append(items, protocol.DockerImage{ImageID: row.ID, Repository: row.Repository, Tag: row.Tag, Size: row.Size, CreatedAt: row.CreatedAt})
	}
	return items
}

func sanitizeDockerInspect(value string) string {
	var raw struct {
		ID      string `json:"Id"`
		Name    string `json:"Name"`
		Created string `json:"Created"`
		Config  struct {
			Image string `json:"Image"`
		} `json:"Config"`
		State struct {
			Status string `json:"Status"`
			Health *struct {
				Status string `json:"Status"`
			} `json:"Health"`
		} `json:"State"`
		NetworkSettings struct {
			Ports json.RawMessage `json:"Ports"`
		} `json:"NetworkSettings"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(value)), &raw); err != nil || raw.ID == "" {
		return ""
	}
	health := ""
	if raw.State.Health != nil {
		health = raw.State.Health.Status
	}
	ports := json.RawMessage(`{}`)
	if len(raw.NetworkSettings.Ports) > 0 {
		var object map[string]any
		if json.Unmarshal(raw.NetworkSettings.Ports, &object) == nil {
			ports, _ = json.Marshal(object)
		}
	}
	summary, err := json.Marshal(map[string]any{"id": raw.ID, "name": raw.Name, "image": raw.Config.Image, "status": raw.State.Status, "health": health, "createdAt": raw.Created, "ports": json.RawMessage(ports)})
	if err != nil {
		return ""
	}
	return string(summary)
}

func splitDockerLogs(value string) []string {
	lines := strings.Split(strings.TrimRight(value, "\r\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return []string{}
	}
	if len(lines) > dockerservice.MaxLogLines {
		lines = lines[len(lines)-dockerservice.MaxLogLines:]
	}
	return lines
}
