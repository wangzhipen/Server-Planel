//go:build linux || windows

package agentclient

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
)

const maxDockerOutput = 512 << 10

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

func dockerArgs(request protocol.DockerRequest) []string {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	id := strings.TrimSpace(request.ContainerID)
	switch action {
	case "create":
		if request.CommandProfile == dockerservice.CustomCommandProfile {
			return dockerservice.CustomRunArgs(request)
		}
		cpu := strconv.FormatFloat(float64(request.CPUMilli)/1000, 'f', 3, 64)
		memory := strconv.Itoa(request.MemoryMiB) + "m"
		return []string{"create", "--name", request.ContainerName, "--cpus", cpu, "--memory", memory, "--pids-limit", "128", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=16m", "--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--user", "65534:65534", "--entrypoint", "/bin/sh", request.ImageRef, "-c", "trap 'exit 0' TERM INT; while :; do sleep 3600; done"}
	case "events":
		return dockerservice.EventsArgs(request.EventsSince, request.EventsUntil)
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
		return dockerservice.LogsArgs(id, request.Tail, request.EventsSince, request.EventsUntil)
	case "inspect", dockerservice.RecoveryInspectAction:
		return []string{"inspect", "--format", "{{json .}}", id}
	case "start", "stop", "restart":
		return []string{action, id}
	case "remove":
		return []string{"rm", id}
	case "compose_ls":
		return []string{"ls", "--all", "--format", "json"}
	case "compose_ps":
		return []string{"-f", request.ComposeFile, "ps", "--all", "--format", "json"}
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
	var (
		commandContext context.Context
		cancel         context.CancelFunc
	)
	// A caller that set its own deadline (a long compose action) keeps it.
	if _, ok := ctx.Deadline(); !ok {
		commandContext, cancel = context.WithTimeout(ctx, 30*time.Second)
	} else {
		commandContext, cancel = context.WithCancel(ctx)
	}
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
	case "compose_ls", "compose_validate", "compose_ps", "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
		return true
	default:
		return false
	}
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
