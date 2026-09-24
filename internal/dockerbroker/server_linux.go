//go:build linux

package dockerbroker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
)

type Runner interface {
	Run(context.Context, ...string) (string, error)
}
type peerUIDKey struct{}

type handler struct {
	uid    uint32
	runner Runner
}

func ListenAndServe(ctx context.Context, socket string, agentUID uint32, runner Runner) error {
	if runner == nil || socket == "" {
		return errors.New("Docker broker configuration is invalid")
	}
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return errors.New("Docker broker socket path must be an absolute clean path")
	}
	if err := removeStaleSocket(socket); err != nil {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return fmt.Errorf("listen for Docker broker: %w", err)
	}
	if err = os.Chmod(socket, 0660); err != nil {
		_ = listener.Close()
		return err
	}
	server := &http.Server{
		Handler:           &handler{uid: agentUID, runner: runner},
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      125 * time.Second,
		IdleTimeout:       5 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ConnContext: func(parent context.Context, conn net.Conn) context.Context {
			unixConn, ok := conn.(*net.UnixConn)
			if !ok {
				return context.WithValue(parent, peerUIDKey{}, uint32(^uint32(0)))
			}
			raw, err := unixConn.SyscallConn()
			if err != nil {
				return context.WithValue(parent, peerUIDKey{}, uint32(^uint32(0)))
			}
			var uid uint32 = ^uint32(0)
			_ = raw.Control(func(fd uintptr) {
				cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
				if err == nil && cred != nil {
					uid = cred.Uid
				}
			})
			return context.WithValue(parent, peerUIDKey{}, uid)
		},
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// removeStaleSocket recovers from an unclean broker exit without unlinking an
// active listener, symlink, regular file, or socket owned by another user.
// The configured runtime directory is root-owned and not writable by the
// Agent, so only another root process can race this check.
func removeStaleSocket(socket string) error {
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("Docker broker socket path already exists and is not a socket")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return errors.New("Docker broker socket path is not owned by root")
	}
	connection, dialErr := net.DialTimeout("unix", socket, 250*time.Millisecond)
	if dialErr == nil {
		_ = connection.Close()
		return errors.New("Docker broker socket already has an active listener")
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) && !errors.Is(dialErr, syscall.ENOENT) {
		return errors.New("Docker broker socket state cannot be verified")
	}
	current, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || current.Mode()&os.ModeSocket == 0 {
		return errors.New("Docker broker socket changed during stale check")
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	uid, ok := r.Context().Value(peerUIDKey{}).(uint32)
	if !ok || uid != h.uid {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/action" {
		http.NotFound(w, r)
		return
	}
	reader := http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	var request protocol.DockerRequest
	if err := decoder.Decode(&request); err != nil {
		writeResult(w, http.StatusBadRequest, protocol.DockerResponse{Error: "Docker request is invalid"})
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeResult(w, http.StatusBadRequest, protocol.DockerResponse{Error: "Docker request is invalid"})
		return
	}
	if err := ValidateRequest(request); err != nil {
		writeResult(w, http.StatusForbidden, protocol.DockerResponse{Error: "Docker operation is not allowed by the restricted broker"})
		return
	}
	timeout := 30 * time.Second
	if strings.EqualFold(strings.TrimSpace(request.Action), "create") {
		timeout = 120 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	result := h.execute(ctx, request)
	writeResult(w, http.StatusOK, result)
}

func (h *handler) execute(ctx context.Context, request protocol.DockerRequest) protocol.DockerResponse {
	if err := ValidateRequest(request); err != nil {
		return protocol.DockerResponse{Error: "Docker operation is not allowed by the restricted broker"}
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "status" {
		return h.status(ctx)
	}
	if IsMutation(action) && action != "create" {
		containerID, err := h.requireManagedContainer(ctx, strings.TrimSpace(request.ContainerID))
		if err != nil {
			return protocol.DockerResponse{Error: "container is not Panel-managed or is unavailable"}
		}
		// Resolve names to an immutable full ID in the same authorization
		// check. A concurrent remove/recreate of the supplied name must not
		// redirect the privileged mutation to a different container.
		request.ContainerID = containerID
	}
	if action == "create" {
		if err := h.ensureAcceptanceImage(ctx, strings.TrimSpace(request.ImageRef)); err != nil {
			return protocol.DockerResponse{Error: "approved acceptance image is unavailable"}
		}
	}
	args := brokerArgs(request)
	if len(args) == 0 {
		return protocol.DockerResponse{Error: "Docker operation is not allowed by the restricted broker"}
	}
	output, err := h.runner.Run(ctx, args...)
	if err != nil {
		failure := safeDockerOperationFailure(action, output, err)
		fmt.Fprintf(os.Stderr, "Docker broker action %s failed: %s\n", action, failure)
		return protocol.DockerResponse{Error: failure}
	}
	result := protocol.DockerResponse{Success: true, Output: output}
	switch action {
	case "containers":
		result.Containers = dockerpolicy.ParseContainers(output)
	case "images":
		result.Images = dockerpolicy.ParseImages(output)
	case "volumes":
		result.Volumes = dockerpolicy.ParseVolumes(output)
	case "networks", "network_inspect":
		result.Networks = dockerpolicy.ParseNetworks(output)
	case "logs":
		result.Logs = dockerpolicy.SplitLogs(output)
	case "inspect":
		result.Output = dockerpolicy.SanitizeInspect(output)
		if result.Output == "" {
			return protocol.DockerResponse{Error: "Docker inspect response is invalid"}
		}
	}
	return result
}

// safeDockerOperationFailure returns actionable, fixed text for common
// daemon/runtime failures. Docker CLI output is untrusted and may contain
// private registry URLs, credentials, paths, or container metadata, so it is
// never reflected or logged verbatim.
func safeDockerOperationFailure(action, output string, err error) string {
	lower := strings.ToLower(output)
	switch {
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "timed out"):
		return "Docker operation timed out"
	case strings.Contains(lower, "no such container") || strings.Contains(lower, "container not found"):
		return "Docker container is no longer available"
	case strings.Contains(lower, "no space left"):
		return "Docker host storage is full"
	case strings.Contains(lower, "permission denied") || strings.Contains(lower, "operation not permitted"):
		return "Docker host denied the operation"
	case strings.Contains(lower, "invalid --security-opt") || strings.Contains(lower, "unknown flag"):
		return "Docker engine does not support a required container option"
	case strings.Contains(lower, "oci runtime") || strings.Contains(lower, "failed to create task") || strings.Contains(lower, "containerd"):
		if action == "start" || action == "restart" || action == "create" {
			return "Docker runtime could not start the container"
		}
		return "Docker runtime operation failed"
	default:
		return "Docker operation failed"
	}
}

func (h *handler) ensureAcceptanceImage(ctx context.Context, image string) error {
	if _, allowed := allowedAcceptanceImages[image]; !allowed {
		return ErrDenied
	}
	check := func() (bool, error) {
		output, err := h.runner.Run(ctx, "images", "-q", image)
		if err != nil {
			return false, err
		}
		return strings.TrimSpace(output) != "", nil
	}
	present, err := check()
	if err != nil || present {
		return err
	}
	// Only the exact acceptance image allowlist can reach this pull. This is
	// part of the confirmed create task and cannot pull arbitrary repositories.
	if _, err = h.runner.Run(ctx, "pull", image); err != nil {
		return err
	}
	present, err = check()
	if err != nil {
		return err
	}
	if !present {
		return errors.New("approved acceptance image was not available after pull")
	}
	return nil
}

func (h *handler) status(ctx context.Context) protocol.DockerResponse {
	client, err := h.runner.Run(ctx, "--version")
	if err != nil {
		return protocol.DockerResponse{Error: "Docker is not installed", Status: protocol.DockerStatus{Installed: false}}
	}
	status := protocol.DockerStatus{Installed: true, Version: parseVersion(client)}
	server, err := h.runner.Run(ctx, "version", "--format", "{{.Server.Version}}")
	if err == nil && strings.TrimSpace(server) != "" {
		status.Running = true
		status.Version = strings.TrimSpace(server)
	}
	status.ManagedWriteReady = status.Running
	compose, err := h.runner.Run(ctx, "compose", "version", "--short")
	if err == nil {
		status.ComposeVersion = strings.TrimSpace(compose)
	}
	return protocol.DockerResponse{Success: true, Status: status}
}

func (h *handler) requireManagedContainer(ctx context.Context, reference string) (string, error) {
	if !safeManagedRef(reference) {
		return "", ErrDenied
	}
	output, err := h.runner.Run(ctx, "inspect", "--format", "{{.Id}}|{{json .Config.Labels}}", reference)
	if err != nil {
		return "", err
	}
	containerID, labelsJSON, found := strings.Cut(strings.TrimSpace(output), "|")
	if !found || !containerIDPattern.MatchString(containerID) {
		return "", ErrDenied
	}
	var labels map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSpace(labelsJSON)), &labels); err != nil {
		return "", err
	}
	if labels[ManagedLabel] != ManagedValue || labels[OwnerLabel] != OwnerValue {
		return "", ErrDenied
	}
	return containerID, nil
}

func brokerArgs(request protocol.DockerRequest) []string {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	ref := strings.TrimSpace(request.ContainerID)
	switch action {
	case "containers":
		return []string{"ps", "-a", "--format", "{{json .}}"}
	case "images":
		return []string{"images", "--format", "{{json .}}"}
	case "volumes":
		return []string{"volume", "ls", "--format", "{{json .}}"}
	case "networks":
		return []string{"network", "ls", "--format", "{{json .}}"}
	case "network_inspect":
		if request.NetworkID != "" {
			return []string{"network", "inspect", "--format", "{{json .}}", request.NetworkID}
		}
		return []string{"network", "inspect", "--format", "{{json .}}", request.NetworkName}
	case "logs":
		tail := request.Tail
		if tail < 1 {
			tail = 200
		}
		return []string{"logs", "--tail", fmt.Sprint(tail), ref}
	case "inspect":
		return []string{"inspect", "--format", "{{json .}}", ref}
	case "create":
		cpu := fmt.Sprintf("%.3f", float64(request.CPUMilli)/1000)
		memory := fmt.Sprintf("%dm", request.MemoryMiB)
		return []string{"create", "--name", request.ContainerName, "--label", ManagedLabel + "=" + ManagedValue, "--label", OwnerLabel + "=" + OwnerValue, "--cpus", cpu, "--memory", memory, "--pids-limit", "128", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=16m", "--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--network", "none", "--user", "65534:65534", "--entrypoint", "/bin/sh", request.ImageRef, "-c", "trap 'exit 0' TERM INT; while :; do sleep 3600; done"}
	case "start", "stop", "restart":
		return []string{action, ref}
	case "remove":
		return []string{"rm", ref}
	default:
		return nil
	}
}

func parseVersion(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "Docker version ")
	if index := strings.IndexByte(value, ','); index >= 0 {
		value = value[:index]
	}
	return value
}

func writeResult(w http.ResponseWriter, status int, result protocol.DockerResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}
