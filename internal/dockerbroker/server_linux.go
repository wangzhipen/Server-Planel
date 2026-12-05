//go:build linux

package dockerbroker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentpeer"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
)

type Runner interface {
	Run(context.Context, ...string) (string, error)
}

type InputRunner interface {
	RunInput(context.Context, []byte, ...string) (string, error)
}
type peerUIDKey struct{}
type peerPIDKey struct{}

type handler struct {
	uid          uint32
	runner       Runner
	agentProcess func(context.Context, int32) bool
	// createContainer, registryDigest and settle are replaced in tests (see update_linux.go).
	createContainer func(context.Context, string, []byte) (string, error)
	registryDigest  func(context.Context, string) (string, error)
	settle          time.Duration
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
		Handler:           &handler{uid: agentUID, runner: runner, agentProcess: agentpeer.Authorized},
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		// The answer comes when the action ends, up to dockerpolicy's longest
		// timeout; this also bounds the time to write it.
		WriteTimeout:   dockerpolicy.ComposeActionTimeout + 5*time.Minute,
		IdleTimeout:    5 * time.Second,
		MaxHeaderBytes: 8 << 10,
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
			var pid int32
			_ = raw.Control(func(fd uintptr) {
				cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
				if err == nil && cred != nil {
					uid = cred.Uid
					pid = cred.Pid
				}
			})
			return context.WithValue(context.WithValue(parent, peerPIDKey{}, pid), peerUIDKey{}, uid)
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
	if !ok || (uid != h.uid && uid != 0) {
		log.Printf("docker broker: refused a request from uid %d", uid)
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
	actionLower := strings.ToLower(strings.TrimSpace(request.Action))
	if (strings.HasPrefix(actionLower, "project_") ||
		actionLower == "registry_mirrors_set" ||
		(actionLower == "create" && (request.CommandProfile == dockerpolicy.ManagedCommandProfile || request.CommandProfile == dockerpolicy.CustomCommandProfile)) ||
		(strings.HasPrefix(actionLower, "compose_") && actionLower != "compose_ls" && !safeAcceptanceComposePath(request.ComposeFile))) && uid != 0 {
		pid, ok := r.Context().Value(peerPIDKey{}).(int32)
		if !ok || h.agentProcess == nil || !h.agentProcess(r.Context(), pid) {
			log.Printf("docker broker: refused %s from pid %d: not the Agent service's main process", actionLower, pid)
			writeResult(w, http.StatusForbidden, protocol.DockerResponse{Error: "Project operations require the authenticated privileged product channel"})
			return
		}
	}
	if err := ValidateRequest(request); err != nil {
		message := "Docker operation is not allowed by the restricted broker"
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(request.Action)), "compose_") && !safeAcceptanceComposePath(request.ComposeFile) {
			message = "Path-based Compose is restricted to acceptance fixtures; use a managed Compose project request"
		}
		writeResult(w, http.StatusForbidden, protocol.DockerResponse{Error: message})
		return
	}
	timeout := 30 * time.Second
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "create" || strings.HasPrefix(action, "compose_") || strings.HasPrefix(action, "project_") {
		timeout = 120 * time.Second
	}
	if extended := dockerpolicy.RegistryActionTimeout(action); extended > 0 {
		timeout = extended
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
	if strings.HasPrefix(action, "project_") {
		return h.executeProject(ctx, request)
	}
	if action == "create" && request.CommandProfile == dockerpolicy.ManagedCommandProfile {
		return h.executeManagedCreate(ctx, request)
	}
	if action == "create" && request.CommandProfile == dockerpolicy.CustomCommandProfile {
		return h.executeCustomCreate(ctx, request)
	}
	if action == "status" {
		return h.status(ctx)
	}
	if action == "compose_ls" {
		output, err := h.runner.Run(ctx, dockerpolicy.ComposeListArgs...)
		if err != nil {
			return protocol.DockerResponse{Error: safeDockerOperationFailure(action, output, err)}
		}
		return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
	}
	if strings.HasPrefix(action, "compose_") && !safeAcceptanceComposePath(request.ComposeFile) {
		return h.executeGeneralCompose(ctx, request)
	}
	if strings.HasPrefix(action, "compose_") {
		return h.executeCompose(ctx, request)
	}
	switch action {
	case "image_pull":
		return h.pullImage(ctx, request.ImageRef)
	case "network_create", "network_remove", "image_remove":
		return h.removeOrCreateResource(ctx, action, request)
	case "registry_mirrors":
		return h.registryMirrors(ctx)
	case "registry_mirrors_set":
		return h.setRegistryMirrors(ctx, request.Mirrors, request.Restart)
	case "image_updates":
		return h.imageUpdates(ctx)
	case "container_update":
		containerID, err := h.requireOperableContainer(ctx, strings.TrimSpace(request.ContainerID))
		if err != nil {
			return protocol.DockerResponse{Error: "the panel's own containers cannot be changed here, or the container is unavailable"}
		}
		return h.updateContainer(ctx, containerID)
	}
	if IsMutation(action) && action != "create" {
		containerID, err := h.requireOperableContainer(ctx, strings.TrimSpace(request.ContainerID))
		if err != nil {
			return protocol.DockerResponse{Error: "the panel's own containers cannot be changed here, or the container is unavailable"}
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
		// When each container started and stopped (read-only inspect); a
		// failed read leaves them empty.
		if timeArgs := dockerpolicy.ContainerTimesArgs(result.Containers); timeArgs != nil {
			if times, timesErr := h.runner.Run(ctx, timeArgs...); timesErr == nil {
				dockerpolicy.ApplyContainerTimes(result.Containers, times)
			}
		}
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
	case dockerpolicy.RecoveryInspectAction:
		result.Output = dockerpolicy.SanitizeRecoveryInspect(output)
		if result.Output == "" {
			return protocol.DockerResponse{Error: "Docker inspect response is invalid"}
		}
	}
	return result
}

func (h *handler) executeCompose(ctx context.Context, request protocol.DockerRequest) protocol.DockerResponse {
	runner, ok := h.runner.(InputRunner)
	if !ok {
		return protocol.DockerResponse{Error: "Docker broker cannot safely stream the Compose file"}
	}
	project, content, err := readAcceptanceCompose(request.ComposeFile, h.uid)
	if err != nil {
		return protocol.DockerResponse{Error: "Compose broker rejected acceptance file metadata: " + err.Error()}
	}
	if err := ValidateComposeDocument(content, project); err != nil {
		return protocol.DockerResponse{Error: "Compose broker rejected acceptance file profile"}
	}
	config, err := runner.RunInput(ctx, content, "compose", "--project-name", project, "--file", "-", "config", "--format", "json")
	if err != nil || strings.TrimSpace(config) == "" {
		return protocol.DockerResponse{Error: safeDockerOperationFailure(request.Action, config, err)}
	}
	if request.Action == "compose_validate" {
		return protocol.DockerResponse{Success: true, Output: boundBrokerOutput("Compose acceptance configuration is valid\n" + config)}
	}
	if request.Action == "compose_services" {
		output, runErr := runner.RunInput(ctx, content, "compose", "--project-name", project, "--file", "-", "config", "--services")
		if runErr != nil {
			return protocol.DockerResponse{Error: safeDockerOperationFailure(request.Action, output, runErr)}
		}
		return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
	}
	if request.Action != "compose_pull" {
		if err := h.requireComposeOwnedContainers(ctx, runner, content, project); err != nil {
			return protocol.DockerResponse{Error: "Compose project contains a container that is not Panel-managed"}
		}
	}
	args := composeBrokerArgs(project, request.Action)
	if len(args) == 0 {
		return protocol.DockerResponse{Error: "Docker operation is not allowed by the restricted broker"}
	}
	output, err := runner.RunInput(ctx, content, args...)
	if err != nil {
		return protocol.DockerResponse{Error: safeDockerOperationFailure(request.Action, output, err)}
	}
	return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
}

// executeGeneralCompose runs Compose for a project that already exists on
// the server, in its own directory, after resolving symlinks, validating the
// YAML against privileged/host-escape directives, and streaming the validated
// content over stdin to eliminate TOCTOU races.
func (h *handler) executeGeneralCompose(ctx context.Context, request protocol.DockerRequest) protocol.DockerResponse {
	resolved, err := filepath.EvalSymlinks(request.ComposeFile)
	if err != nil {
		return protocol.DockerResponse{Error: "compose file not found: " + request.ComposeFile}
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || !dockerpolicy.GeneralComposePath(filepath.Clean(resolved)) {
		return protocol.DockerResponse{Error: "compose file is not allowed: " + request.ComposeFile}
	}
	file, err := os.Open(resolved)
	if err != nil {
		return protocol.DockerResponse{Error: "compose file could not be read: " + request.ComposeFile}
	}
	content, err := io.ReadAll(io.LimitReader(file, (64<<10)+1))
	_ = file.Close()
	if err != nil || len(content) == 0 || len(content) > 64<<10 {
		return protocol.DockerResponse{Error: "compose file is empty or exceeds size limit"}
	}
	if err := ValidateComposeDocument(content, "sp-general-compose"); err != nil {
		return protocol.DockerResponse{Error: "compose file contains disallowed privileged or host-mount directives"}
	}
	verb := dockerpolicy.ComposeVerb(request.Action)
	if len(verb) == 0 {
		return protocol.DockerResponse{Error: "Docker operation is not allowed by the restricted broker"}
	}
	var output string
	if runner, ok := h.runner.(InputRunner); ok {
		args := append([]string{"compose", "--project-directory", filepath.Dir(resolved), "--file", "-"}, verb...)
		output, err = runner.RunInput(ctx, content, args...)
	} else {
		args := append([]string{"compose", "--project-directory", filepath.Dir(resolved), "--file", resolved}, verb...)
		output, err = h.runner.Run(ctx, args...)
	}
	if err != nil {
		return protocol.DockerResponse{Error: safeDockerOperationFailure(request.Action, output, err)}
	}
	return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
}

func (h *handler) requireComposeOwnedContainers(ctx context.Context, runner InputRunner, content []byte, project string) error {
	output, err := runner.RunInput(ctx, content, "compose", "--project-name", project, "--file", "-", "ps", "--all", "--quiet")
	if err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, value := range strings.Fields(output) {
		id := strings.TrimSpace(value)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists || !containerIDPattern.MatchString(id) {
			return ErrDenied
		}
		seen[id] = struct{}{}
		if _, err := h.requireManagedContainer(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func composeBrokerArgs(project, action string) []string {
	verb := map[string][]string{
		"compose_ps":      {"ps", "--all", "--format", "json"},
		"compose_pull":    {"pull"},
		"compose_up":      {"up", "-d"},
		"compose_down":    {"down"},
		"compose_start":   {"start"},
		"compose_stop":    {"stop"},
		"compose_restart": {"restart"},
	}[strings.ToLower(strings.TrimSpace(action))]
	if len(verb) == 0 || !composeProjectPattern.MatchString(project) {
		return nil
	}
	args := []string{"compose", "--project-name", project, "--file", "-"}
	return append(args, verb...)
}

func boundBrokerOutput(value string) string {
	const maxOutput = 256 << 10
	if len(value) > maxOutput {
		return value[:maxOutput]
	}
	return value
}

func readAcceptanceCompose(value string, ownerUID uint32) (string, []byte, error) {
	denied := func(reason string) (string, []byte, error) {
		return "", nil, fmt.Errorf("%s: %w", reason, ErrDenied)
	}
	if !safeAcceptanceComposePath(value) {
		return denied("compose path is outside the acceptance root")
	}
	project := filepath.Base(filepath.Dir(value))
	parts := strings.Split(strings.TrimPrefix(value, ComposeRoot+"/"), "/")
	if len(parts) != 2 || parts[0] != project || !composeProjectPattern.MatchString(project) {
		return denied("compose project path is invalid")
	}
	// Reject every symlink component. The fixed root is root-owned; the
	// acceptance directory and manifest may be written by the authorized SSH
	// account, but may not redirect the broker to another host path.
	for _, current := range []string{"/opt", "/opt/server-panel", ComposeRoot, filepath.Dir(value), value} {
		info, err := os.Lstat(current)
		if err != nil {
			return denied("compose path component is unavailable")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return denied("compose path contains a symbolic link")
		}
		if current == value {
			if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 64<<10 || info.Mode().Perm()&0o022 != 0 || info.Mode().Perm()&0o040 == 0 {
				return denied("compose file type, size, or write permissions are invalid")
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok || stat.Uid != ownerUID {
				return denied("compose file owner does not match the Agent account")
			}
			if stat.Gid != uint32(os.Getegid()) {
				return denied("compose file group does not match the restricted broker group")
			}
		} else {
			if !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
				return denied("compose directory type or write permissions are invalid")
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return denied("compose directory ownership is unavailable")
			}
			if current == filepath.Dir(value) {
				if stat.Uid != ownerUID {
					return denied("compose project directory owner does not match the Agent account")
				}
				if stat.Gid != uint32(os.Getegid()) || info.Mode().Perm()&0o010 == 0 {
					return denied("compose project directory must grant traversal only to the restricted broker group")
				}
			} else if stat.Uid != 0 {
				return denied("compose root directory is not owned by root")
			}
		}
	}
	file, err := os.OpenFile(value, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return denied("compose file cannot be opened without following links")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || opened.Size() < 1 || opened.Size() > 64<<10 {
		return denied("opened compose file type or size is invalid")
	}
	content, err := io.ReadAll(io.LimitReader(file, (64<<10)+1))
	if err != nil || len(content) == 0 || len(content) > 64<<10 {
		return denied("compose file cannot be read within the size limit")
	}
	return project, content, nil
}

// safeDockerOperationFailure returns actionable, fixed text for common
// daemon/runtime failures. Docker CLI output is untrusted and may contain
// private registry URLs, credentials, paths, or container metadata, so it is
// never reflected or logged verbatim.
// removeOrCreateResource changes a network or an image. It never forces:
// Docker itself refuses a network or an image a container is using.
func (h *handler) removeOrCreateResource(ctx context.Context, action string, request protocol.DockerRequest) protocol.DockerResponse {
	var args []string
	switch action {
	case "network_create":
		driver := strings.TrimSpace(request.NetworkDriver)
		if driver == "" {
			driver = "bridge"
		}
		args = []string{"network", "create", "--driver", driver, strings.TrimSpace(request.NetworkName)}
	case "network_remove":
		args = []string{"network", "rm", strings.TrimSpace(request.NetworkID)}
	default:
		args = []string{"rmi", strings.TrimSpace(request.ImageID)}
	}
	output, err := h.runner.Run(ctx, args...)
	if err != nil {
		return protocol.DockerResponse{Error: safeDockerOperationFailure(action, output, err)}
	}
	return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
}

func safeDockerOperationFailure(action, output string, err error) string {
	lower := strings.ToLower(output)
	switch {
	case (strings.Contains(lower, "failed to resolve reference") || strings.Contains(lower, "registry") || strings.Contains(lower, "pull")) && (strings.Contains(lower, "connection refused") || strings.Contains(lower, "connection reset") || strings.Contains(lower, "timeout") || strings.Contains(lower, "timed out") || strings.Contains(lower, "no such host") || strings.Contains(lower, "eof") || strings.Contains(lower, "handshake")):
		return "Container image registry is unreachable; check DNS and outbound HTTPS or select an approved reachable image"
	case strings.Contains(lower, "toomanyrequests") || strings.Contains(lower, "pull rate limit"):
		return "Container image registry rate limit exceeded; retry manually later or select an approved image"
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "timed out"):
		return "Docker operation timed out"
	case strings.Contains(lower, "no such container") || strings.Contains(lower, "container not found"):
		return "Docker container is no longer available"
	case strings.Contains(lower, "you cannot remove a running container") || strings.Contains(lower, "stop the container before"):
		return "Stop the container before deleting it"
	case strings.Contains(lower, "range of cpus") || strings.Contains(lower, "minimum memory") || strings.Contains(lower, "memory limit"):
		return "The CPU or memory limit is outside what this host allows"
	case strings.Contains(lower, "image is being used") || strings.Contains(lower, "unable to remove repository reference") || strings.Contains(lower, "conflict: unable to delete"):
		return "The image is in use by a container"
	case strings.Contains(lower, "has active endpoints"):
		return "The network is in use by a container"
	case strings.Contains(lower, "pre-defined network") || strings.Contains(lower, "predefined network"):
		return "Docker's built-in networks cannot be changed"
	case strings.Contains(lower, "already exists"):
		return "A network or container with this name already exists"
	case strings.Contains(lower, "no space left"):
		return "Docker host storage is full"
	case strings.Contains(lower, "failed to create endpoint") && strings.Contains(lower, "device does not exist"):
		return "Docker network could not attach the container; the bridge may be missing, restart Docker on the host"
	case strings.Contains(lower, "permission denied") || strings.Contains(lower, "operation not permitted"):
		return "Docker host denied the operation"
	case strings.Contains(lower, "invalid --security-opt") || strings.Contains(lower, "unknown flag"):
		return "Docker engine does not support a required container option"
	case strings.Contains(lower, "executable file not found") || strings.Contains(lower, "no such file or directory: unknown"):
		return "Container start command was not found in the image; check the start command"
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

// requireOperableContainer resolves a reference to a full container ID for a
// lifecycle action. Any container may be started, stopped, restarted or
// removed except the panel's own infrastructure (server-panel-* containers
// it did not create through this broker).
func (h *handler) requireOperableContainer(ctx context.Context, reference string) (string, error) {
	if !safeManagedRef(reference) {
		return "", ErrDenied
	}
	output, err := h.runner.Run(ctx, "inspect", "--format", "{{.Id}}|{{.Name}}|{{json .Config.Labels}}", reference)
	if err != nil {
		return "", err
	}
	parts := strings.SplitN(strings.TrimSpace(output), "|", 3)
	if len(parts) != 3 || !containerIDPattern.MatchString(parts[0]) {
		return "", ErrDenied
	}
	var labels map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSpace(parts[2])), &labels); err != nil {
		return "", err
	}
	managed := labels[ManagedLabel] == ManagedValue && labels[OwnerLabel] == OwnerValue
	if dockerpolicy.PanelInfrastructureContainer(parts[1], managed) {
		return "", ErrDenied
	}
	return parts[0], nil
}

// executeCustomCreate runs a validated custom container. The image must
// already be on the host (pull it first) so a slow registry cannot time the
// request out half-way.
func resolveCanonicalHostPath(source string) (string, error) {
	cleaned := filepath.Clean(source)
	checked := cleaned
	var tail []string
	for {
		real, err := filepath.EvalSymlinks(checked)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return filepath.Clean(real), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(checked)
		if parent == checked {
			return cleaned, nil
		}
		tail = append(tail, filepath.Base(checked))
		checked = parent
	}
}

func (h *handler) executeCustomCreate(ctx context.Context, request protocol.DockerRequest) protocol.DockerResponse {
	canonicalBinds := make([]string, len(request.Binds))
	copy(canonicalBinds, request.Binds)
	for i, bind := range request.Binds {
		parts := strings.SplitN(bind, ":", 2)
		source := parts[0]
		if !strings.HasPrefix(source, "/") {
			continue
		}
		resolved, err := resolveCanonicalHostPath(source)
		if err != nil {
			return protocol.DockerResponse{Error: "host path " + source + " cannot be checked"}
		}
		if resolved == "/" || dockerpolicy.ProtectedHostPath(filepath.Clean(resolved)) {
			return protocol.DockerResponse{Error: "host path " + source + " is a system directory and cannot be mounted"}
		}
		if len(parts) == 2 {
			canonicalBinds[i] = resolved + ":" + parts[1]
		}
	}
	request.Binds = canonicalBinds
	image := strings.TrimSpace(request.ImageRef)
	if _, err := h.runner.Run(ctx, "image", "inspect", "--format", "{{.Id}}", image); err != nil {
		return protocol.DockerResponse{Error: "image " + image + " is not on this host yet; pull it first"}
	}
	output, err := h.runner.Run(ctx, dockerpolicy.CustomRunArgs(request)...)
	if err != nil {
		failure := safeDockerOperationFailure("create", output, err)
		fmt.Fprintf(os.Stderr, "Docker broker custom create failed: %s\n", failure)
		return protocol.DockerResponse{Error: failure}
	}
	return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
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
	case "events":
		return dockerpolicy.EventsArgs(request.EventsSince, request.EventsUntil)
	case "containers":
		return []string{"ps", "-a", "--format", dockerpolicy.ContainerListFormat}
	case "images":
		return []string{"images", "--format", dockerpolicy.ImageListFormat}
	case "volumes":
		return []string{"volume", "ls", "--format", dockerpolicy.VolumeListFormat}
	case "networks":
		return []string{"network", "ls", "--format", dockerpolicy.NetworkListFormat}
	case "network_inspect":
		if request.NetworkID != "" {
			return []string{"network", "inspect", "--format", "{{json .}}", request.NetworkID}
		}
		return []string{"network", "inspect", "--format", "{{json .}}", request.NetworkName}
	case "logs":
		return dockerpolicy.LogsArgs(ref, request.Tail, request.EventsSince, request.EventsUntil)
	case "inspect", dockerpolicy.RecoveryInspectAction:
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
