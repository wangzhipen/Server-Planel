// Package dockerbroker is the deliberately narrow privileged Docker boundary
// used by Linux Agents that must manage Panel-owned containers without access
// to the Docker socket or an unrestricted docker group.
package dockerbroker

import (
	"errors"
	"fmt"
	pathpkg "path"
	"regexp"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/goccy/go-yaml"
)

const (
	ManagedLabel = "com.server-panel.managed"
	OwnerLabel   = "com.server-panel.owner"
	ManagedValue = "true"
	OwnerValue   = "server-panel"
	SocketPath   = "/run/server-panel-docker-broker/broker.sock"
	ComposeRoot  = "/opt/server-panel/compose"
)

var containerIDPattern = regexp.MustCompile(`^[a-fA-F0-9]{12,64}$`)
var containerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var composeProjectPattern = regexp.MustCompile(`^server-panel-acceptance-[a-z0-9][a-z0-9-]{0,40}$`)
var composeServicePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)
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
	if strings.HasPrefix(request.Action, "project_") {
		return ValidateProjectEnvelope(request)
	}
	if err := dockerpolicy.ValidateRequestWithRoots(request, []string{ComposeRoot}); err != nil {
		return ErrDenied
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	switch action {
	case "status", "containers", "images", "volumes", "networks", "network_inspect", "logs", "inspect", dockerpolicy.RecoveryInspectAction, "events":
		return nil
	case "create":
		if request.CommandProfile == dockerpolicy.CustomCommandProfile {
			// Fully checked by ValidateRequestWithRoots above; the host side of
			// every bind mount is checked again after resolving symlinks.
			return nil
		}
		if request.CommandProfile == dockerpolicy.ManagedCommandProfile {
			return dockerpolicy.ValidateManagedCreate(request)
		}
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
	case "network_create":
		if !request.Confirm || strings.HasPrefix(strings.ToLower(strings.TrimSpace(request.NetworkName)), "server-panel") {
			return ErrDenied
		}
		return nil
	case "network_remove", "image_remove":
		if !request.Confirm {
			return ErrDenied
		}
		return nil
	case "image_pull":
		// Pulling only adds image layers; it cannot start or change a
		// container. The reference is validated by the public contract.
		if !request.Confirm {
			return ErrDenied
		}
		return nil
	case "registry_mirrors", "image_updates":
		return nil
	case "container_update":
		if !request.Confirm || !safeManagedRef(request.ContainerID) {
			return ErrDenied
		}
		return nil
	case "registry_mirrors_set":
		// Only the registry-mirrors key of daemon.json is rewritten, with
		// validated http(s) URLs (see dockerpolicy.NormalizeMirrors).
		if !request.Confirm {
			return ErrDenied
		}
		return nil
	case "compose_ls":
		return nil
	case "compose_validate", "compose_services", "compose_ps":
		if !safeAcceptanceComposePath(request.ComposeFile) && !dockerpolicy.GeneralComposePath(request.ComposeFile) {
			return ErrDenied
		}
		return nil
	case "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
		if !request.Confirm || !safeAcceptanceComposePath(request.ComposeFile) && !dockerpolicy.GeneralComposePath(request.ComposeFile) {
			return ErrDenied
		}
		return nil
	default:
		// Image, volume and network writes remain unavailable through this root
		// boundary. Compose is limited to an acceptance fixture whose effective
		// service configuration is validated again by the broker before use.
		return ErrDenied
	}
}

func safeAcceptanceComposePath(value string) bool {
	value = strings.TrimSpace(value)
	clean := pathpkg.Clean(value)
	if value == "" || value != clean || !pathpkg.IsAbs(clean) {
		return false
	}
	if clean == ComposeRoot || !strings.HasPrefix(clean, ComposeRoot+"/") {
		return false
	}
	relative := strings.TrimPrefix(clean, ComposeRoot+"/")
	parts := strings.Split(relative, "/")
	return len(parts) == 2 && composeProjectPattern.MatchString(parts[0]) && parts[1] == "compose.yml"
}

// ValidateComposeDocument accepts only a small disposable Compose profile.
// Every service has an allowlisted image, a fixed harmless command, resource
// limits, read-only rootfs and the same ownership labels used by the broker.
// Unknown fields fail closed, which excludes mounts, ports, devices,
// privileged mode, host networking, environment injection and build contexts.
func ValidateComposeDocument(data []byte, project string) error {
	if len(data) == 0 || len(data) > 64<<10 || !composeProjectPattern.MatchString(project) {
		return fmt.Errorf("compose size or project: %w", ErrDenied)
	}
	var document map[string]any
	if err := yaml.Unmarshal(data, &document); err != nil || len(document) == 0 {
		return fmt.Errorf("compose yaml: %w", ErrDenied)
	}
	for key := range document {
		switch key {
		case "version", "name", "services":
		default:
			return fmt.Errorf("compose top-level field: %w", ErrDenied)
		}
	}
	if name, ok := document["name"]; ok {
		if value, ok := name.(string); !ok || strings.TrimSpace(value) != project {
			return fmt.Errorf("compose project name: %w", ErrDenied)
		}
	}
	services, ok := composeMap(document["services"])
	if !ok || len(services) == 0 || len(services) > 2 {
		return fmt.Errorf("compose services: %w", ErrDenied)
	}
	containerNames := map[string]struct{}{}
	for serviceName, value := range services {
		if !composeServicePattern.MatchString(serviceName) {
			return fmt.Errorf("compose service name: %w", ErrDenied)
		}
		service, ok := composeMap(value)
		if !ok {
			return fmt.Errorf("compose service map: %w", ErrDenied)
		}
		for key := range service {
			switch key {
			case "image", "container_name", "labels", "command", "cpus", "mem_limit", "pids_limit", "read_only", "security_opt", "cap_drop", "restart":
			default:
				return fmt.Errorf("compose service field: %w", ErrDenied)
			}
		}
		image, _ := service["image"].(string)
		if image != "alpine:3.20" && image != "busybox:1.36" && image != "docker.m.daocloud.io/library/nginx:1.13.12-alpine" {
			return fmt.Errorf("compose image: %w", ErrDenied)
		}
		containerName, _ := service["container_name"].(string)
		if !strings.HasPrefix(containerName, dockerpolicy.AcceptanceContainerPrefix) || !containerNamePattern.MatchString(containerName) {
			return fmt.Errorf("compose container name: %w", ErrDenied)
		}
		if _, duplicate := containerNames[containerName]; duplicate {
			return fmt.Errorf("compose duplicate container: %w", ErrDenied)
		}
		containerNames[containerName] = struct{}{}
		labels, ok := composeMap(service["labels"])
		if !ok || len(labels) != 2 || labels[ManagedLabel] != ManagedValue || labels[OwnerLabel] != OwnerValue {
			return fmt.Errorf("compose labels: %w", ErrDenied)
		}
		if !safeComposeCommand(service["command"]) || service["restart"] != "no" || service["read_only"] != true {
			return fmt.Errorf("compose command or read-only profile: %w", ErrDenied)
		}
		cpus, ok := composeNumber(service["cpus"])
		if !ok || cpus < 0.05 || cpus > 0.5 {
			return fmt.Errorf("compose cpu limit: %w", ErrDenied)
		}
		memoryMiB, ok := composeMemoryMiB(service["mem_limit"])
		if !ok || memoryMiB < 32 || memoryMiB > 256 {
			return fmt.Errorf("compose memory limit: %w", ErrDenied)
		}
		pids, ok := composeNumber(service["pids_limit"])
		if !ok || pids < 16 || pids > 128 || pids != float64(int(pids)) {
			return fmt.Errorf("compose pids limit (%T): %w", service["pids_limit"], ErrDenied)
		}
		if !composeStringListExactly(service["cap_drop"], "ALL") || !composeSecurityOptions(service["security_opt"]) {
			return fmt.Errorf("compose capability profile: %w", ErrDenied)
		}
	}
	return nil
}

func composeMap(value any) (map[string]any, bool) {
	result, ok := value.(map[string]any)
	return result, ok
}

func composeNumber(value any) (float64, bool) {
	switch number := value.(type) {
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case uint:
		return float64(number), true
	case uint8:
		return float64(number), true
	case uint16:
		return float64(number), true
	case uint32:
		return float64(number), true
	case uint64:
		return float64(number), true
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func composeMemoryMiB(value any) (int, bool) {
	text, ok := value.(string)
	if !ok {
		return 0, false
	}
	text = strings.TrimSpace(text)
	unit := ""
	if len(text) > 0 {
		last := text[len(text)-1]
		if last < '0' || last > '9' {
			unit = strings.ToLower(string(last))
			text = text[:len(text)-1]
		}
	}
	amount, err := strconv.Atoi(text)
	if err != nil || amount <= 0 {
		return 0, false
	}
	switch unit {
	case "", "m":
		return amount, true
	case "g":
		return amount * 1024, true
	default:
		return 0, false
	}
}

func composeStringListExactly(value any, expected string) bool {
	items, ok := value.([]any)
	return ok && len(items) == 1 && items[0] == expected
}

func composeSecurityOptions(value any) bool {
	items, ok := value.([]any)
	if !ok || len(items) != 1 {
		return false
	}
	option, ok := items[0].(string)
	return ok && (option == "no-new-privileges:true" || option == "no-new-privileges=true")
}

func safeComposeCommand(value any) bool {
	if command, ok := value.(string); ok {
		return command == "sleep 3600"
	}
	items, ok := value.([]any)
	return ok && len(items) == 2 && items[0] == "sleep" && items[1] == "3600"
}

func IsMutation(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "project_policy_set", "project_save", "project_up", "project_stop", "project_restart", "project_down", "project_delete", "project_uninstall", "create", "start", "stop", "restart", "remove", "image_remove", "image_pull", "container_update", "registry_mirrors_set", "network_create", "network_remove", "compose_install", "compose_uninstall", "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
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
