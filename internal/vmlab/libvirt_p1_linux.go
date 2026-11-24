//go:build linux

package vmlab

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

func managedDomainName(instanceID string) (string, error) {
	id, err := uuid.Parse(instanceID)
	if err != nil || id.String() != instanceID {
		return "", ErrInvalidInput
	}
	return domainName(instanceID), nil
}

func (b *LibvirtBackend) runCommand(ctx context.Context, name string, args ...string) (string, error) {
	return b.Runner.Run(ctx, name, args...)
}

// ForceStop immediately powers off a hung or unresponsive guest via `virsh destroy`.
func (b *LibvirtBackend) ForceStop(ctx context.Context, instanceID string) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if _, err := b.runVirsh(ctx, "destroy", domain); err != nil {
		// If the domain is already shut off, inspect confirms the stopped state.
		if resp, inspectErr := b.inspectDomain(ctx, instanceID); inspectErr == nil && resp.State == "stopped" {
			return resp, nil
		}
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	return b.inspectDomain(ctx, instanceID)
}

// SetAutostart configures whether libvirt automatically starts this VM on host boot.
func (b *LibvirtBackend) SetAutostart(ctx context.Context, instanceID string, enabled bool) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	args := []string{"autostart", domain}
	if !enabled {
		args = []string{"autostart", "--disable", domain}
	}
	if _, err := b.runVirsh(ctx, args...); err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	return ExecutorResponse{State: "ok", Autostart: enabled}, nil
}

// ListSnapshots lists libvirt snapshots for the managed VM.
func (b *LibvirtBackend) ListSnapshots(ctx context.Context, instanceID string) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	out, err := b.runVirsh(ctx, "snapshot-list", domain, "--name")
	if err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	var list []SnapshotInfo
	for _, line := range strings.Split(out, "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		info := SnapshotInfo{Name: name}
		if detail, infoErr := b.runVirsh(ctx, "snapshot-info", domain, "--snapshotname", name); infoErr == nil {
			for _, kv := range strings.Split(detail, "\n") {
				k, v, ok := strings.Cut(kv, ":")
				if !ok {
					continue
				}
				switch strings.TrimSpace(strings.ToLower(k)) {
				case "state":
					info.State = strings.TrimSpace(v)
				case "creation time":
					info.CreatedAt = strings.TrimSpace(v)
				}
			}
		}
		list = append(list, info)
	}
	if list == nil {
		list = []SnapshotInfo{}
	}
	return ExecutorResponse{Snapshots: list}, nil
}

// CreateSnapshot creates a named libvirt snapshot.
func (b *LibvirtBackend) CreateSnapshot(ctx context.Context, instanceID, name, note string) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	args := []string{"snapshot-create-as", domain, "--name", name}
	if strings.TrimSpace(note) != "" {
		args = append(args, "--description", strings.TrimSpace(note))
	}
	if _, err := b.runVirsh(ctx, args...); err != nil {
		return ExecutorResponse{}, ErrConflict
	}
	return b.ListSnapshots(ctx, instanceID)
}

// RevertSnapshot restores a managed VM to a named snapshot.
func (b *LibvirtBackend) RevertSnapshot(ctx context.Context, instanceID, name string) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if _, err := b.runVirsh(ctx, "snapshot-revert", domain, "--snapshotname", name); err != nil {
		return ExecutorResponse{}, ErrConflict
	}
	return b.inspectDomain(ctx, instanceID)
}

// DeleteSnapshot deletes a named snapshot.
func (b *LibvirtBackend) DeleteSnapshot(ctx context.Context, instanceID, name string) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if _, err := b.runVirsh(ctx, "snapshot-delete", domain, "--snapshotname", name); err != nil {
		return ExecutorResponse{}, ErrConflict
	}
	return b.ListSnapshots(ctx, instanceID)
}

// DomainStats queries live per-VM CPU, memory, block, and network counters via `virsh domstats`.
func (b *LibvirtBackend) DomainStats(ctx context.Context, instanceID string) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	out, err := b.runVirsh(ctx, "domstats", domain, "--state", "--cpu-total", "--vcpu", "--balloon", "--block", "--interface")
	if err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	stats := &DomainStats{State: "unknown"}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		n, _ := strconv.ParseUint(v, 10, 64)
		switch {
		case k == "state.state":
			if v == "1" {
				stats.State = "running"
			} else if v == "5" {
				stats.State = "stopped"
			}
		case k == "cpu.time":
			stats.CPUTimeNs = n
		case k == "vcpu.current":
			stats.VCPUCount = uint32(n)
		case k == "balloon.current":
			stats.MemCurrentKiB = n
		case k == "balloon.usable", k == "balloon.available":
			if stats.MemAvailableKiB == 0 {
				stats.MemAvailableKiB = n
			}
		case k == "balloon.unused":
			stats.MemUnusedKiB = n
		case strings.HasPrefix(k, "block.") && strings.HasSuffix(k, ".rd.bytes"):
			stats.DiskReadBytes += n
		case strings.HasPrefix(k, "block.") && strings.HasSuffix(k, ".wr.bytes"):
			stats.DiskWriteBytes += n
		case strings.HasPrefix(k, "net.") && strings.HasSuffix(k, ".rx.bytes"):
			stats.NetRxBytes += n
		case strings.HasPrefix(k, "net.") && strings.HasSuffix(k, ".tx.bytes"):
			stats.NetTxBytes += n
		}
	}
	return ExecutorResponse{Stats: stats, State: stats.State}, nil
}
