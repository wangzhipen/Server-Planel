package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sync/singleflight"
)

var (
	ErrDenied            = errors.New("docker host access denied")
	ErrAgentUnavailable  = errors.New("docker agent is unavailable")
	ErrAccessModeChanged = errors.New("docker access mode changed")
)

type Controller struct {
	Hosts  *hosts.AccessResolver
	Agents interface {
		ByHost(context.Context, string) (agent.Record, error)
	}
	Sessions            *agentsession.Manager
	Tunnel              *agenttunnel.Manager
	Store               *Service
	ComposeRoots        []string
	ComposeRootResolver func(context.Context, hosts.User, string) (string, error)
	Direct              *remote.DirectResolver
	SSH                 remote.Connector
	HostKey             ssh.HostKeyCallback
	refreshGroup        singleflight.Group
}

func (c *Controller) ValidateRequest(request protocol.DockerRequest) error {
	if c == nil {
		return ErrAgentUnavailable
	}
	return ValidateRequestWithRoots(request, c.ComposeRoots)
}

func (c *Controller) ValidateRequestForHost(ctx context.Context, user hosts.User, hostID string, request protocol.DockerRequest) error {
	if c == nil || c.Hosts == nil {
		return ErrAgentUnavailable
	}
	host, err := c.Hosts.AuthorizeHost(user, hostID)
	if err != nil || !host.Enabled {
		return ErrDenied
	}
	roots, err := c.composeRootsForHost(ctx, user, host, request)
	if err != nil {
		return err
	}
	return ValidateRequestWithRoots(request, roots)
}

func (c *Controller) Execute(ctx context.Context, user hosts.User, hostID string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	return c.execute(ctx, user, hostID, "", request)
}

// ExecuteWithMode replays a durable task only when the Host still exposes the
// execution mode selected when that task was created. This prevents a retry
// from silently moving between Agent and SSH credentials.
func (c *Controller) ExecuteWithMode(ctx context.Context, user hosts.User, hostID, accessMode string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	return c.execute(ctx, user, hostID, strings.ToLower(strings.TrimSpace(accessMode)), request)
}

func (c *Controller) execute(ctx context.Context, user hosts.User, hostID, expectedMode string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if c == nil || c.Hosts == nil {
		return protocol.DockerResponse{}, ErrUnavailable
	}
	if strings.HasPrefix(request.Action, "project_") || request.Action == "create" && request.CommandProfile == ManagedCommandProfile {
		if request.Action == "project_policy_set" && user.Role != "admin" {
			return protocol.DockerResponse{}, ErrDenied
		}
		request.ProjectOwner = user.ID
	}
	host, authErr := c.Hosts.AuthorizeHost(user, hostID)
	if authErr != nil || !host.Enabled {
		return protocol.DockerResponse{}, ErrDenied
	}
	if expectedMode != "" && expectedMode != hostAccessMode(host) {
		return protocol.DockerResponse{}, ErrAccessModeChanged
	}
	roots, err := c.composeRootsForHost(ctx, user, host, request)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	if ValidateRequestWithRoots(request, roots) != nil {
		return protocol.DockerResponse{}, ErrInvalid
	}
	if requiresContainer(request.Action) && strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") && c.Store != nil {
		snapshot, snapshotErr := c.Store.Snapshot(ctx, hostID)
		if snapshotErr != nil {
			return protocol.DockerResponse{}, ErrAgentUnavailable
		}
		if !snapshotHasContainer(snapshot, request.ContainerID) || mutatesPanelInfrastructure(request.Action, snapshotContainers(snapshot), request.ContainerID) {
			return protocol.DockerResponse{}, ErrDenied
		}
	}
	if requiresImage(request.Action) && strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") && c.Store != nil {
		snapshot, snapshotErr := c.Store.Snapshot(ctx, hostID)
		if snapshotErr != nil || !snapshotHasImage(snapshot, request.ImageID) {
			return protocol.DockerResponse{}, ErrDenied
		}
	}
	executor, err := c.executorForHost(ctx, user, host, roots)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	if requiresContainer(request.Action) && !strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") {
		containers, listErr := executor.ListContainers(ctx)
		if listErr != nil {
			return protocol.DockerResponse{}, listErr
		}
		if !responseHasContainer(containers, request.ContainerID) || mutatesPanelInfrastructure(request.Action, containers.Containers, request.ContainerID) {
			// Do not disclose whether an arbitrary identifier exists on a host.
			return protocol.DockerResponse{}, ErrDenied
		}
	}
	if requiresImage(request.Action) && !strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") {
		images, listErr := executor.ListImages(ctx)
		if listErr != nil {
			return protocol.DockerResponse{}, listErr
		}
		found := false
		for _, item := range images.Images {
			if item.ImageID == request.ImageID {
				found = true
				break
			}
		}
		if !found {
			return protocol.DockerResponse{}, ErrDenied
		}
	}
	return executeRequest(ctx, executor, request)
}

func (c *Controller) Refresh(ctx context.Context, user hosts.User, hostID string) (Snapshot, error) {
	return c.refresh(ctx, user, hostID, "")
}

func (c *Controller) RefreshWithMode(ctx context.Context, user hosts.User, hostID, accessMode string) (Snapshot, error) {
	return c.refresh(ctx, user, hostID, strings.ToLower(strings.TrimSpace(accessMode)))
}

func (c *Controller) refresh(ctx context.Context, user hosts.User, hostID, expectedMode string) (Snapshot, error) {
	if c == nil || c.Hosts == nil {
		return Snapshot{}, ErrUnavailable
	}
	executor, host, err := c.executor(ctx, user, hostID)
	if err != nil {
		return Snapshot{}, err
	}
	if expectedMode != "" && expectedMode != hostAccessMode(host) {
		return Snapshot{}, ErrAccessModeChanged
	}
	sfKey := hostID + ":" + expectedMode + ":" + hostAccessMode(host)
	val, sfErr, _ := c.refreshGroup.Do(sfKey, func() (any, error) {
		return c.refreshUncached(ctx, executor, hostID)
	})
	if sfErr != nil {
		return Snapshot{}, sfErr
	}
	return val.(Snapshot), nil
}

func (c *Controller) refreshUncached(ctx context.Context, executor DockerExecutor, hostID string) (Snapshot, error) {
	status, err := executor.Status(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if c.Store == nil {
		return Snapshot{}, ErrUnavailable
	}
	accessMode := executor.AccessMode()
	writeReady := status.Status.Running && (accessMode == "ssh" || status.Status.ManagedWriteReady)
	hostSnapshot := Host{DockerVersion: status.Status.Version, ComposeVersion: status.Status.ComposeVersion, Installed: status.Status.Installed, Running: status.Status.Running, Status: "not_installed", AccessMode: accessMode}
	if status.Status.Installed {
		hostSnapshot.Status = "stopped"
		if status.Status.Running {
			hostSnapshot.Status = "running"
		}
	}
	containers := []Container{}
	images := []Image{}
	if status.Status.Running {
		var (
			containerResponse protocol.DockerResponse
			imageResponse     protocol.DockerResponse
			containerErr      error
			imageErr          error
			wg                sync.WaitGroup
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			containerResponse, containerErr = executor.ListContainers(ctx)
		}()
		go func() {
			defer wg.Done()
			imageResponse, imageErr = executor.ListImages(ctx)
		}()
		wg.Wait()
		if containerErr != nil {
			return Snapshot{}, containerErr
		}
		for _, item := range containerResponse.Containers {
			containers = append(containers, Container{ContainerID: item.ContainerID, Name: item.Name, Image: item.Image, Status: item.Status, Managed: item.Managed, Ports: item.Ports, CreatedAt: parseAgentTime(item.CreatedAt), StartedAt: item.StartedAt, FinishedAt: item.FinishedAt})
		}
		if imageErr != nil {
			return Snapshot{}, imageErr
		}
		for _, item := range imageResponse.Images {
			images = append(images, Image{ImageID: item.ImageID, Repository: item.Repository, Tag: item.Tag, Size: item.Size, CreatedAt: parseAgentTime(item.CreatedAt)})
		}
	}
	if err = c.Store.Replace(ctx, hostID, hostSnapshot, containers, images); err != nil {
		return Snapshot{}, err
	}
	snapshot, err := c.Store.Snapshot(ctx, hostID)
	if err != nil {
		return Snapshot{}, err
	}
	// Write readiness is intentionally live and ephemeral. It is derived from
	// the authenticated direct SSH session or the restricted Agent broker and
	// never persisted as a potentially stale permission bit.
	snapshot.Host.WriteReady = writeReady
	// Managed is a live Docker label result, not persisted state. Overlay the
	// current authenticated listing after the durable snapshot read so UI write
	// controls never rely on stale or user-supplied ownership metadata.
	for i := range snapshot.Containers {
		for _, current := range containers {
			if snapshot.Containers[i].ContainerID == current.ContainerID {
				snapshot.Containers[i].Managed = current.Managed
				break
			}
		}
	}
	return snapshot, nil
}

func (c *Controller) executor(ctx context.Context, user hosts.User, hostID string) (DockerExecutor, hosts.Host, error) {
	if c == nil || c.Hosts == nil {
		return nil, hosts.Host{}, ErrUnavailable
	}
	host, err := c.Hosts.AuthorizeHost(user, hostID)
	if err != nil || !host.Enabled {
		return nil, hosts.Host{}, ErrDenied
	}
	executor, err := c.executorForHost(ctx, user, host, c.ComposeRoots)
	return executor, host, err
}

func (c *Controller) executorForHost(ctx context.Context, user hosts.User, host hosts.Host, composeRoots []string) (DockerExecutor, error) {
	switch hostAccessMode(host) {
	case "agent":
		if c.Agents == nil || c.Sessions == nil || c.Tunnel == nil {
			return nil, ErrAgentUnavailable
		}
		record, recordErr := c.Agents.ByHost(ctx, host.ID)
		if recordErr != nil || !linuxIdentity(host.OS, record.Identity.OS) || !hasCapability(record.Identity.Capabilities, Capability) {
			return nil, ErrAgentUnavailable
		}
		// An Agent that is away is the host being offline, not Docker
		// failing: say so the same way every page does (B2-03).
		if !c.Tunnel.Online(record.AgentID) {
			return nil, fmt.Errorf("%w: %w", ErrAgentUnavailable, agentsession.ErrOffline)
		}
		return &AgentDockerExecutor{Sessions: c.Sessions, Tunnel: c.Tunnel, User: user, HostID: host.ID, ComposeRoots: composeRoots}, nil
	case "ssh":
		// Hosts created through the V8 form may legitimately have an
		// unknown OS until the first direct capability probe. A direct SSH
		// Docker request can safely perform the same remote command probe;
		// keep an explicit non-Linux value fail-closed.
		if !linuxIdentity(host.OS, "") && !strings.EqualFold(strings.TrimSpace(host.OS), "unknown") && strings.TrimSpace(host.OS) != "" {
			return nil, ErrUnavailable
		}
		return &SSHDockerExecutor{Direct: c.Direct, SSH: c.SSH, HostKey: c.HostKey, User: user, HostID: host.ID, ComposeRoots: composeRoots}, nil
	default:
		return nil, ErrUnsupportedMode
	}
}

func (c *Controller) composeRootsForHost(ctx context.Context, user hosts.User, host hosts.Host, request protocol.DockerRequest) ([]string, error) {
	roots := append([]string(nil), c.ComposeRoots...)
	if !strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") || strings.TrimSpace(request.ComposeFile) == "" || c.ComposeRootResolver == nil {
		return roots, nil
	}
	root, err := c.ComposeRootResolver(ctx, user, host.ID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(root) != "" {
		roots = append(roots, root)
	}
	return roots, nil
}

func hostAccessMode(host hosts.Host) string {
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") {
		return "ssh"
	}
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") {
		return "agent"
	}
	return ""
}

func hasCapability(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), wanted) {
			return true
		}
	}
	return false
}

func linuxIdentity(hostOS, agentOS string) bool {
	return isLinuxOS(hostOS) || isLinuxOS(agentOS)
}

// isLinuxOS accepts the distribution labels persisted by the host capability
// probe (for example "CentOS 7 x86_64"), not only the generic "linux" label.
// Docker and other Linux-only executors must not become unavailable merely
// because the probe returned a concrete distribution name.
func isLinuxOS(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "" {
		return false
	}
	for _, token := range []string{"linux", "alpine", "amazon", "arch", "centos", "debian", "fedora", "opensuse", "oracle", "rhel", "rocky", "suse", "ubuntu", "almalinux"} {
		if strings.Contains(normalized, token) {
			return true
		}
	}
	return false
}

func requiresContainer(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "logs", "inspect", RecoveryInspectAction, "start", "stop", "restart", "remove":
		return true
	default:
		return false
	}
}

// mutatesPanelInfrastructure refuses lifecycle changes to the containers the
// panel itself runs on (its database), whichever transport is used.
func mutatesPanelInfrastructure(action string, containers []protocol.DockerContainer, containerID string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "start", "stop", "restart", "remove":
	default:
		return false
	}
	for _, item := range containers {
		if item.ContainerID == containerID {
			return PanelInfrastructureContainer(item.Name, item.Managed)
		}
	}
	return false
}

func snapshotContainers(snapshot Snapshot) []protocol.DockerContainer {
	items := make([]protocol.DockerContainer, 0, len(snapshot.Containers))
	for _, item := range snapshot.Containers {
		items = append(items, protocol.DockerContainer{ContainerID: item.ContainerID, Name: item.Name, Managed: item.Managed})
	}
	return items
}

func requiresImage(action string) bool {
	return strings.EqualFold(strings.TrimSpace(action), "image_remove")
}

func snapshotHasContainer(snapshot Snapshot, containerID string) bool {
	for _, item := range snapshot.Containers {
		if item.ContainerID == containerID {
			return true
		}
	}
	return false
}

func snapshotHasImage(snapshot Snapshot, imageID string) bool {
	for _, item := range snapshot.Images {
		if item.ImageID == imageID {
			return true
		}
	}
	return false
}

func responseHasContainer(response protocol.DockerResponse, containerID string) bool {
	for _, item := range response.Containers {
		if item.ContainerID == containerID {
			return true
		}
	}
	return false
}

func parseAgentTime(value string) (result time.Time) {
	if value == "" {
		return time.Time{}
	}
	result, _ = time.Parse(time.RFC3339Nano, value)
	return result
}
