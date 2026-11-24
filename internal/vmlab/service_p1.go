package vmlab

import (
	"context"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func (s *Service) authorizeInstance(ctx context.Context, actor hosts.User, instanceID string) (Instance, error) {
	if s == nil || s.Repository == nil || s.Executor == nil || s.initErr != nil {
		return Instance{}, ErrUnavailable
	}
	instance, err := s.Repository.GetInstance(ctx, strings.TrimSpace(instanceID))
	if err != nil {
		return Instance{}, err
	}
	if actor.Role != "admin" && instance.UserID != actor.ID {
		return Instance{}, hosts.ErrDenied
	}
	return instance, nil
}

// ForceStop immediately powers off a hung VM via `virsh destroy` and records it as stopped.
func (s *Service) ForceStop(ctx context.Context, actor hosts.User, instanceID string) (Instance, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if _, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorForceStop, InstanceID: instance.ID}); err != nil {
		audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.force_stop", Target: instance.ID, HostID: instance.HostID, Outcome: "failed", Message: "VM force power-off failed"})
		return Instance{}, err
	}
	_ = s.Repository.SetInstanceState(ctx, instance.ID, StateStopped, "已通过强制断电关机", time.Now().UTC())
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.force_stop", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM was force powered off"})
	updated, err := s.Repository.GetInstance(ctx, instance.ID)
	if err != nil {
		instance.State = StateStopped
		return instance, nil
	}
	return updated, nil
}

// SetAutostart enables or disables libvirt autostart on host boot for an instance.
func (s *Service) SetAutostart(ctx context.Context, actor hosts.User, instanceID string, enabled bool) error {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return err
	}
	if _, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorAutostart, InstanceID: instance.ID, Autostart: &enabled}); err != nil {
		return err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.autostart", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM autostart updated"})
	return nil
}

// DomainStats returns live per-VM CPU/memory/disk/network metrics from libvirt.
func (s *Service) DomainStats(ctx context.Context, actor hosts.User, instanceID string) (DomainStats, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return DomainStats{}, err
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorDomainStats, InstanceID: instance.ID})
	if err != nil {
		return DomainStats{}, err
	}
	if resp.Stats == nil {
		return DomainStats{State: string(instance.State)}, nil
	}
	return *resp.Stats, nil
}

func (s *Service) ListSnapshots(ctx context.Context, actor hosts.User, instanceID string) ([]SnapshotInfo, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorSnapshotList, InstanceID: instance.ID})
	if err != nil {
		return nil, err
	}
	if resp.Snapshots == nil {
		return []SnapshotInfo{}, nil
	}
	return resp.Snapshots, nil
}

func (s *Service) CreateSnapshot(ctx context.Context, actor hosts.User, instanceID, name, note string) ([]SnapshotInfo, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if !validSnapshotName(name) {
		return nil, ErrInvalidInput
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorSnapshotCreate, InstanceID: instance.ID, SnapshotName: name, SnapshotNote: strings.TrimSpace(note)})
	if err != nil {
		return nil, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.snapshot.create", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM snapshot created: " + name})
	if resp.Snapshots == nil {
		return []SnapshotInfo{}, nil
	}
	return resp.Snapshots, nil
}

func (s *Service) RevertSnapshot(ctx context.Context, actor hosts.User, instanceID, name string) (Instance, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if !validSnapshotName(name) {
		return Instance{}, ErrInvalidInput
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorSnapshotRevert, InstanceID: instance.ID, SnapshotName: name})
	if err != nil {
		return Instance{}, err
	}
	if resp.State == "running" {
		_ = s.Repository.SetInstanceState(ctx, instance.ID, StateRunning, "已恢复至快照 "+name, time.Now().UTC())
	} else if resp.State == "stopped" {
		_ = s.Repository.SetInstanceState(ctx, instance.ID, StateStopped, "已恢复至快照 "+name, time.Now().UTC())
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.snapshot.revert", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM reverted to snapshot: " + name})
	updated, err := s.Repository.GetInstance(ctx, instance.ID)
	if err != nil {
		return instance, nil
	}
	return updated, nil
}

func (s *Service) DeleteSnapshot(ctx context.Context, actor hosts.User, instanceID, name string) ([]SnapshotInfo, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	if !validSnapshotName(name) {
		return nil, ErrInvalidInput
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorSnapshotDelete, InstanceID: instance.ID, SnapshotName: name})
	if err != nil {
		return nil, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.snapshot.delete", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM snapshot deleted: " + name})
	if resp.Snapshots == nil {
		return []SnapshotInfo{}, nil
	}
	return resp.Snapshots, nil
}
