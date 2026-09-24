// Package dockerbroker is the deliberately narrow privileged Docker boundary
// used by Linux Agents that must manage Panel-owned containers without access
// to the Docker socket or an unrestricted docker group.
package dockerbroker

import (
	"errors"
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
)

const (
	ManagedLabel = "com.server-panel.managed"
	OwnerLabel   = "com.server-panel.owner"
	ManagedValue = "true"
	OwnerValue   = "server-panel"
	SocketPath   = "/run/server-panel-docker-broker/broker.sock"
)

var containerIDPattern = regexp.MustCompile(`^[a-fA-F0-9]{12,64}$`)
var containerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var allowedAcceptanceImages = map[string]struct{}{
	"alpine:3.20":  {},
	"busybox:1.36": {},
	"docker.m.daocloud.io/library/nginx:1.13.12-alpine": {},
}

var ErrDenied = errors.New("Docker broker request denied")

// ValidateRequest adds broker policy on top of the public Docker request
// contract. The broker accepts reads, a constrained acceptance create profile,
// and mutations that explicitly target a Panel-managed container.
func ValidateRequest(request protocol.DockerRequest) error {
	if err := dockerpolicy.ValidateRequest(request); err != nil {
		return ErrDenied
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	switch action {
	case "status", "containers", "images", "volumes", "networks", "network_inspect", "logs", "inspect":
		return nil
	case "create":
		if !request.Confirm || !strings.HasPrefix(strings.TrimSpace(request.ContainerName), dockerpolicy.AcceptanceContainerPrefix) || request.CommandProfile != dockerpolicy.AcceptanceCommandProfile || request.CPUMilli < dockerpolicy.MinAcceptanceCPUMilli || request.CPUMilli > dockerpolicy.MaxAcceptanceCPUMilli || request.MemoryMiB < dockerpolicy.MinAcceptanceMemoryMiB || request.MemoryMiB > dockerpolicy.MaxAcceptanceMemoryMiB {
			return ErrDenied
		}
		if _, allowed := allowedAcceptanceImages[strings.TrimSpace(request.ImageRef)]; !allowed {
			return ErrDenied
		}
		return nil
	case "start", "stop", "restart", "remove":
		if !request.Confirm || !safeManagedRef(request.ContainerID) {
			return ErrDenied
		}
		return nil
	default:
		// Compose, image, volume and network writes remain unavailable through
		// this root boundary until they have equally narrow ownership rules.
		return ErrDenied
	}
}

func IsMutation(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "create", "start", "stop", "restart", "remove", "image_remove", "network_create", "network_remove", "compose_install", "compose_uninstall", "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
		return true
	default:
		return false
	}
}

func safeManagedRef(value string) bool {
	value = strings.TrimSpace(value)
	if containerIDPattern.MatchString(value) {
		return true
	}
	// Ownership is established from live Docker labels immediately before the
	// operation. Keep reference syntax closed here, but allow existing Panel
	// application containers whose names are not acceptance-prefixed.
	return containerNamePattern.MatchString(value)
}
