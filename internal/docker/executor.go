package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

var (
	ErrSSHUnavailable    = errors.New("docker SSH executor is unavailable")
	ErrUnsupportedMode   = errors.New("docker access mode is unsupported")
	ErrSocketDenied      = errors.New("docker socket access denied for SSH account")
	ErrBrokerUnavailable = errors.New("restricted Docker broker is unavailable")
	ErrBrokerRejected    = errors.New("restricted Docker broker rejected the request")
)

const directDockerBrokerPath = "/usr/local/sbin/server-panel-docker-broker"
const directHTTPProbeStatusMarker = "__PANEL_HEALTH_HTTP__"

type directBrokerResult struct {
	Handled  bool                    `json:"handled"`
	Response protocol.DockerResponse `json:"response"`
}

// DockerExecutor is the execution seam shared by Agent and Direct SSH hosts.
// Implementations receive only structured, already-authorized requests; they
// never accept arbitrary shell text from the browser.
type DockerExecutor interface {
	AccessMode() string
	Status(context.Context) (protocol.DockerResponse, error)
	ListContainers(context.Context) (protocol.DockerResponse, error)
	InspectContainer(context.Context, string) (protocol.DockerResponse, error)
	CreateContainer(context.Context, protocol.DockerRequest) (protocol.DockerResponse, error)
	StartContainer(context.Context, protocol.DockerRequest) (protocol.DockerResponse, error)
	StopContainer(context.Context, string) (protocol.DockerResponse, error)
	RestartContainer(context.Context, string) (protocol.DockerResponse, error)
	RemoveContainer(context.Context, string) (protocol.DockerResponse, error)
	RemoveImage(context.Context, string) (protocol.DockerResponse, error)
	ListImages(context.Context) (protocol.DockerResponse, error)
	ListVolumes(context.Context) (protocol.DockerResponse, error)
	ListNetworks(context.Context) (protocol.DockerResponse, error)
	InspectNetwork(context.Context, string) (protocol.DockerResponse, error)
	CreateNetwork(context.Context, string, string) (protocol.DockerResponse, error)
	RemoveNetwork(context.Context, string) (protocol.DockerResponse, error)
	ContainerLogs(context.Context, string, int) (protocol.DockerResponse, error)
	InstallCompose(context.Context) (protocol.DockerResponse, error)
	UninstallCompose(context.Context) (protocol.DockerResponse, error)
	ComposeAction(context.Context, string, string) (protocol.DockerResponse, error)
}

// HealthProbeExecutor is an optional Agent-only seam for declarative health
// probes. Keeping it separate preserves the legacy Docker executor contract
// while ensuring probes cannot fall back to arbitrary shell execution.
type HealthProbeExecutor interface {
	HealthProbe(context.Context, protocol.DockerRequest) (protocol.DockerResponse, error)
}

// AgentDockerExecutor sends the closed Docker protocol over an authenticated,
// purpose-bound Agent tunnel.
type AgentDockerExecutor struct {
	Sessions     *agentsession.Manager
	Tunnel       *agenttunnel.Manager
	User         hosts.User
	HostID       string
	ComposeRoots []string
}

func (e *AgentDockerExecutor) AccessMode() string { return "agent" }

func (e *AgentDockerExecutor) request(ctx context.Context, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if e == nil || e.Sessions == nil || e.Tunnel == nil {
		return protocol.DockerResponse{}, ErrAgentUnavailable
	}
	if ValidateRequestWithRoots(request, e.ComposeRoots) != nil {
		return protocol.DockerResponse{}, ErrInvalid
	}
	session, err := e.Sessions.Open(ctx, e.User, e.HostID, agentsession.Docker)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	defer e.Sessions.Close(session.ID)
	channel, err := e.Tunnel.Open(session)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	defer e.Tunnel.Close(session.ID)
	payload, _ := json.Marshal(request)
	if err = channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Docker), Payload: payload}); err != nil {
		return protocol.DockerResponse{}, err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return protocol.DockerResponse{}, receiveErr
		}
		if frame.Type == "error" {
			return protocol.DockerResponse{}, errors.New(frame.Error)
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.DockerResponse
		if err := json.Unmarshal(frame.Payload, &response); err != nil {
			return protocol.DockerResponse{}, ErrAgentUnavailable
		}
		if !response.Success && response.Error != "" && strings.ToLower(strings.TrimSpace(request.Action)) != "status" {
			// The Agent says so in words; the API answers it as a missing
			// broker (503 with the reason), not as a failed operation.
			if strings.TrimSpace(response.Error) == ErrBrokerUnavailable.Error() {
				return response, ErrBrokerUnavailable
			}
			return response, errors.New(response.Error)
		}
		return response, nil
	}
}

func (e *AgentDockerExecutor) Status(ctx context.Context) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "status"})
}
func (e *AgentDockerExecutor) ListContainers(ctx context.Context) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "containers"})
}
func (e *AgentDockerExecutor) InspectContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "inspect", ContainerID: id})
}
func (e *AgentDockerExecutor) RecoveryInspectContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: RecoveryInspectAction, ContainerID: id})
}
func (e *AgentDockerExecutor) CreateContainer(ctx context.Context, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	return e.request(ctx, request)
}
func (e *AgentDockerExecutor) StartContainer(ctx context.Context, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if !strings.EqualFold(strings.TrimSpace(request.Action), "start") || ValidateRequestWithRoots(request, e.ComposeRoots) != nil {
		return protocol.DockerResponse{}, ErrInvalid
	}
	return e.request(ctx, request)
}
func (e *AgentDockerExecutor) StopContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "stop", ContainerID: id, Confirm: true})
}
func (e *AgentDockerExecutor) RestartContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "restart", ContainerID: id, Confirm: true})
}
func (e *AgentDockerExecutor) RemoveContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "remove", ContainerID: id, Confirm: true})
}
func (e *AgentDockerExecutor) RemoveImage(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "image_remove", ImageID: id, Confirm: true})
}
func (e *AgentDockerExecutor) ListImages(ctx context.Context) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "images"})
}
func (e *AgentDockerExecutor) ListVolumes(ctx context.Context) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "volumes"})
}
func (e *AgentDockerExecutor) ListNetworks(ctx context.Context) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "networks"})
}
func (e *AgentDockerExecutor) InspectNetwork(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "network_inspect", NetworkID: id})
}
func (e *AgentDockerExecutor) CreateNetwork(ctx context.Context, name, driver string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "network_create", NetworkName: name, NetworkDriver: driver, Confirm: true})
}
func (e *AgentDockerExecutor) RemoveNetwork(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "network_remove", NetworkID: id, Confirm: true})
}
func (e *AgentDockerExecutor) ContainerLogs(ctx context.Context, id string, tail int) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "logs", ContainerID: id, Tail: tail})
}
func (e *AgentDockerExecutor) InstallCompose(ctx context.Context) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "compose_install", Confirm: true})
}

func (e *AgentDockerExecutor) UninstallCompose(ctx context.Context) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "compose_uninstall", Confirm: true})
}
func (e *AgentDockerExecutor) ComposeAction(ctx context.Context, action, composeFile string) (protocol.DockerResponse, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	return e.request(ctx, protocol.DockerRequest{Action: action, ComposeFile: composeFile, Confirm: action != "compose_ps"})
}

func (e *AgentDockerExecutor) HealthProbe(ctx context.Context, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	return e.request(ctx, request)
}

// SSHDockerExecutor runs the same structured Docker vocabulary through an
// authorized Direct SSH connection. Credentials are resolved only for the
// short-lived connection and are never placed in a command, log, or response.
type SSHDockerExecutor struct {
	Direct       *remote.DirectResolver
	SSH          remote.Connector
	HostKey      ssh.HostKeyCallback
	User         hosts.User
	HostID       string
	ComposeRoots []string
}

func (e *SSHDockerExecutor) AccessMode() string { return "ssh" }

func (e *SSHDockerExecutor) run(ctx context.Context, command string) (string, error) {
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return "", ErrSSHUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, e.User, e.HostID)
	if err != nil {
		return "", err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return "", err
	}
	defer client.Close()
	output, runErr := client.Run(ctx, command)
	return boundOutput(output), runErr
}

// brokerRequest uses the root-owned structured broker when its fixed
// executable is installed. Once present, broker errors are terminal; they are
// never retried through the user's direct Docker CLI privileges.
func (e *SSHDockerExecutor) brokerRequest(ctx context.Context, request protocol.DockerRequest) (protocol.DockerResponse, bool, error) {
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return protocol.DockerResponse{}, false, ErrSSHUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, e.User, e.HostID)
	if err != nil {
		return protocol.DockerResponse{}, false, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return protocol.DockerResponse{}, false, err
	}
	defer client.Close()
	probe, probeErr := client.Run(ctx, "test -x "+directDockerBrokerPath)
	if probeErr != nil {
		if errors.Is(probeErr, remote.ErrSSHRemoteCommand) && strings.TrimSpace(probe) == "" {
			return protocol.DockerResponse{}, false, nil
		}
		return protocol.DockerResponse{}, true, probeErr
	}
	body, err := json.Marshal(request)
	if err != nil || len(body) > 64<<10 {
		return protocol.DockerResponse{}, true, ErrInvalid
	}
	timeout := 0 * time.Second
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "create" || strings.HasPrefix(action, "compose_") || strings.HasPrefix(action, "project_") {
		timeout = 122 * time.Second
	}
	if extended := RegistryActionTimeout(action); extended > 0 {
		timeout = extended + 2*time.Second
	}
	command := directDockerBrokerPath + " --client-stdio"
	if strings.HasPrefix(action, "project_") || action == "registry_mirrors_set" {
		command = "sudo -n -- " + command
	}
	output, err := client.RunInputWithTimeout(ctx, command, body, timeout)
	if err != nil {
		return protocol.DockerResponse{}, true, err
	}
	decoder := json.NewDecoder(strings.NewReader(output))
	decoder.DisallowUnknownFields()
	var result directBrokerResult
	if decoder.Decode(&result) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return protocol.DockerResponse{}, true, ErrBrokerRejected
	}
	if !result.Handled {
		return result.Response, true, ErrBrokerUnavailable
	}
	if !result.Response.Success {
		if strings.TrimSpace(result.Response.Error) != "" {
			return result.Response, true, errors.New(result.Response.Error)
		}
		return result.Response, true, ErrBrokerRejected
	}
	return result.Response, true, nil
}

func (e *SSHDockerExecutor) Status(ctx context.Context) (protocol.DockerResponse, error) {
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "status"}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "if ! command -v docker >/dev/null 2>&1; then printf '__PANEL_DOCKER_NOT_INSTALLED__'; else docker --version; printf '\\n__PANEL_SERVER__\\n'; docker version --format '{{.Server.Version}}' 2>&1; printf '\\n__PANEL_SERVER_EXIT__%s\\n' \"$?\"; printf '__PANEL_COMPOSE__\\n'; if command -v docker-compose >/dev/null 2>&1; then docker-compose --version 2>/dev/null || true; else docker compose version --short 2>/dev/null || true; fi; fi")
	if err != nil && strings.TrimSpace(output) == "" {
		return protocol.DockerResponse{}, err
	}
	if strings.Contains(output, "__PANEL_DOCKER_NOT_INSTALLED__") {
		return protocol.DockerResponse{Success: false, Status: protocol.DockerStatus{Installed: false}, Error: "docker is not installed"}, nil
	}
	if err != nil && !strings.Contains(output, "Docker version") {
		return protocol.DockerResponse{}, err
	}
	serverMarker, serverExitMarker, composeMarker := "__PANEL_SERVER__", "__PANEL_SERVER_EXIT__", "__PANEL_COMPOSE__"
	clientPart := output
	serverPart := ""
	composePart := ""
	if index := strings.Index(output, serverMarker); index >= 0 {
		clientPart = output[:index]
		remainder := output[index+len(serverMarker):]
		if composeIndex := strings.Index(remainder, composeMarker); composeIndex >= 0 {
			serverPart, composePart = remainder[:composeIndex], remainder[composeIndex+len(composeMarker):]
		} else {
			serverPart = remainder
		}
	}
	serverPart, err = parseDockerServerPart(serverPart, serverExitMarker)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	status := protocol.DockerStatus{Installed: strings.TrimSpace(clientPart) != ""}
	if status.Installed {
		status.Version = parseDockerVersion(nonEmptyFirstLine(clientPart))
	}
	status.Version = strings.TrimSpace(status.Version)
	status.Running = strings.TrimSpace(nonEmptyFirstLine(serverPart)) != ""
	if status.Running {
		status.Version = strings.TrimSpace(nonEmptyFirstLine(serverPart))
	}
	status.ComposeVersion = strings.TrimSpace(nonEmptyFirstLine(composePart))
	return protocol.DockerResponse{Success: true, Status: status}, nil
}

func parseDockerServerPart(value, exitMarker string) (string, error) {
	index := strings.Index(value, exitMarker)
	if index < 0 {
		return strings.TrimSpace(value), nil
	}
	output := strings.TrimSpace(value[:index])
	exitCode := strings.TrimSpace(nonEmptyFirstLine(value[index+len(exitMarker):]))
	if exitCode != "0" {
		if strings.Contains(strings.ToLower(output), "permission denied") {
			return "", ErrSocketDenied
		}
		return "", nil
	}
	return output, nil
}

func (e *SSHDockerExecutor) ListContainers(ctx context.Context) (protocol.DockerResponse, error) {
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "containers"}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker ps -a --format "+shellQuote(ContainerListFormat))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	containers := ParseContainers(output)
	if args := ContainerTimesArgs(containers); args != nil {
		quoted := make([]string, len(args))
		for index, arg := range args {
			quoted[index] = shellQuote(arg)
		}
		// The times are a nicety: a failed read leaves them empty.
		if times, timesErr := e.run(ctx, "docker "+strings.Join(quoted, " ")); timesErr == nil {
			ApplyContainerTimes(containers, times)
		}
	}
	return protocol.DockerResponse{Success: true, Output: output, Containers: containers}, nil
}
func (e *SSHDockerExecutor) InspectContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	if !safeIdentifier(id) {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "inspect", ContainerID: id}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker inspect --format '{{json .}}' "+shellQuote(id))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	output = SanitizeInspect(output)
	if output == "" {
		return protocol.DockerResponse{}, errors.New("docker inspect response is invalid")
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}
func (e *SSHDockerExecutor) RecoveryInspectContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	if !safeIdentifier(id) {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: RecoveryInspectAction, ContainerID: id}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker inspect --format '{{json .}}' "+shellQuote(id))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	output = SanitizeRecoveryInspect(output)
	if output == "" {
		return protocol.DockerResponse{}, errors.New("docker inspect response is invalid")
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}
func (e *SSHDockerExecutor) CreateContainer(ctx context.Context, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if ValidateRequestWithRoots(request, e.ComposeRoots) != nil {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, request); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	if request.CommandProfile == ManagedCommandProfile {
		return protocol.DockerResponse{}, ErrBrokerUnavailable
	}
	if request.CommandProfile == CustomCommandProfile {
		image := shellQuote(strings.TrimSpace(request.ImageRef))
		if _, err := e.run(ctx, "docker image inspect --format '{{.Id}}' "+image); err != nil {
			return protocol.DockerResponse{}, fmt.Errorf("image %s is not on this host yet; pull it first", strings.TrimSpace(request.ImageRef))
		}
		parts := []string{"docker"}
		for _, arg := range CustomRunArgs(request) {
			parts = append(parts, shellQuote(arg))
		}
		output, err := e.run(ctx, strings.Join(parts, " "))
		if err != nil {
			return protocol.DockerResponse{}, err
		}
		return protocol.DockerResponse{Success: true, Output: output}, nil
	}
	// Every element is either a server-owned constant, a bounded integer, or a
	// validated identifier/image reference. There is no caller-provided shell
	// fragment, mount, device, capability, network, or environment option.
	cpu := strconv.FormatFloat(float64(request.CPUMilli)/1000, 'f', 3, 64)
	memory := strconv.Itoa(request.MemoryMiB) + "m"
	const hold = "trap 'exit 0' TERM INT; while :; do sleep 3600; done"
	command := "docker create --name " + shellQuote(request.ContainerName) +
		" --cpus " + shellQuote(cpu) +
		" --memory " + shellQuote(memory) +
		" --pids-limit 128 --read-only --tmpfs /tmp:rw,nosuid,nodev,noexec,size=16m" +
		" --security-opt no-new-privileges --cap-drop ALL --user 65534:65534" +
		" --entrypoint /bin/sh " + shellQuote(request.ImageRef) + " -c " + shellQuote(hold)
	output, err := e.run(ctx, command)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}
func (e *SSHDockerExecutor) StartContainer(ctx context.Context, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if !strings.EqualFold(strings.TrimSpace(request.Action), "start") || ValidateRequestWithRoots(request, e.ComposeRoots) != nil {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, request); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	return e.containerAction(ctx, "start", request.ContainerID)
}
func (e *SSHDockerExecutor) StopContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.containerAction(ctx, "stop", id)
}
func (e *SSHDockerExecutor) RestartContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.containerAction(ctx, "restart", id)
}
func (e *SSHDockerExecutor) RemoveContainer(ctx context.Context, id string) (protocol.DockerResponse, error) {
	return e.containerAction(ctx, "rm", id)
}
func (e *SSHDockerExecutor) RemoveImage(ctx context.Context, id string) (protocol.DockerResponse, error) {
	if !safeImageIdentifier(id) {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "image_remove", ImageID: id, Confirm: true}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker rmi "+shellQuote(id))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}
func (e *SSHDockerExecutor) containerAction(ctx context.Context, action, id string) (protocol.DockerResponse, error) {
	if !safeIdentifier(id) {
		return protocol.DockerResponse{}, ErrInvalid
	}
	brokerAction := action
	if action == "rm" {
		brokerAction = "remove"
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: brokerAction, ContainerID: id, Confirm: true}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker "+action+" "+shellQuote(id))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}
func (e *SSHDockerExecutor) ListImages(ctx context.Context) (protocol.DockerResponse, error) {
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "images"}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker images --format "+shellQuote(ImageListFormat))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output, Images: ParseImages(output)}, nil
}
func (e *SSHDockerExecutor) ListVolumes(ctx context.Context) (protocol.DockerResponse, error) {
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "volumes"}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker volume ls --format "+shellQuote(VolumeListFormat))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output, Volumes: ParseVolumes(output)}, nil
}
func (e *SSHDockerExecutor) ListNetworks(ctx context.Context) (protocol.DockerResponse, error) {
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "networks"}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker network ls --format "+shellQuote(NetworkListFormat))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output, Networks: ParseNetworks(output)}, nil
}
func (e *SSHDockerExecutor) InspectNetwork(ctx context.Context, id string) (protocol.DockerResponse, error) {
	if !safeIdentifier(id) {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "network_inspect", NetworkID: id}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker network inspect --format '{{json .}}' "+shellQuote(id))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	networks := ParseNetworks(output)
	if len(networks) == 0 {
		return protocol.DockerResponse{}, errors.New("docker network inspect response is invalid")
	}
	return protocol.DockerResponse{Success: true, Output: output, Networks: networks}, nil
}
func (e *SSHDockerExecutor) CreateNetwork(ctx context.Context, name, driver string) (protocol.DockerResponse, error) {
	if !safeIdentifier(name) || !safeNetworkDriver(driver) {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "network_create", NetworkName: name, NetworkDriver: driver, Confirm: true}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker network create --driver "+shellQuote(driver)+" "+shellQuote(name))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}
func (e *SSHDockerExecutor) RemoveNetwork(ctx context.Context, id string) (protocol.DockerResponse, error) {
	if !safeIdentifier(id) {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "network_remove", NetworkID: id, Confirm: true}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker network rm "+shellQuote(id))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}
func (e *SSHDockerExecutor) ContainerLogs(ctx context.Context, id string, tail int) (protocol.DockerResponse, error) {
	if tail <= 0 {
		tail = 200
	}
	if !safeIdentifier(id) || tail > MaxLogLines {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "logs", ContainerID: id, Tail: tail}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker logs --tail "+strconv.Itoa(tail)+" "+shellQuote(id))
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Logs: SplitLogs(output), Output: output}, nil
}
func (e *SSHDockerExecutor) InstallCompose(context.Context) (protocol.DockerResponse, error) {
	return protocol.DockerResponse{}, ErrUnsupportedMode
}
func (e *SSHDockerExecutor) UninstallCompose(context.Context) (protocol.DockerResponse, error) {
	return protocol.DockerResponse{}, ErrUnsupportedMode
}
func (e *SSHDockerExecutor) ComposeAction(ctx context.Context, action, composeFile string) (protocol.DockerResponse, error) {
	if e == nil {
		return protocol.DockerResponse{}, ErrSSHUnavailable
	}
	action = strings.ToLower(strings.TrimSpace(action))
	request := protocol.DockerRequest{Action: action, ComposeFile: composeFile, Confirm: action != "compose_ps"}
	if ValidateRequestWithRoots(request, e.ComposeRoots) != nil {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, request); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	resolved, err := e.resolveComposePath(ctx, composeFile)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	verb := map[string]string{
		"compose_validate": "config",
		"compose_services": "config --services",
		"compose_ps":       "ps --all --format json",
		"compose_pull":     "pull",
		"compose_up":       "up -d",
		"compose_down":     "down",
		"compose_start":    "start",
		"compose_stop":     "stop",
		"compose_restart":  "restart",
	}[action]
	if verb == "" {
		return protocol.DockerResponse{}, ErrInvalid
	}
	composeFileArg := shellQuote(resolved)
	output, err := e.run(ctx, "if command -v docker-compose >/dev/null 2>&1; then docker-compose -f "+composeFileArg+" "+verb+"; else docker compose -f "+composeFileArg+" "+verb+"; fi")
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}

// ComposeList returns `docker compose ls` JSON for the host.
func (e *SSHDockerExecutor) ComposeList(ctx context.Context) (protocol.DockerResponse, error) {
	if e == nil {
		return protocol.DockerResponse{}, ErrSSHUnavailable
	}
	request := protocol.DockerRequest{Action: "compose_ls"}
	if response, handled, brokerErr := e.brokerRequest(ctx, request); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, "docker compose ls --all --format json")
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return protocol.DockerResponse{Success: true, Output: output}, nil
}

func (e *SSHDockerExecutor) HealthProbe(ctx context.Context, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	command, err := directHealthProbeCommand(request)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	if e == nil {
		return protocol.DockerResponse{}, ErrSSHUnavailable
	}
	output, runErr := e.run(ctx, command)
	if runErr != nil {
		message := directHealthProbeFailure(request.Action, output, request.ExpectedStatus)
		return protocol.DockerResponse{Success: false, Error: message}, errors.New(message)
	}
	response := protocol.DockerResponse{Success: true}
	if strings.EqualFold(strings.TrimSpace(request.Action), "health_http") {
		response.StatusCode = request.ExpectedStatus
	}
	return response, nil
}

func directHealthProbeFailure(action, output string, expectedStatus int) string {
	if strings.EqualFold(strings.TrimSpace(action), "health_http") {
		for _, line := range strings.Split(output, "\n") {
			status := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), directHTTPProbeStatusMarker))
			if len(status) != 3 || strings.TrimSpace(line) == status {
				continue
			}
			valid := true
			for _, character := range status {
				if character < '0' || character > '9' {
					valid = false
					break
				}
			}
			if !valid {
				continue
			}
			if status == "000" {
				return "direct host health probe could not connect (HTTP 000)"
			}
			return fmt.Sprintf("direct host health probe returned HTTP %s; expected %d", status, expectedStatus)
		}
	}
	return "direct host health probe failed"
}

func directHealthProbeCommand(request protocol.DockerRequest) (string, error) {
	if err := ValidateRequestWithRoots(request, nil); err != nil {
		return "", ErrInvalid
	}
	seconds := request.HealthTimeout
	if seconds < 1 {
		seconds = 5
	}
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "health_http":
		parsed, err := url.Parse(strings.TrimSpace(request.HealthURL))
		if err != nil {
			return "", ErrInvalid
		}
		method := strings.ToUpper(strings.TrimSpace(request.HealthMethod))
		if method == "" {
			method = "GET"
		}
		return "status=$(curl --disable --noproxy '*' --silent --output /dev/null --write-out '%{http_code}' --max-time " + strconv.Itoa(seconds) + " --request " + shellQuote(method) + " -- " + shellQuote(parsed.String()) + " 2>/dev/null || true); printf '" + directHTTPProbeStatusMarker + "%s\\n' \"$status\"; test \"$status\" = " + shellQuote(strconv.Itoa(request.ExpectedStatus)), nil
	case "health_tcp":
		parsed, err := url.Parse(strings.TrimSpace(request.HealthURL))
		if err != nil {
			return "", ErrInvalid
		}
		probe := "exec 3<>/dev/tcp/" + parsed.Hostname() + "/" + parsed.Port()
		return "timeout " + strconv.Itoa(seconds) + "s bash -c " + shellQuote(probe), nil
	default:
		return "", ErrInvalid
	}
}

func (e *SSHDockerExecutor) resolveComposePath(ctx context.Context, composeFile string) (string, error) {
	output, err := e.run(ctx, "realpath -e -- "+shellQuote(composeFile))
	if err != nil {
		return "", err
	}
	resolved := strings.TrimSpace(strings.Split(output, "\n")[0])
	if resolved == "" || !composePathAllowed(resolved, e.ComposeRoots) {
		return "", ErrInvalid
	}
	return resolved, nil
}

var shellQuote = shellquote.Quote

func parseDockerVersion(value string) string {
	value = strings.TrimSpace(strings.TrimPrefix(value, "Docker version "))
	if comma := strings.IndexByte(value, ','); comma >= 0 {
		value = value[:comma]
	}
	return strings.TrimSpace(value)
}

func nonEmptyFirstLine(value string) string {
	for _, line := range strings.Split(value, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// ParseContainers/ParseImages/Inspect and logs helpers are shared by both
// executor implementations so their output bounds and secret policy match.
// List formats name every field explicitly: Docker before 17.x (e.g. the
// CentOS 7 docker 1.13 package) renders "{{json .}}" as "{}" for list
// commands, which made containers, images, volumes and networks look empty.
const (
	ContainerListFormat = `{"ID":{{json .ID}},"Names":{{json .Names}},"Image":{{json .Image}},"Status":{{json .Status}},"Ports":{{json .Ports}},"CreatedAt":{{json .CreatedAt}},"Labels":{{json .Labels}}}`
	ImageListFormat     = `{"ID":{{json .ID}},"Repository":{{json .Repository}},"Tag":{{json .Tag}},"Size":{{json .Size}},"CreatedAt":{{json .CreatedAt}}}`
	VolumeListFormat    = `{"Name":{{json .Name}},"Driver":{{json .Driver}},"Mountpoint":{{json .Mountpoint}}}`
	NetworkListFormat   = `{"ID":{{json .ID}},"Name":{{json .Name}},"Driver":{{json .Driver}},"Scope":{{json .Scope}}}`
)

func ParseContainers(value string) []protocol.DockerContainer {
	items := []protocol.DockerContainer{}
	for _, line := range strings.Split(strings.TrimSpace(value), "\n") {
		var row struct {
			ID        string `json:"ID"`
			Names     string `json:"Names"`
			Image     string `json:"Image"`
			Status    string `json:"Status"`
			Ports     string `json:"Ports"`
			CreatedAt string `json:"CreatedAt"`
			Labels    string `json:"Labels"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.ID == "" {
			continue
		}
		items = append(items, protocol.DockerContainer{ContainerID: row.ID, Name: row.Names, Image: row.Image, Status: row.Status, Managed: dockerPanelManaged(row.Labels), Ports: row.Ports, CreatedAt: row.CreatedAt})
	}
	return items
}

func dockerPanelManaged(labels string) bool {
	managed, owner := false, false
	for _, label := range strings.Split(labels, ",") {
		key, value, found := strings.Cut(strings.TrimSpace(label), "=")
		if !found {
			continue
		}
		switch strings.TrimSpace(key) {
		case "com.server-panel.managed":
			managed = strings.TrimSpace(value) == "true"
		case "com.server-panel.owner":
			owner = strings.TrimSpace(value) == "server-panel"
		}
	}
	return managed && owner
}

func ParseImages(value string) []protocol.DockerImage {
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

func ParseVolumes(value string) []protocol.DockerVolume {
	items := []protocol.DockerVolume{}
	for _, line := range strings.Split(strings.TrimSpace(value), "\n") {
		var row struct {
			Name       string `json:"Name"`
			Driver     string `json:"Driver"`
			Mountpoint string `json:"Mountpoint"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.Name == "" {
			continue
		}
		items = append(items, protocol.DockerVolume{Name: row.Name, Driver: row.Driver, Mountpoint: row.Mountpoint})
	}
	return items
}

func ParseNetworks(value string) []protocol.DockerNetwork {
	items := []protocol.DockerNetwork{}
	for _, line := range strings.Split(strings.TrimSpace(value), "\n") {
		var row struct {
			ID         string         `json:"ID"`
			Name       string         `json:"Name"`
			Driver     string         `json:"Driver"`
			Scope      string         `json:"Scope"`
			Containers map[string]any `json:"Containers"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.ID == "" {
			continue
		}
		containers := make([]string, 0, len(row.Containers))
		for id := range row.Containers {
			containers = append(containers, id)
		}
		items = append(items, protocol.DockerNetwork{NetworkID: row.ID, Name: row.Name, Driver: row.Driver, Scope: row.Scope, Containers: containers})
	}
	return items
}

func SanitizeInspect(value string) string {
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
	if json.Unmarshal([]byte(strings.TrimSpace(value)), &raw) != nil || raw.ID == "" {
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

// RecoveryInspectAction reads what the recycle bin needs to make a container
// again before it is deleted: its name, image, environment, command, labels,
// mounts, restart policy, published ports and limits. Unlike "inspect" it
// keeps the environment, so the panel asks for it only inside a delete that
// keeps a recovery point (never from the HTTP API), at the delete's own
// permission level.
const RecoveryInspectAction = "recovery_inspect"

// SanitizeRecoveryInspect keeps the fields of `docker inspect` that make the
// container again and drops the rest (state, mounts' sources on disk, network
// settings, the image's own history). Empty when the output is not one
// container.
func SanitizeRecoveryInspect(value string) string {
	var raw struct {
		ID     string `json:"Id"`
		Name   string `json:"Name"`
		Config struct {
			Image  string            `json:"Image"`
			Env    []string          `json:"Env"`
			Cmd    []string          `json:"Cmd"`
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		HostConfig struct {
			Binds         []string `json:"Binds"`
			RestartPolicy struct {
				Name string `json:"Name"`
			} `json:"RestartPolicy"`
			PortBindings map[string][]struct {
				HostIP   string `json:"HostIp"`
				HostPort string `json:"HostPort"`
			} `json:"PortBindings"`
			NanoCpus int64 `json:"NanoCpus"`
			Memory   int64 `json:"Memory"`
		} `json:"HostConfig"`
	}
	text := strings.TrimSpace(value)
	if strings.HasPrefix(text, "[") {
		var list []json.RawMessage
		if json.Unmarshal([]byte(text), &list) != nil || len(list) != 1 {
			return ""
		}
		text = string(list[0])
	}
	if json.Unmarshal([]byte(text), &raw) != nil || raw.ID == "" || raw.Config.Image == "" {
		return ""
	}
	out, err := json.Marshal(raw)
	if err != nil {
		return ""
	}
	return string(out)
}

func SplitLogs(value string) []string {
	value = boundOutput(value)
	lines := strings.Split(strings.TrimRight(value, "\r\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return []string{}
	}
	if len(lines) > MaxLogLines {
		lines = lines[len(lines)-MaxLogLines:]
	}
	return lines
}

func boundOutput(value string) string {
	if len(value) <= MaxLogBytes {
		return value
	}
	return value[len(value)-MaxLogBytes:]
}

func executeRequest(ctx context.Context, executor DockerExecutor, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if executor == nil {
		return protocol.DockerResponse{}, ErrUnavailable
	}
	if strings.HasPrefix(request.Action, "project_") {
		switch e := executor.(type) {
		case *SSHDockerExecutor:
			response, handled, err := e.brokerRequest(ctx, request)
			if !handled && err == nil {
				err = ErrBrokerUnavailable
			}
			return response, err
		case *AgentDockerExecutor:
			return e.request(ctx, request)
		default:
			return protocol.DockerResponse{}, ErrUnsupportedMode
		}
	}
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "status":
		return executor.Status(ctx)
	case "containers":
		return executor.ListContainers(ctx)
	case "inspect":
		return executor.InspectContainer(ctx, request.ContainerID)
	case RecoveryInspectAction:
		inspector, ok := executor.(interface {
			RecoveryInspectContainer(context.Context, string) (protocol.DockerResponse, error)
		})
		if !ok {
			return protocol.DockerResponse{}, ErrUnsupportedMode
		}
		return inspector.RecoveryInspectContainer(ctx, request.ContainerID)
	case "create":
		return executor.CreateContainer(ctx, request)
	case "start":
		return executor.StartContainer(ctx, request)
	case "stop":
		return executor.StopContainer(ctx, request.ContainerID)
	case "restart":
		return executor.RestartContainer(ctx, request.ContainerID)
	case "remove":
		return executor.RemoveContainer(ctx, request.ContainerID)
	case "image_remove":
		return executor.RemoveImage(ctx, request.ImageID)
	case "images":
		return executor.ListImages(ctx)
	case "volumes":
		return executor.ListVolumes(ctx)
	case "networks":
		return executor.ListNetworks(ctx)
	case "network_inspect":
		id := request.NetworkID
		if id == "" {
			id = request.NetworkName
		}
		return executor.InspectNetwork(ctx, id)
	case "network_create":
		driver := request.NetworkDriver
		if driver == "" {
			driver = "bridge"
		}
		return executor.CreateNetwork(ctx, request.NetworkName, driver)
	case "network_remove":
		id := request.NetworkID
		if id == "" {
			id = request.NetworkName
		}
		return executor.RemoveNetwork(ctx, id)
	case "logs":
		return executor.ContainerLogs(ctx, request.ContainerID, request.Tail)
	case "compose_ls":
		switch e := executor.(type) {
		case *AgentDockerExecutor:
			return e.request(ctx, request)
		case *SSHDockerExecutor:
			return e.ComposeList(ctx)
		default:
			return protocol.DockerResponse{}, ErrUnsupportedMode
		}
	case "compose_install":
		return executor.InstallCompose(ctx)
	case "compose_uninstall":
		return executor.UninstallCompose(ctx)
	case "compose_validate", "compose_ps", "compose_services", "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
		return executor.ComposeAction(ctx, strings.ToLower(strings.TrimSpace(request.Action)), request.ComposeFile)
	case "image_pull", "registry_mirrors", "registry_mirrors_set":
		registry, ok := executor.(RegistryExecutor)
		if !ok {
			return protocol.DockerResponse{}, ErrUnsupportedMode
		}
		switch strings.ToLower(strings.TrimSpace(request.Action)) {
		case "image_pull":
			return registry.PullImage(ctx, request.ImageRef)
		case "registry_mirrors":
			return registry.RegistryMirrors(ctx)
		default:
			return registry.SetRegistryMirrors(ctx, request.Mirrors, request.Restart)
		}
	case "image_updates", "container_update":
		// Both run in the root broker: on Agent hosts through the Agent, on
		// Direct SSH hosts when the broker is installed there.
		switch e := executor.(type) {
		case *AgentDockerExecutor:
			return e.request(ctx, request)
		case *SSHDockerExecutor:
			response, handled, err := e.brokerRequest(ctx, request)
			if handled || err != nil {
				return response, err
			}
			return protocol.DockerResponse{}, fmt.Errorf("%w: install the restricted Docker broker on this host first", ErrUnsupportedMode)
		default:
			return protocol.DockerResponse{}, ErrUnsupportedMode
		}
	case "health_http", "health_tcp":
		probe, ok := executor.(HealthProbeExecutor)
		if !ok {
			return protocol.DockerResponse{}, ErrUnsupportedMode
		}
		return probe.HealthProbe(ctx, request)
	default:
		return protocol.DockerResponse{}, fmt.Errorf("%w: action", ErrInvalid)
	}
}

var _ DockerExecutor = (*AgentDockerExecutor)(nil)
var _ DockerExecutor = (*SSHDockerExecutor)(nil)
