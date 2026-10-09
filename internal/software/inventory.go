package software

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Installation is a server-observed inventory entry for a catalog item. The
// browser never supplies package names or commands for this read-only query.
type Installation struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Version       string `json:"version,omitempty"`
	Source        string `json:"source"`
	Available     bool   `json:"available"`
	Installed     bool   `json:"installed"`
	LatestVersion string `json:"latestVersion,omitempty"`
	ServiceStatus string `json:"serviceStatus,omitempty"`
}

// InventoryExecutor is intentionally separate from deployment execution so
// querying installed software cannot create a task or invoke a mutating path.
type InventoryExecutor interface {
	Inventory(context.Context, hosts.User, hosts.Host) ([]Installation, error)
}

func (s *Service) Installed(ctx context.Context, user hosts.User, hostID string) ([]Installation, error) {
	if s == nil || s.Hosts == nil || s.Executor == nil {
		return nil, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return nil, hosts.ErrDenied
	}
	if !host.Enabled {
		return nil, ErrUnavailable
	}
	executor, ok := s.Executor.(InventoryExecutor)
	if !ok {
		return nil, ErrUnavailable
	}
	return executor.Inventory(ctx, user, host)
}

// Verify checks the postcondition of a lifecycle task against server-observed
// inventory. A successful executor command alone is insufficient: package
// managers can return before a service is usable, and an uninstall can leave
// the requested binary behind. The operation is deliberately supplied by the
// service layer so transports cannot weaken the postcondition.
func (s *Service) Verify(ctx context.Context, user hosts.User, hostID, softwareID, version, operation string) (Installation, error) {
	if s == nil || s.Hosts == nil || s.Executor == nil {
		return Installation{}, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Installation{}, hosts.ErrDenied
	}
	if !host.Enabled {
		return Installation{}, ErrUnavailable
	}
	executor, ok := s.Executor.(InventoryExecutor)
	if !ok {
		return Installation{}, ErrUnavailable
	}
	items, err := executor.Inventory(ctx, user, host)
	if err != nil {
		return Installation{}, err
	}
	softwareID = strings.ToLower(strings.TrimSpace(softwareID))
	operation = strings.ToLower(strings.TrimSpace(operation))
	for _, item := range items {
		if strings.ToLower(strings.TrimSpace(item.ID)) != softwareID {
			continue
		}
		if operation == "uninstall" {
			if item.Installed {
				// Preserve a shared distro version after removing the pinned installation.
				if softwareID == "docker-compose" && version == ManagedComposeVersion && item.Version != "" && item.Version != version {
					return item, nil
				}
				return item, fmt.Errorf("%w: %s remains installed", ErrVerificationFailed, softwareID)
			}
			return item, nil
		}
		if !item.Installed {
			return item, fmt.Errorf("%w: %s is not installed", ErrVerificationFailed, softwareID)
		}
		if softwareID == brokerSoftwareID && item.ServiceStatus != "running" {
			return item, fmt.Errorf("%w: restricted broker or Docker daemon not ready", ErrVerificationFailed)
		}
		version = strings.TrimSpace(version)
		if version != "" && version != "system" && (item.Version == "" || !strings.HasPrefix(item.Version, version)) {
			return item, fmt.Errorf("%w: %s version %q does not match %q", ErrVerificationFailed, softwareID, item.Version, version)
		}
		return item, nil
	}
	if operation == "uninstall" {
		return Installation{ID: softwareID, Installed: false}, nil
	}
	return Installation{}, fmt.Errorf("%w: %s is missing from inventory", ErrVerificationFailed, softwareID)
}

func inventoryEntry(item Software, source string, available, installed bool, version string) Installation {
	latest := item.LatestVersion
	if latest == "" {
		for _, candidate := range item.Versions {
			if candidate != "" && candidate != "system" {
				latest = candidate
				break
			}
		}
	}
	status := "unknown"
	if installed {
		status = "installed"
	} else if available {
		status = "absent"
	}
	return Installation{ID: item.ID, Name: item.Name, Source: source, Available: available, Installed: installed, Version: strings.TrimSpace(version), LatestVersion: latest, ServiceStatus: status}
}

func parseInventoryOutput(output string) (bool, string, error) {
	fields := strings.SplitN(strings.TrimSpace(output), "\t", 2)
	if len(fields) == 0 {
		return false, "", errors.New("software inventory response is invalid")
	}
	switch fields[0] {
	case "installed":
		if len(fields) == 2 {
			return true, strings.TrimSpace(fields[1]), nil
		}
		return true, "", nil
	case "absent":
		return false, "", nil
	default:
		return false, "", errors.New("software inventory response is invalid")
	}
}
