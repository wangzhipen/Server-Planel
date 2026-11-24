//go:build linux

package vmlab

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Resize adjusts vCPU, memory, and/or grows the system qcow2 disk of a stopped VM.
func (b *LibvirtBackend) Resize(ctx context.Context, instanceID string, spec ResizeSpec) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if resp, inspectErr := b.inspectDomain(ctx, instanceID); inspectErr == nil && resp.State == "running" {
		return ExecutorResponse{}, ErrConflict
	}
	if spec.VCPU > 0 {
		v := strconv.FormatUint(uint64(spec.VCPU), 10)
		if _, err := b.runVirsh(ctx, "setvcpus", domain, v, "--maximum", "--config"); err != nil {
			return ExecutorResponse{}, ErrConflict
		}
		if _, err := b.runVirsh(ctx, "setvcpus", domain, v, "--config"); err != nil {
			return ExecutorResponse{}, ErrConflict
		}
	}
	if spec.MemoryBytes > 0 {
		kib := strconv.FormatUint(spec.MemoryBytes/1024, 10)
		if _, err := b.runVirsh(ctx, "setmaxmem", domain, kib, "--config"); err != nil {
			return ExecutorResponse{}, ErrConflict
		}
		if _, err := b.runVirsh(ctx, "setmem", domain, kib, "--config"); err != nil {
			return ExecutorResponse{}, ErrConflict
		}
	}
	if spec.SystemDiskBytes > 0 {
		diskPath := filepath.Join(b.DataRoot, "instances", instanceID, "system.qcow2")
		if _, err := os.Lstat(diskPath); err != nil {
			return ExecutorResponse{}, ErrConflict
		}
		if _, err := b.runCommand(ctx, qemuImgPath, "resize", diskPath, strconv.FormatUint(spec.SystemDiskBytes, 10)); err != nil {
			return ExecutorResponse{}, ErrConflict
		}
	}
	return b.inspectDomain(ctx, instanceID)
}

func (b *LibvirtBackend) backupDir(instanceID string) string {
	return filepath.Join(b.DataRoot, "backups", instanceID)
}

// ListBackups lists compressed qcow2 backups under vm-data/backups/<instanceId>/.
func (b *LibvirtBackend) ListBackups(ctx context.Context, instanceID string) (ExecutorResponse, error) {
	if _, err := managedDomainName(instanceID); err != nil {
		return ExecutorResponse{}, err
	}
	entries, err := os.ReadDir(b.backupDir(instanceID))
	if err != nil {
		if os.IsNotExist(err) {
			return ExecutorResponse{Backups: []BackupInfo{}}, nil
		}
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	list := []BackupInfo{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".qcow2") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		list = append(list, BackupInfo{
			Name:      strings.TrimSuffix(entry.Name(), ".qcow2"),
			SizeBytes: info.Size(),
			CreatedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt > list[j].CreatedAt })
	return ExecutorResponse{Backups: list}, nil
}

// CreateBackup exports a compressed standalone qcow2 backup of the VM's system disk.
func (b *LibvirtBackend) CreateBackup(ctx context.Context, instanceID, name string) (ExecutorResponse, error) {
	if _, err := managedDomainName(instanceID); err != nil {
		return ExecutorResponse{}, err
	}
	src := filepath.Join(b.DataRoot, "instances", instanceID, "system.qcow2")
	if _, err := os.Lstat(src); err != nil {
		return ExecutorResponse{}, ErrConflict
	}
	dir := b.backupDir(instanceID)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	dst := filepath.Join(dir, name+".qcow2")
	tmp := dst + ".part"
	_ = os.Remove(tmp)
	if _, err := b.runCommand(ctx, qemuImgPath, "convert", "-O", "qcow2", "-c", src, tmp); err != nil {
		_ = os.Remove(tmp)
		return ExecutorResponse{}, ErrConflict
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	return b.ListBackups(ctx, instanceID)
}

// DeleteBackup deletes a named backup archive.
func (b *LibvirtBackend) DeleteBackup(ctx context.Context, instanceID, name string) (ExecutorResponse, error) {
	if _, err := managedDomainName(instanceID); err != nil {
		return ExecutorResponse{}, err
	}
	dst := filepath.Join(b.backupDir(instanceID), name+".qcow2")
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	return b.ListBackups(ctx, instanceID)
}

// ChangeMedia ejects or inserts a managed ISO on the VM's CD-ROM (sda).
func (b *LibvirtBackend) ChangeMedia(ctx context.Context, instanceID string, spec MediaSpec) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if spec.Action == "eject" {
		if _, err := b.runVirsh(ctx, "change-media", domain, "sda", "--eject"); err != nil {
			return ExecutorResponse{}, ErrConflict
		}
		return ExecutorResponse{State: "ejected"}, nil
	}
	isoPath := filepath.Join(b.DataRoot, "isos", spec.ISOName)
	info, err := os.Lstat(isoPath)
	if err != nil || !info.Mode().IsRegular() {
		return ExecutorResponse{}, fmt.Errorf("%w: ISO not found in vm-data/isos", ErrNotFound)
	}
	if _, err := b.runVirsh(ctx, "change-media", domain, "sda", isoPath, "--insert"); err != nil {
		return ExecutorResponse{}, ErrConflict
	}
	return ExecutorResponse{State: "inserted"}, nil
}

// VNCDisplay returns the loopback VNC display endpoint (e.g. 127.0.0.1:0 -> 5900).
func (b *LibvirtBackend) VNCDisplay(ctx context.Context, instanceID string) (ExecutorResponse, error) {
	domain, err := managedDomainName(instanceID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	out, err := b.runVirsh(ctx, "vncdisplay", domain)
	if err != nil {
		return ExecutorResponse{VNCDisplay: ""}, nil
	}
	return ExecutorResponse{VNCDisplay: strings.TrimSpace(out)}, nil
}
