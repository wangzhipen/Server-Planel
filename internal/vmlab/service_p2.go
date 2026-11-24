package vmlab

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// UserQuota limits how many server VMs and resources a non-admin user may allocate.
type UserQuota struct {
	MaxVMs     int `json:"maxVms"`
	MaxVCPU    int `json:"maxVcpu"`
	MaxMemGiB  int `json:"maxMemGiB"`
	MaxDiskGiB int `json:"maxDiskGiB"`
}

type p2Snapshot struct {
	Quota  UserQuota            `json:"quota"`
	TTLs   map[string]time.Time `json:"ttls"`
	Egress map[string]bool      `json:"egress"`
}

const p2StateKey = "state.v1"

type p2State struct {
	mu     sync.RWMutex
	loaded bool
	quota  UserQuota
	ttls   map[string]time.Time
	egress map[string]bool // true = isolated (blocked)
}

var defaultP2State = &p2State{
	ttls:   map[string]time.Time{},
	egress: map[string]bool{},
}

func (s *Service) loadP2State(ctx context.Context) {
	defaultP2State.mu.Lock()
	defer defaultP2State.mu.Unlock()
	if defaultP2State.loaded || s == nil || s.Repository == nil || s.Repository.DB == nil {
		return
	}
	raw, found, err := s.Repository.GetP2KV(ctx, p2StateKey)
	if err != nil {
		return
	}
	defaultP2State.loaded = true
	if !found || strings.TrimSpace(raw) == "" {
		return
	}
	var snap p2Snapshot
	if json.Unmarshal([]byte(raw), &snap) == nil {
		defaultP2State.quota = snap.Quota
		if snap.TTLs != nil {
			defaultP2State.ttls = snap.TTLs
		}
		if snap.Egress != nil {
			defaultP2State.egress = snap.Egress
		}
	}
}

func (s *Service) saveP2StateLocked(ctx context.Context) {
	if s == nil || s.Repository == nil || s.Repository.DB == nil {
		return
	}
	data, err := json.Marshal(p2Snapshot{
		Quota:  defaultP2State.quota,
		TTLs:   defaultP2State.ttls,
		Egress: defaultP2State.egress,
	})
	if err == nil {
		_ = s.Repository.SetP2KV(ctx, p2StateKey, string(data))
	}
}

func (s *Service) GetUserQuota() UserQuota {
	s.loadP2State(context.Background())
	defaultP2State.mu.RLock()
	defer defaultP2State.mu.RUnlock()
	return defaultP2State.quota
}

func (s *Service) SetUserQuota(actor hosts.User, q UserQuota) (UserQuota, error) {
	if actor.Role != "admin" {
		return UserQuota{}, hosts.ErrDenied
	}
	if q.MaxVMs < 0 || q.MaxVCPU < 0 || q.MaxMemGiB < 0 || q.MaxDiskGiB < 0 {
		return UserQuota{}, ErrInvalidInput
	}
	s.loadP2State(context.Background())
	defaultP2State.mu.Lock()
	defaultP2State.quota = q
	s.saveP2StateLocked(context.Background())
	defaultP2State.mu.Unlock()
	return q, nil
}

// checkUserQuota enforces admin-configured per-user resource limits before creating a VM.
func (s *Service) checkUserQuota(ctx context.Context, actor hosts.User, req CreateRequest) error {
	if actor.Role == "admin" || s == nil || s.Repository == nil {
		return nil
	}
	q := s.GetUserQuota()
	if q.MaxVMs == 0 && q.MaxVCPU == 0 && q.MaxMemGiB == 0 && q.MaxDiskGiB == 0 {
		return nil
	}
	existing, err := s.Repository.ListInstances(ctx, actor.ID)
	if err != nil {
		return nil
	}
	var count, usedVCPU int
	var usedMem, usedDisk uint64
	for _, inst := range existing {
		if inst.State == StateDeleted || inst.State == StateFailed || inst.State == StateRetained {
			continue
		}
		count++
		usedVCPU += int(inst.VCPU)
		usedMem += inst.MemoryBytes
		usedDisk += inst.DiskBytes
	}
	reqDisk := req.SystemDiskBytes
	for _, d := range req.DataDisks {
		reqDisk += d.SizeBytes
	}
	if q.MaxVMs > 0 && count+1 > q.MaxVMs {
		return fmt.Errorf("%w: user VM quota exceeded (max %d VMs)", ErrNoCapacity, q.MaxVMs)
	}
	if q.MaxVCPU > 0 && usedVCPU+int(req.VCPU) > q.MaxVCPU {
		return fmt.Errorf("%w: user vCPU quota exceeded (max %d vCPU)", ErrNoCapacity, q.MaxVCPU)
	}
	if q.MaxMemGiB > 0 && usedMem+req.MemoryBytes > uint64(q.MaxMemGiB)*GiB {
		return fmt.Errorf("%w: user memory quota exceeded (max %d GiB)", ErrNoCapacity, q.MaxMemGiB)
	}
	if q.MaxDiskGiB > 0 && usedDisk+reqDisk > uint64(q.MaxDiskGiB)*GiB {
		return fmt.Errorf("%w: user disk quota exceeded (max %d GiB)", ErrNoCapacity, q.MaxDiskGiB)
	}
	return nil
}

func (s *Service) GetTTL(ctx context.Context, actor hosts.User, instanceID string) (*time.Time, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	s.loadP2State(ctx)
	defaultP2State.mu.RLock()
	exp, ok := defaultP2State.ttls[instance.ID]
	defaultP2State.mu.RUnlock()
	if !ok || exp.IsZero() {
		return nil, nil
	}
	return &exp, nil
}

func (s *Service) SetTTL(ctx context.Context, actor hosts.User, instanceID string, hours int) (*time.Time, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	if hours < 0 || hours > 24*30 {
		return nil, ErrInvalidInput
	}
	s.loadP2State(ctx)
	defaultP2State.mu.Lock()
	if hours == 0 {
		delete(defaultP2State.ttls, instance.ID)
		s.saveP2StateLocked(ctx)
		defaultP2State.mu.Unlock()
		return nil, nil
	}
	exp := time.Now().UTC().Add(time.Duration(hours) * time.Hour)
	defaultP2State.ttls[instance.ID] = exp
	s.saveP2StateLocked(ctx)
	defaultP2State.mu.Unlock()
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.ttl", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM TTL set"})
	return &exp, nil
}

// StartTTLSweeper runs a background loop every minute to stop expired lab VMs.
func (s *Service) StartTTLSweeper(ctx context.Context) {
	if s == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.SweepExpiredTTLs(ctx)
			}
		}
	}()
}

// SweepExpiredTTLs stops any lab VM whose TTL has elapsed.
func (s *Service) SweepExpiredTTLs(ctx context.Context) int {
	if s == nil || s.Executor == nil {
		return 0
	}
	s.loadP2State(ctx)
	now := time.Now().UTC()
	var expired []string
	defaultP2State.mu.Lock()
	for id, exp := range defaultP2State.ttls {
		if !exp.IsZero() && now.After(exp) {
			expired = append(expired, id)
			delete(defaultP2State.ttls, id)
		}
	}
	if len(expired) > 0 {
		s.saveP2StateLocked(ctx)
	}
	defaultP2State.mu.Unlock()
	stopped := 0
	for _, id := range expired {
		if _, err := s.ForceStop(ctx, hosts.User{ID: "vmlab-ttl", Role: "admin"}, id); err == nil {
			stopped++
		}
	}
	return stopped
}

// Resize updates vCPU, memory, and/or grows system disk for a stopped VM and
// atomically synchronizes vmlab_instances and vmlab_capacity in the database.
func (s *Service) Resize(ctx context.Context, actor hosts.User, instanceID string, spec ResizeSpec) (Instance, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if instance.State != StateStopped {
		return Instance{}, ErrConflict
	}
	if spec.SystemDiskBytes > 0 && spec.SystemDiskBytes < instance.DiskBytes {
		return Instance{}, ErrInvalidInput
	}
	if _, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorResize, InstanceID: instance.ID, Resize: &spec}); err != nil {
		return Instance{}, err
	}
	updated := instance
	if s.Repository != nil && s.Repository.DB != nil {
		if res, dbErr := s.Repository.UpdateInstanceSize(ctx, instance.ID, spec.VCPU, spec.MemoryBytes, spec.SystemDiskBytes, time.Now().UTC()); dbErr == nil {
			updated = res
		}
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.resize", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM resources resized"})
	return updated, nil
}

func (s *Service) ListBackups(ctx context.Context, actor hosts.User, instanceID string) ([]BackupInfo, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorBackupList, InstanceID: instance.ID})
	if err != nil {
		return nil, err
	}
	if resp.Backups == nil {
		return []BackupInfo{}, nil
	}
	return resp.Backups, nil
}

func (s *Service) CreateBackup(ctx context.Context, actor hosts.User, instanceID, name string) ([]BackupInfo, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if !validSnapshotName(name) {
		return nil, ErrInvalidInput
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorBackupCreate, InstanceID: instance.ID, BackupName: name})
	if err != nil {
		return nil, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.backup.create", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM backup created: " + name})
	if resp.Backups == nil {
		return []BackupInfo{}, nil
	}
	return resp.Backups, nil
}

func (s *Service) DeleteBackup(ctx context.Context, actor hosts.User, instanceID, name string) ([]BackupInfo, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return nil, err
	}
	if !validSnapshotName(name) {
		return nil, ErrInvalidInput
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorBackupDelete, InstanceID: instance.ID, BackupName: name})
	if err != nil {
		return nil, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.backup.delete", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM backup deleted: " + name})
	if resp.Backups == nil {
		return []BackupInfo{}, nil
	}
	return resp.Backups, nil
}

func (s *Service) ChangeMedia(ctx context.Context, actor hosts.User, instanceID string, spec MediaSpec) (string, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return "", err
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorMedia, InstanceID: instance.ID, Media: &spec})
	if err != nil {
		return "", err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.media.change", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM CD-ROM media updated: " + spec.Action})
	return resp.State, nil
}

func (s *Service) SetInstanceEgress(ctx context.Context, actor hosts.User, instanceID string, isolate bool) (bool, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return false, err
	}
	network, err := s.Repository.GetNetwork(ctx, instance.NetworkID)
	if err != nil {
		return false, err
	}
	spec := EgressSpec{Mode: EgressOpen}
	if isolate {
		spec.Mode = EgressNone
	}
	netSpec := NetworkSpec{ID: network.ID, CIDR: network.CIDR, Gateway: network.Gateway, PoolStart: network.PoolStart, PoolEnd: network.PoolEnd}
	if _, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorSetEgress, InstanceID: instance.ID, Network: &netSpec, Egress: &spec}); err != nil {
		return false, err
	}
	s.loadP2State(ctx)
	defaultP2State.mu.Lock()
	defaultP2State.egress[instance.ID] = isolate
	s.saveP2StateLocked(ctx)
	defaultP2State.mu.Unlock()
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.egress.update", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM egress policy updated"})
	return isolate, nil
}

func (s *Service) VNCDisplay(ctx context.Context, actor hosts.User, instanceID string) (string, bool, error) {
	instance, err := s.authorizeInstance(ctx, actor, instanceID)
	if err != nil {
		return "", false, err
	}
	resp, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorVNCDisplay, InstanceID: instance.ID})
	if err != nil {
		return "", false, err
	}
	s.loadP2State(ctx)
	defaultP2State.mu.RLock()
	isolated := defaultP2State.egress[instance.ID]
	defaultP2State.mu.RUnlock()
	return resp.VNCDisplay, isolated, nil
}
