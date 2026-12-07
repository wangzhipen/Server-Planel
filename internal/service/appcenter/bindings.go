// Ports, volumes and resources an application binds to, and the checks on them.

package appcenter

import (
	"context"
	"path"
	"regexp"
	"strconv"
	"strings"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func (s *Service) addPortConflicts(ctx context.Context, actor hosts.User, hostID string, template coreapp.AppTemplate, requested map[string]int) ([]coreapp.PortConflict, error) {
	used := map[int]string{}
	for _, item := range template.Ports {
		port := item.DefaultPort
		if requested != nil && requested[item.Name] > 0 {
			port = requested[item.Name]
		}
		if port > 0 {
			used[port] = item.Name
		}
	}
	if s.Docker == nil {
		return nil, coreapp.ErrUnsupported
	}
	snapshot, err := s.Docker.Snapshot(ctx, actor, hostID)
	if err != nil {
		return nil, err
	}
	conflicts := []coreapp.PortConflict{}
	re := regexp.MustCompile(`(?:^|\s|,)(?:[^: ]+:)?(\d+)->`)
	for _, container := range snapshot.Containers {
		matches := re.FindAllStringSubmatch(container.Ports, -1)
		for _, match := range matches {
			port, _ := strconv.Atoi(match[1])
			if _, ok := used[port]; ok {
				conflicts = append(conflicts, coreapp.PortConflict{Port: port, Protocol: "tcp", Occupier: container.Name, Suggested: nextPort(port, used)})
			}
		}
	}
	return conflicts, nil
}

func nextPort(port int, used map[int]string) int {
	for candidate := port + 1; candidate < 65536; candidate++ {
		if _, ok := used[candidate]; !ok {
			return candidate
		}
	}
	return 0
}

func portMap(bindings []coreapp.PortBinding) map[string]int {
	result := make(map[string]int, len(bindings))
	for _, binding := range bindings {
		result[binding.Name] = binding.HostPort
	}
	return result
}

func volumeMap(bindings []coreapp.VolumeBinding) map[string]string {
	result := make(map[string]string, len(bindings))
	for _, binding := range bindings {
		result[binding.Name] = binding.HostPath
	}
	return result
}

func matchesArchitecture(supported []string, actual string) bool {
	actual = strings.ToLower(strings.TrimSpace(actual))
	switch actual {
	case "x86_64", "x86-64":
		actual = "amd64"
	case "aarch64":
		actual = "arm64"
	}
	for _, value := range supported {
		if strings.EqualFold(strings.TrimSpace(value), actual) {
			return true
		}
	}
	return false
}

func parseResourceBytes(value string) (int64, bool) {
	parts := strings.Fields(strings.ToLower(strings.TrimSpace(value)))
	if len(parts) == 0 {
		return 0, false
	}
	number, err := strconv.ParseFloat(parts[0], 64)
	if err != nil || number <= 0 {
		return 0, false
	}
	multiplier := float64(1)
	if len(parts) > 1 {
		switch strings.TrimSpace(parts[1]) {
		case "b":
			multiplier = 1
		case "kb", "kib":
			multiplier = 1024
		case "mb", "mib":
			multiplier = 1024 * 1024
		case "gb", "gib":
			multiplier = 1024 * 1024 * 1024
		case "tb", "tib":
			multiplier = 1024 * 1024 * 1024 * 1024
		default:
			return 0, false
		}
	}
	bytes := number * multiplier
	if bytes > float64(^uint64(0)>>1) {
		return 0, false
	}
	return int64(bytes), true
}

func bindings(template coreapp.AppTemplate, requestedPorts map[string]int, requestedVolumes map[string]string) ([]coreapp.PortBinding, []coreapp.VolumeBinding, error) {
	return bindingsWithManagedRoot(template, requestedPorts, requestedVolumes, "")
}

func bindingsWithManagedRoot(template coreapp.AppTemplate, requestedPorts map[string]int, requestedVolumes map[string]string, managedRoot string) ([]coreapp.PortBinding, []coreapp.VolumeBinding, error) {
	managedRoot = path.Clean(strings.TrimSpace(managedRoot))
	if managedRoot == "." {
		managedRoot = ""
	}
	for name, host := range requestedPorts {
		spec, ok := findTemplatePort(template, name)
		if !ok || host < 1 || host > 65535 || (!spec.Mutable && host != spec.DefaultPort) {
			return nil, nil, coreapp.ErrInvalidConfiguration
		}
	}
	ports := []coreapp.PortBinding{}
	for _, spec := range template.Ports {
		host := spec.DefaultPort
		if requestedPorts != nil && requestedPorts[spec.Name] > 0 {
			host = requestedPorts[spec.Name]
		}
		if host < 1 || host > 65535 {
			return nil, nil, coreapp.ErrInvalidConfiguration
		}
		ports = append(ports, coreapp.PortBinding{Name: spec.Name, Protocol: spec.Protocol, ContainerPort: spec.ContainerPort, HostPort: host})
	}
	for name, host := range requestedVolumes {
		spec, ok := findTemplateVolume(template, name)
		pathAllowed := coreapp.PathAllowed(host, spec.AllowedRoots)
		if managedRoot != "" {
			pathAllowed = strictManagedChild(managedRoot, host)
		}
		if !ok || (!spec.Mutable && strings.TrimSpace(host) != spec.DefaultPath) || !pathAllowed {
			return nil, nil, coreapp.ErrInvalidConfiguration
		}
	}
	volumes := []coreapp.VolumeBinding{}
	for _, spec := range template.Volumes {
		host := spec.DefaultPath
		if managedRoot != "" {
			host = path.Join(managedRoot, spec.Name)
		}
		if requestedVolumes != nil && strings.TrimSpace(requestedVolumes[spec.Name]) != "" {
			host = requestedVolumes[spec.Name]
		}
		pathAllowed := coreapp.PathAllowed(host, spec.AllowedRoots)
		if managedRoot != "" {
			pathAllowed = strictManagedChild(managedRoot, host)
		}
		if !pathAllowed {
			return nil, nil, coreapp.ErrInvalidConfiguration
		}
		volumes = append(volumes, coreapp.VolumeBinding{Name: spec.Name, ContainerPath: spec.ContainerPath, HostPath: host, Persistent: spec.Persistent})
	}
	return ports, volumes, nil
}

func strictManagedChild(root, candidate string) bool {
	root = path.Clean(strings.TrimSpace(strings.ReplaceAll(root, "\\", "/")))
	candidate = strings.TrimSpace(strings.ReplaceAll(candidate, "\\", "/"))
	if !path.IsAbs(root) || !path.IsAbs(candidate) || root == "/" || strings.ContainsRune(candidate, '\x00') {
		return false
	}
	for _, segment := range strings.Split(candidate, "/") {
		if segment == ".." {
			return false
		}
	}
	candidate = path.Clean(candidate)
	return candidate != root && strings.HasPrefix(candidate, root+"/")
}

func findTemplatePort(template coreapp.AppTemplate, name string) (coreapp.PortSpec, bool) {
	for _, spec := range template.Ports {
		if spec.Name == name {
			return spec, true
		}
	}
	return coreapp.PortSpec{}, false
}

func findTemplateVolume(template coreapp.AppTemplate, name string) (coreapp.VolumeSpec, bool) {
	for _, spec := range template.Volumes {
		if spec.Name == name {
			return spec, true
		}
	}
	return coreapp.VolumeSpec{}, false
}
