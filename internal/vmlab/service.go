package vmlab

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

var ErrTaskUnavailable = errors.New("virtual machine task center is unavailable")

type Service struct {
	Repository  *PostgresRepository
	Images      *ImageStore
	Executor    Executor
	Tasks       *taskcenter.Service
	Audit       audit.Recorder
	Credentials interface {
		Resolve(string) (credentials.Secret, error)
		ResolveForUser(string, string, string) (credentials.Secret, error)
		EncryptSecret(string) (string, error)
		DecryptSecret(string) (string, error)
	}
	HostManager interface {
		Create(context.Context, hosts.Host) (hosts.Host, error)
	}
	HostGrants interface {
		GrantHost(context.Context, string, string) error
	}
	GuestVerifier interface {
		VerifyGuest(context.Context, string, int, string, string) error
	}
	Now     func() time.Time
	initErr error
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) Initialize(ctx context.Context) error {
	if s == nil || s.Repository == nil || s.Images == nil {
		return ErrUnavailable
	}
	writer, ok := any(s.Repository).(ImageCatalogWriter)
	if !ok {
		return ErrUnavailable
	}
	for _, image := range OfficialImages() {
		if err := writer.StoreImageState(ctx, image, "catalogue", 0, nil, "", time.Time{}); err != nil {
			s.initErr = err
			return err
		}
	}
	if _, err := s.Repository.CreateNetwork(ctx, DefaultNetwork()); err != nil {
		s.initErr = err
		return err
	}
	s.initErr = nil
	return nil
}

func (s *Service) ListImages() []Image {
	if s == nil || s.Images == nil {
		return nil
	}
	return s.Images.List()
}

func (s *Service) Capacity(ctx context.Context) (HostCapacity, time.Time, error) {
	if s == nil || s.Repository == nil {
		return HostCapacity{}, time.Time{}, ErrUnavailable
	}
	return s.Repository.GetCapacity(ctx)
}

func (s *Service) RefreshCapacity(ctx context.Context) (HostCapacity, time.Time, ExecutorHostFacts, error) {
	if s == nil || s.Repository == nil || s.Executor == nil {
		return HostCapacity{}, time.Time{}, ExecutorHostFacts{}, ErrUnavailable
	}
	probe, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorProbe})
	if err != nil || !probe.Success || probe.Facts == nil {
		return HostCapacity{}, time.Time{}, ExecutorHostFacts{}, ErrExecutorUnavailable
	}
	facts := *probe.Facts
	if facts.CPUCount == 0 || facts.MemoryTotalBytes == 0 || facts.DiskTotalBytes == 0 || facts.DataFree > facts.DiskTotalBytes {
		return HostCapacity{}, time.Time{}, facts, ErrUnavailable
	}
	previous, _, previousErr := s.Repository.GetCapacity(ctx)
	if previousErr != nil && !errors.Is(previousErr, ErrUnavailable) {
		return HostCapacity{}, time.Time{}, facts, previousErr
	}
	capacity := HostCapacity{CPUTotal: facts.CPUCount, MemoryTotalBytes: facts.MemoryTotalBytes, DiskTotalBytes: facts.DiskTotalBytes}
	capacity.CPUCommitted = previous.CPUCommitted
	capacity.MemoryCommittedBytes = previous.MemoryCommittedBytes
	capacity.DiskCommittedBytes = previous.DiskCommittedBytes
	capacity.CPUHostReserve = max(1, (facts.CPUCount+1)/2)
	if capacity.CPUHostReserve > facts.CPUCount {
		capacity.CPUHostReserve = facts.CPUCount
	}
	memoryBudget := uint64(0)
	if facts.MemoryAvailable > GiB {
		memoryBudget = facts.MemoryAvailable - GiB
	}
	if half := facts.MemoryTotalBytes / 2; memoryBudget > half {
		memoryBudget = half
	}
	if memoryBudget+capacity.MemoryCommittedBytes > facts.MemoryTotalBytes {
		memoryBudget = facts.MemoryTotalBytes - min(capacity.MemoryCommittedBytes, facts.MemoryTotalBytes)
	} else {
		memoryBudget += capacity.MemoryCommittedBytes
	}
	capacity.MemoryHostReserveBytes = facts.MemoryTotalBytes - memoryBudget
	diskBudget := uint64(0)
	if facts.DataFree > 2*GiB {
		diskBudget = facts.DataFree - 2*GiB
	}
	if diskBudget+capacity.DiskCommittedBytes > facts.DiskTotalBytes {
		diskBudget = facts.DiskTotalBytes
	} else {
		diskBudget += capacity.DiskCommittedBytes
	}
	capacity.DiskHostReserveBytes = facts.DiskTotalBytes - diskBudget
	measured := s.now()
	if err := s.Repository.ObserveCapacity(ctx, capacity, measured); err != nil {
		return HostCapacity{}, time.Time{}, facts, err
	}
	capacity, measured, err = s.Repository.GetCapacity(ctx)
	return capacity, measured, facts, err
}

func (s *Service) ListInstances(ctx context.Context, actor hosts.User) ([]Instance, error) {
	if s == nil || s.Repository == nil || strings.TrimSpace(actor.ID) == "" {
		return nil, ErrUnavailable
	}
	filterUser := actor.ID
	if actor.Role == "admin" {
		filterUser = ""
	}
	items, err := s.Repository.ListInstances(ctx, filterUser)
	if err != nil {
		return nil, err
	}
	for index := range items {
		if items[index].State != StateOrphaned {
			continue
		}
		_, _, activeErr := s.Repository.ActivePowerOperation(ctx, items[index].ID)
		if activeErr != nil {
			_, _, activeErr = s.Repository.ActiveDeleteOperation(ctx, items[index].ID)
		}
		if activeErr == nil {
			items[index].ReconcileAvailable = true
			continue
		}
		if s.Tasks != nil {
			task, taskErr := s.Tasks.Get(ctx, actor.ID, actor.Role, items[index].TaskID)
			items[index].ReconcileAvailable = taskErr == nil && task.Source == taskcenter.SourceVMLab && task.SourceID == "create:"+items[index].ID && (task.Status == taskcenter.Failed || task.Status == taskcenter.Interrupted || task.Status == taskcenter.Cancelled)
		}
	}
	s.withLabels(ctx, items)
	return items, nil
}

func (s *Service) ListNetworks(ctx context.Context) ([]Network, error) {
	if s == nil || s.Repository == nil {
		return nil, ErrUnavailable
	}
	return s.Repository.ListNetworks(ctx)
}

// RootsForHost supplies the bounded Direct SFTP root for a Host registered by
// this service. Only the guest owner's home directory is exposed, and only
// while the persisted Host/VM binding is intact and the guest is ready. A
// recognized VM Host with stale or missing state is denied instead of falling
// through to a global wildcard file-root policy.
func (s *Service) RootsForHost(hostID string) ([]string, bool) {
	const prefix = "host-vm-"
	if !strings.HasPrefix(hostID, prefix) {
		return nil, false
	}
	rawID := strings.TrimPrefix(hostID, prefix)
	parsed, err := uuid.Parse(rawID)
	if err != nil || parsed.String() != rawID || s == nil || s.Repository == nil {
		return nil, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	instance, err := s.Repository.GetInstance(ctx, rawID)
	if err != nil || instance.HostID != hostID || instance.State != StateReady || !validUsername(instance.Username) {
		return nil, true
	}
	return []string{"/home/" + instance.Username}, true
}

// AuthorizeConsole checks VM ownership independently of the Host workspace
// record so removing that record cannot bypass or strand instance ownership.
func (s *Service) AuthorizeConsole(ctx context.Context, actor hosts.User, instanceID string) (Instance, error) {
	if s == nil || s.Repository == nil || strings.TrimSpace(actor.ID) == "" {
		return Instance{}, ErrUnavailable
	}
	parsed, err := uuid.Parse(instanceID)
	if err != nil || parsed.String() != instanceID {
		return Instance{}, ErrNotFound
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if actor.Role != "admin" && actor.ID != instance.UserID {
		return Instance{}, hosts.ErrDenied
	}
	if instance.State != StateReady && instance.State != StateRunning && instance.State != StateOrphaned {
		return Instance{}, ErrConflict
	}
	return instance, nil
}

// OpenConsole returns the authorized instance's serial stream. The executor
// resolves the PTY from libvirt state; callers cannot choose a host path.
func (s *Service) OpenConsole(ctx context.Context, actor hosts.User, instanceID string) (io.ReadWriteCloser, Instance, error) {
	instance, err := s.AuthorizeConsole(ctx, actor, instanceID)
	if err != nil {
		return nil, Instance{}, err
	}
	executor, ok := s.Executor.(ConsoleExecutor)
	if !ok {
		return nil, Instance{}, ErrExecutorUnavailable
	}
	stream, err := executor.OpenConsole(ctx, instanceID)
	if err != nil {
		audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.console.open", Target: instance.ID, HostID: instance.HostID, Outcome: "failed", Message: "serial console could not be opened"})
		return nil, Instance{}, err
	}
	return stream, instance, nil
}

// CreateNetwork stores a bounded private-network definition. The actual
// libvirt network is reconciled only by a VM task, where the executor checks
// host routes and interface overlaps before creating it.
func (s *Service) CreateNetwork(ctx context.Context, actor hosts.User, spec NetworkSpec) (Network, error) {
	if actor.Role != "admin" {
		return Network{}, hosts.ErrDenied
	}
	if s == nil || s.Repository == nil || spec.Validate() != nil {
		return Network{}, ErrInvalidInput
	}
	network, err := s.Repository.CreateNetwork(ctx, spec)
	outcome := "success"
	message := "managed private VM network was created or reconciled"
	if err != nil {
		outcome = "failed"
		message = "managed private VM network could not be created"
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.network.create", Target: spec.ID, Outcome: outcome, Message: message})
	return network, err
}

func (s *Service) StartCreate(ctx context.Context, actor hosts.User, request CreateRequest) (taskcenter.Task, Instance, error) {
	if s == nil || s.Repository == nil || s.Tasks == nil || s.Executor == nil || s.Images == nil || s.initErr != nil || strings.TrimSpace(actor.ID) == "" {
		return taskcenter.Task{}, Instance{}, ErrUnavailable
	}
	if actor.Role != "admin" && actor.Role != "member" {
		return taskcenter.Task{}, Instance{}, hosts.ErrDenied
	}
	request.UserID = actor.ID
	if err := request.Validate(); err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	if err := s.checkUserQuota(ctx, actor, request); err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	image, found := s.Images.approved[request.ImageID]
	if !found || image.Validate() != nil {
		return taskcenter.Task{}, Instance{}, ErrNotFound
	}
	imported := false
	for _, item := range s.Images.List() {
		if item.ID == image.ID && item.Imported {
			imported = true
			break
		}
	}
	if !imported && !s.Images.IsImportedSync(ctx, image.ID) {
		return taskcenter.Task{}, Instance{}, ErrImageNotImported
	}
	network, err := s.Repository.GetNetwork(ctx, request.NetworkID)
	if err != nil || (NetworkSpec{ID: network.ID, CIDR: network.CIDR, Gateway: network.Gateway, PoolStart: network.PoolStart, PoolEnd: network.PoolEnd}).Validate() != nil || network.State == "disabled" {
		return taskcenter.Task{}, Instance{}, ErrNotFound
	}
	if s.Credentials == nil || s.HostManager == nil || s.HostGrants == nil || s.GuestVerifier == nil {
		return taskcenter.Task{}, Instance{}, ErrUnavailable
	}
	secret, err := s.Credentials.ResolveForUser(request.CredentialID, actor.ID, actor.Role)
	if err != nil || secret.PrivateKey == "" || secret.Username != request.Username {
		return taskcenter.Task{}, Instance{}, ErrCredentialNotUsable
	}
	clientSigner, err := ssh.ParsePrivateKey([]byte(secret.PrivateKey))
	if err != nil {
		return taskcenter.Task{}, Instance{}, ErrCredentialNotUsable
	}
	userAuthorizedKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(clientSigner.PublicKey())))
	if _, _, _, err := s.RefreshCapacity(ctx); err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	capacity, measuredAt, err := s.Repository.GetCapacity(ctx)
	if err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	if s.now().Sub(measuredAt) > 2*time.Minute {
		return taskcenter.Task{}, Instance{}, ErrCapacityStale
	}
	if err := capacity.CanReserve(request); err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	instanceID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("server-panel:vmlab:instance:"+actor.ID+":"+request.IdempotencyKey)).String()
	taskID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("server-panel:vmlab:task:"+actor.ID+":"+request.IdempotencyKey)).String()
	now := s.now()
	task, err := s.Tasks.Create(ctx, taskcenter.Task{ID: taskID, UserID: actor.ID, Source: taskcenter.SourceVMLab, SourceID: "create:" + instanceID, Name: "创建虚拟机 " + request.Name, Message: "等待分配资源"})
	if err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	resources, err := request.Resources()
	if err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	instance := Instance{ID: instanceID, UserID: actor.ID, TaskID: task.ID, Name: request.Name, ImageID: request.ImageID,
		VCPU: request.VCPU, MemoryBytes: resources.MemoryBytes, DiskBytes: resources.DiskBytes, NetworkID: request.NetworkID,
		CredentialID: request.CredentialID, Username: request.Username, State: StateReserved, CreatedAt: now, UpdatedAt: now}
	reserved, replayed, err := s.Repository.ReserveInstance(ctx, instance, request)
	if err != nil {
		_, _ = s.Tasks.Transition(context.Background(), actor.ID, actor.Role, task.ID, taskcenter.Failed, safeCreateError(err))
		return taskcenter.Task{}, Instance{}, err
	}
	if replayed {
		current, getErr := s.Tasks.Get(ctx, actor.ID, actor.Role, reserved.TaskID)
		if getErr == nil {
			if current.Status != taskcenter.Queued || reserved.State != StateReserved {
				return current, reserved, nil
			}
			task = current
		}
	}
	hostPublicKey, encryptedHostPrivateKey, err := s.Repository.GetInstanceHostKeyMaterial(ctx, reserved.ID)
	if err != nil {
		return taskcenter.Task{}, reserved, err
	}
	var hostPrivateKey string
	if encryptedHostPrivateKey == "" {
		if reserved.State != StateReserved {
			_ = s.Repository.SetInstanceState(context.Background(), reserved.ID, StateOrphaned, "实例已有副作用但受管 SSH 主机密钥缺失", s.now())
			return taskcenter.Task{}, reserved, ErrConflict
		}
		hostPrivateKey, hostPublicKey, err = newSSHHostKey()
		if err != nil {
			return taskcenter.Task{}, reserved, err
		}
		encryptedHostPrivateKey, err = s.Credentials.EncryptSecret(hostPrivateKey)
		if err != nil {
			return taskcenter.Task{}, reserved, ErrUnavailable
		}
		if err := s.Repository.SetInstanceHostKeyMaterial(ctx, reserved.ID, hostPublicKey, encryptedHostPrivateKey, s.now()); err != nil {
			return taskcenter.Task{}, reserved, err
		}
	} else {
		hostPrivateKey, err = s.Credentials.DecryptSecret(encryptedHostPrivateKey)
		if err != nil {
			return taskcenter.Task{}, reserved, ErrUnavailable
		}
		signer, parseErr := ssh.ParsePrivateKey([]byte(hostPrivateKey))
		if parseErr != nil {
			return taskcenter.Task{}, reserved, ErrUnavailable
		}
		calculated := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
		if calculated == "" || calculated != hostPublicKey {
			return taskcenter.Task{}, reserved, ErrConflict
		}
	}
	provision := ProvisionSpec{InstanceID: reserved.ID, Name: request.Name, ImageID: request.ImageID, VCPU: request.VCPU,
		MemoryBytes: request.MemoryBytes, SystemDiskSize: request.SystemDiskBytes, DataDisks: append([]DataDisk(nil), request.DataDisks...),
		Network: network.NetworkSpec, IPv4: reserved.IPv4, Username: request.Username, AuthorizedKey: userAuthorizedKey, SSHHostPrivateKey: hostPrivateKey}
	if err := s.Tasks.Run(ctx, task, func(workerCtx context.Context) error {
		return s.runCreate(workerCtx, actor, task, reserved, provision, secret.PrivateKey, hostPublicKey)
	}); err != nil && !errors.Is(err, taskcenter.ErrAlreadyRunning) {
		return taskcenter.Task{}, reserved, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.create", Target: reserved.ID, Outcome: "success", Message: "virtual machine creation task accepted"})
	return task, reserved, nil
}

// StartPowerOperation admits a durable, idempotent power task for an instance
// owned by the caller (or any instance for an administrator). No libvirt
// mutation is issued until the DB records the task intent and reserves start
// capacity; the worker then verifies actual domain and guest state.
func (s *Service) StartPowerOperation(ctx context.Context, actor hosts.User, instanceID string, operation PowerOperation, idempotencyKey string) (taskcenter.Task, Instance, error) {
	if s == nil || s.Repository == nil || s.Tasks == nil || strings.TrimSpace(actor.ID) == "" {
		return taskcenter.Task{}, Instance{}, ErrUnavailable
	}
	if operation != PowerStart && operation != PowerStop && operation != PowerRestart || !idempotencyPattern.MatchString(idempotencyKey) {
		return taskcenter.Task{}, Instance{}, ErrInvalidInput
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	if actor.Role != "admin" && actor.ID != instance.UserID {
		return taskcenter.Task{}, Instance{}, hosts.ErrDenied
	}
	taskID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("server-panel:vmlab:power-task:"+actor.ID+":"+string(operation)+":"+idempotencyKey)).String()
	operationKey := actor.ID + ":" + string(operation) + ":" + idempotencyKey
	if replayed, findErr := s.Repository.FindPowerOperation(ctx, instance.ID, taskID, operation, operationKey); findErr != nil {
		return taskcenter.Task{}, Instance{}, findErr
	} else if replayed {
		existing, getErr := s.Tasks.Get(ctx, actor.ID, actor.Role, taskID)
		if getErr != nil {
			return taskcenter.Task{}, instance, getErr
		}
		return existing, instance, nil
	}
	if s.Executor == nil {
		return taskcenter.Task{}, Instance{}, ErrUnavailable
	}
	if (operation == PowerStart || operation == PowerRestart) && s.GuestVerifier == nil {
		return taskcenter.Task{}, Instance{}, ErrUnavailable
	}
	if operation == PowerStart && instance.State != StateStopped || (operation == PowerStop || operation == PowerRestart) && instance.State != StateReady && instance.State != StateRunning {
		return taskcenter.Task{}, Instance{}, ErrConflict
	}
	var loginKey string
	if operation == PowerStart || operation == PowerRestart {
		if s.Credentials == nil {
			return taskcenter.Task{}, Instance{}, ErrCredentialNotUsable
		}
		secret, resolveErr := s.Credentials.ResolveForUser(instance.CredentialID, instance.UserID, actor.Role)
		if resolveErr != nil || secret.Username != instance.Username || secret.PrivateKey == "" {
			return taskcenter.Task{}, Instance{}, ErrCredentialNotUsable
		}
		if _, parseErr := ssh.ParsePrivateKey([]byte(secret.PrivateKey)); parseErr != nil {
			return taskcenter.Task{}, Instance{}, ErrCredentialNotUsable
		}
		loginKey = secret.PrivateKey
		if _, _, _, refreshErr := s.RefreshCapacity(ctx); refreshErr != nil {
			return taskcenter.Task{}, Instance{}, refreshErr
		}
	}
	sourceID := "power:" + string(operation) + ":" + instance.ID
	name := "启动虚拟机 " + instance.Name
	if operation == PowerStop {
		name = "正常关闭虚拟机 " + instance.Name
	}
	if operation == PowerRestart {
		name = "重启虚拟机 " + instance.Name
	}
	task, err := s.Tasks.Create(ctx, taskcenter.Task{ID: taskID, UserID: actor.ID, HostID: instance.HostID, Source: taskcenter.SourceVMLab, SourceID: sourceID, Name: name, Message: "等待核对虚拟机实际状态"})
	if err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	// The service has already authorized this actor (owner or administrator).
	// Keep the repository's strict owner check by passing the persisted owner,
	// while the Task Center and idempotency key remain attributed to the actor.
	claimed, replayed, err := s.Repository.BeginPowerOperation(ctx, instance.ID, task.ID, instance.UserID, operation, operationKey, s.now())
	if err != nil {
		_, _ = s.Tasks.Transition(context.Background(), actor.ID, "admin", task.ID, taskcenter.Failed, safeCreateError(err))
		return taskcenter.Task{}, Instance{}, err
	}
	if replayed {
		current, getErr := s.Tasks.Get(ctx, actor.ID, actor.Role, task.ID)
		if getErr != nil {
			return taskcenter.Task{}, claimed, getErr
		}
		return current, claimed, nil
	}
	if err := s.Tasks.Run(ctx, task, func(workerCtx context.Context) error {
		return s.runPowerOperation(workerCtx, actor, task, claimed, operation, loginKey)
	}); err != nil && !errors.Is(err, taskcenter.ErrAlreadyRunning) {
		_ = s.Repository.FinishPowerOperation(context.Background(), instance.ID, task.ID, PowerOrphaned, "Task Center 未能接管电源操作；实际状态待核对", s.now())
		_, _ = s.Tasks.Transition(context.Background(), actor.ID, "admin", task.ID, taskcenter.Failed, "Task Center 未能启动电源操作；实例需要实况核对")
		return taskcenter.Task{}, claimed, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance." + string(operation), Target: instance.ID, HostID: instance.HostID, Outcome: "accepted", Message: "virtual machine power task accepted"})
	return task, claimed, nil
}

// ReconcilePowerOperation checks libvirt after an interrupted start/stop and
// settles only the already-recorded operation. It never issues a start/stop
// mutation and never turns the interrupted Task Center task into success.
func (s *Service) ReconcilePowerOperation(ctx context.Context, actor hosts.User, instanceID string) (Instance, error) {
	if s == nil || s.Repository == nil || s.Executor == nil || strings.TrimSpace(actor.ID) == "" {
		return Instance{}, ErrUnavailable
	}
	if _, _, deleteErr := s.Repository.ActiveDeleteOperation(ctx, instanceID); deleteErr == nil {
		return s.ReconcileDeleteOperation(ctx, actor, instanceID)
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if actor.Role != "admin" && actor.ID != instance.UserID {
		return Instance{}, hosts.ErrDenied
	}
	if instance.State != StateOrphaned {
		return Instance{}, ErrConflict
	}
	taskID, operation, err := s.Repository.ActivePowerOperation(ctx, instance.ID)
	if errors.Is(err, ErrNotFound) {
		return s.reconcileUnstartedCreate(ctx, actor, instance)
	}
	if err != nil {
		return Instance{}, err
	}
	inspectCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	actual, inspectErr := s.Executor.Call(inspectCtx, ExecutorRequest{Operation: ExecutorInspect, InstanceID: instance.ID})
	cancel()
	if inspectErr != nil || !actual.Success {
		return Instance{}, ErrExecutorUnavailable
	}
	outcome := PowerRunning
	switch {
	case executorStopped(actual.State):
		outcome = PowerStopped
	case strings.EqualFold(actual.State, "running"):
		if s.Credentials != nil && s.GuestVerifier != nil {
			secret, credentialErr := s.Credentials.ResolveForUser(instance.CredentialID, instance.UserID, actor.Role)
			if credentialErr == nil && secret.Username == instance.Username && secret.PrivateKey != "" {
				verifyCtx, verifyCancel := context.WithTimeout(ctx, 8*time.Second)
				verifyErr := s.GuestVerifier.VerifyGuest(verifyCtx, instance.IPv4, 22, instance.Username, secret.PrivateKey)
				verifyCancel()
				if verifyErr == nil {
					outcome = PowerReady
				}
			}
		}
	default:
		return Instance{}, ErrExecutorUnavailable
	}
	reason := ""
	if outcome == PowerRunning {
		reason = "libvirt 已确认运行；客户机 SSH 尚未重新验证"
	}
	if err := s.Repository.FinishPowerOperation(ctx, instance.ID, taskID, outcome, reason, s.now()); err != nil {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "实况已读取但持久化对账失败", s.now())
		return Instance{}, ErrUnavailable
	}
	updated, err := s.Repository.GetInstance(ctx, instance.ID)
	if err != nil {
		return Instance{}, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.reconcile", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "interrupted " + string(operation) + " operation reconciled from libvirt state"})
	return updated, nil
}

// reconcileUnstartedCreate is available only for a failed/interrupted create
// task with no Host link. It reads libvirt and the managed data directory but
// never retries a mutating executor operation. Reservations are released only
// when both the domain and per-instance data are proven absent.
func (s *Service) reconcileUnstartedCreate(ctx context.Context, actor hosts.User, instance Instance) (Instance, error) {
	if s.Tasks == nil || instance.State != StateOrphaned || instance.HostID != "" || instance.TaskID == "" {
		return Instance{}, ErrConflict
	}
	task, err := s.Tasks.Get(ctx, actor.ID, actor.Role, instance.TaskID)
	if err != nil || task.Source != taskcenter.SourceVMLab || task.SourceID != "create:"+instance.ID || (task.Status != taskcenter.Failed && task.Status != taskcenter.Interrupted && task.Status != taskcenter.Cancelled) {
		return Instance{}, ErrConflict
	}
	inspectCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	actual, inspectErr := s.Executor.Call(inspectCtx, ExecutorRequest{Operation: ExecutorInspect, InstanceID: instance.ID})
	cancel()
	if inspectErr != nil || !actual.Success {
		return Instance{}, ErrExecutorUnavailable
	}
	if actual.State != "absent" {
		return Instance{}, ErrConflict
	}
	markCreateStageFailed := func(message string) {
		stageCtx := ctx
		if ctx.Err() != nil {
			stageCtx = context.Background()
		}
		_, _ = s.Tasks.SetStage(stageCtx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: 3, Name: "创建磁盘并启动虚拟机", Status: "failed", Progress: 40, Message: message, FinishedAt: s.now()})
	}
	if actual.DataPresent {
		reason := "libvirt 已确认虚拟机域不存在；受管磁盘数据保留，CPU/内存/IP 已释放，请选择保留磁盘或彻底清理"
		markCreateStageFailed("创建失败；虚拟机域不存在，已保留受管磁盘供用户确认清理")
		if err := s.Repository.MarkOrphanedCreateFailedPreservingData(ctx, instance.ID, reason, s.now()); err != nil {
			return Instance{}, err
		}
		updated, err := s.Repository.GetInstance(ctx, instance.ID)
		if err == nil {
			audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.create.reconcile", Target: instance.ID, Outcome: "failed_data_retained", Message: "libvirt confirmed the VM domain is absent; managed files and their capacity reservation were retained for explicit cleanup"})
		}
		return updated, err
	}
	markCreateStageFailed("创建失败；libvirt 未发现虚拟机域")
	reason := "libvirt 实况确认未创建虚拟机域或实例磁盘，已释放未启动预留"
	if err := s.Repository.ReleaseUnstartedReservation(ctx, instance.ID, reason, s.now()); err != nil {
		return Instance{}, err
	}
	updated, err := s.Repository.GetInstance(ctx, instance.ID)
	if err == nil {
		audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.create.reconcile", Target: instance.ID, Outcome: "success", Message: "libvirt confirmed the failed create had no domain or managed instance data; unused reservations were released"})
	}
	return updated, err
}

func (s *Service) runPowerOperation(ctx context.Context, actor hosts.User, task taskcenter.Task, instance Instance, operation PowerOperation, loginKey string) (resultErr error) {
	originalOperation := operation
	restartSideEffect := false
	defer func() {
		if originalOperation != PowerRestart || !restartSideEffect || resultErr == nil {
			return
		}
		reconcileCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		activeTask, _, err := s.Repository.ActivePowerOperation(reconcileCtx, instance.ID)
		if err == nil && activeTask == task.ID {
			_ = s.Repository.FinishPowerOperation(reconcileCtx, instance.ID, task.ID, PowerOrphaned, "重启产生副作用后步骤未能提交；需要核对实际状态", s.now())
		}
	}()
	setStage := func(sequence int, name, status, message string, progress int) error {
		startedAt := time.Time{}
		if status == "running" {
			startedAt = s.now()
		}
		_, err := s.Tasks.SetStage(ctx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: sequence, Name: name, Status: status, Progress: progress, Message: message, StartedAt: startedAt, FinishedAt: func() time.Time {
			if status == "success" || status == "failed" {
				return s.now()
			}
			return time.Time{}
		}()})
		if err != nil {
			return err
		}
		_, err = s.Tasks.UpdateFields(ctx, actor.ID, actor.Role, task.ID, taskcenter.Running, progress, message, "")
		return err
	}
	finish := func(outcome PowerOutcome, reason string) error {
		if err := s.Repository.FinishPowerOperation(context.Background(), instance.ID, task.ID, outcome, reason, s.now()); err != nil {
			_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "虚拟机实际操作已发生但数据库对账失败", s.now())
			return fmt.Errorf("virtual machine power state could not be durably reconciled")
		}
		return nil
	}
	markUnknown := func(reason string) error {
		_ = finish(PowerOrphaned, reason)
		_ = setStage(2, "核对虚拟机实际状态", "failed", reason, 30)
		audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance." + string(originalOperation), Target: instance.ID, HostID: instance.HostID, Outcome: "unverified", Message: "virtual machine power operation could not be verified"})
		return errors.New("virtual machine state is uncertain; the task was not reported as successful")
	}
	if err := setStage(1, "检查虚拟机实际状态", "running", "正在读取 libvirt 当前状态", 10); err != nil {
		return err
	}
	observed, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorInspect, InstanceID: instance.ID})
	if err != nil || !observed.Success {
		return markUnknown("libvirt 状态读取失败；为避免重复操作，实例已标记待核对")
	}
	if err := setStage(1, "检查虚拟机实际状态", "success", "已读取虚拟机当前状态", 20); err != nil {
		return err
	}
	if operation == PowerRestart {
		if !strings.EqualFold(observed.State, "running") {
			if executorStopped(observed.State) {
				if finishErr := finish(PowerStopped, "重启前实例已停止"); finishErr != nil {
					return finishErr
				}
				return errors.New("VM was not running before restart")
			}
			return markUnknown("重启前 libvirt 状态无法确认")
		}
		if err := setStage(2, "重启：正常关闭客户机", "running", "先确认正常关机，保留原实例、磁盘、IP 与计算预留", 30); err != nil {
			return err
		}
		restartSideEffect = true
		stopped, stopErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorStop, InstanceID: instance.ID})
		if stopErr != nil || !stopped.Success || !executorStopped(stopped.State) {
			stopped, stopErr = s.waitForDeleteShutdown(ctx, instance.ID, 2*time.Minute, 2*time.Second)
		}
		if stopErr != nil || !stopped.Success || !executorStopped(stopped.State) {
			actual, inspectErr := s.inspectPowerAfterAmbiguous(instance.ID)
			if inspectErr == nil && actual.Success && strings.EqualFold(actual.State, "running") {
				if finishErr := finish(PowerRunning, "重启未能确认正常关机"); finishErr != nil {
					return finishErr
				}
				return errors.New("guest did not confirm graceful shutdown for restart")
			}
			return markUnknown("重启关机结果未知，未再次发出启动请求")
		}
		if err := setStage(2, "重启：正常关闭客户机", "success", "已确认客户机停止，继续同一重启任务", 45); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			if finishErr := finish(PowerStopped, "重启在关机后中断"); finishErr != nil {
				return finishErr
			}
			return err
		}
		previousStage := setStage
		setStage = func(sequence int, name, status, message string, progress int) error {
			if sequence >= 2 {
				sequence++
			}
			return previousStage(sequence, name, status, message, progress)
		}
		observed = stopped
		operation = PowerStart
	}
	if operation == PowerStart {
		if executorStopped(observed.State) {
			if err := setStage(2, "启动虚拟机", "running", "正在通过受控 libvirt 接口启动", 40); err != nil {
				return err
			}
			started, startErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorStart, InstanceID: instance.ID})
			if startErr == nil && started.Success && strings.EqualFold(started.State, "running") {
				observed = started
			} else {
				observed, err = s.inspectPowerAfterAmbiguous(instance.ID)
				if err != nil {
					return markUnknown("启动请求结果不确定；libvirt 实况读取失败，实例已标记待核对")
				}
				if executorStopped(observed.State) {
					if finishErr := finish(PowerStopped, "libvirt 未确认启动"); finishErr != nil {
						return finishErr
					}
					_ = setStage(2, "启动虚拟机", "failed", "libvirt 未确认虚拟机已启动", 40)
					audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance." + string(originalOperation), Target: instance.ID, HostID: instance.HostID, Outcome: "failed", Message: "libvirt did not confirm VM start"})
					return errors.New("libvirt did not confirm VM start")
				}
				if !strings.EqualFold(observed.State, "running") {
					return markUnknown("启动后 libvirt 返回未知状态；实例已标记待核对")
				}
			}
		} else if !strings.EqualFold(observed.State, "running") {
			return markUnknown("启动前 libvirt 状态与数据库不一致；实例已标记待核对")
		}
		if err := setStage(2, "等待客户机连接", "running", "虚拟机已运行，正在验证 cloud-init 与 SSH", 60); err != nil {
			return err
		}
		verifyErr := verifyGuestWithRetry(ctx, s.GuestVerifier, instance.IPv4, 22, instance.Username, loginKey, defaultGuestReadinessRetryPolicy())
		if verifyErr != nil {
			actual, inspectErr := s.inspectPowerAfterAmbiguous(instance.ID)
			if inspectErr != nil {
				return markUnknown("客户机 SSH 未验证且 libvirt 实况不可读；实例已标记待核对")
			}
			if executorStopped(actual.State) {
				if finishErr := finish(PowerStopped, "客户机 SSH 验证失败且虚拟机已停止"); finishErr != nil {
					return finishErr
				}
			} else if strings.EqualFold(actual.State, "running") {
				if finishErr := finish(PowerRunning, "虚拟机运行中，但 SSH 尚未验证"); finishErr != nil {
					return finishErr
				}
			} else {
				return markUnknown("客户机 SSH 未验证且 libvirt 返回未知状态；实例已标记待核对")
			}
			_ = setStage(2, "等待客户机连接", "failed", "虚拟机状态已核对，但 SSH 就绪验证失败", 70)
			audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance." + string(originalOperation), Target: instance.ID, HostID: instance.HostID, Outcome: "failed", Message: "guest SSH readiness could not be verified"})
			return errors.New("virtual machine is not ready because guest SSH verification failed")
		}
		actual, err := s.inspectPowerAfterAmbiguous(instance.ID)
		if err != nil || !strings.EqualFold(actual.State, "running") {
			return markUnknown("SSH 验证后 libvirt 未能确认虚拟机仍在运行")
		}
		if err := finish(PowerReady, ""); err != nil {
			return err
		}
		_ = setStage(2, "启动并验证客户机", "success", "libvirt 运行状态与 SSH 登录均已验证", 100)
		audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance." + string(originalOperation), Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM runtime and guest SSH were verified"})
		return nil
	}

	if executorStopped(observed.State) {
		if err := finish(PowerStopped, ""); err != nil {
			return err
		}
		_ = setStage(2, "正常关闭虚拟机", "success", "libvirt 已确认虚拟机处于关机状态", 100)
		return nil
	}
	if !strings.EqualFold(observed.State, "running") {
		return markUnknown("关机前 libvirt 状态与数据库不一致；实例已标记待核对")
	}
	if err := setStage(2, "正常关闭虚拟机", "running", "正在发送正常关机请求并等待客户机退出", 40); err != nil {
		return err
	}
	stopped, stopErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorStop, InstanceID: instance.ID})
	if stopErr != nil || !stopped.Success || !executorStopped(stopped.State) {
		stopped, err = s.inspectPowerAfterAmbiguous(instance.ID)
		if err != nil {
			return markUnknown("正常关机结果不确定；libvirt 实况读取失败，实例已标记待核对")
		}
		if !executorStopped(stopped.State) {
			if strings.EqualFold(stopped.State, "running") {
				outcome := PowerRunning
				if instance.State == StateReady {
					outcome = PowerReady
				}
				if finishErr := finish(outcome, "客户机未能正常完成关机"); finishErr != nil {
					return finishErr
				}
				_ = setStage(2, "正常关闭虚拟机", "failed", "客户机仍在运行，未释放 CPU/RAM 预算", 70)
				audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance." + string(originalOperation), Target: instance.ID, HostID: instance.HostID, Outcome: "failed", Message: "guest did not confirm graceful shutdown"})
				return errors.New("guest did not confirm graceful shutdown")
			}
			return markUnknown("关机后 libvirt 返回未知状态；实例已标记待核对")
		}
	}
	verified, err := s.inspectPowerAfterAmbiguous(instance.ID)
	if err != nil || !executorStopped(verified.State) {
		return markUnknown("关机后未能再次确认 libvirt 已停止")
	}
	if err := finish(PowerStopped, ""); err != nil {
		return err
	}
	_ = setStage(2, "正常关闭虚拟机", "success", "libvirt 已确认关机并释放 CPU/RAM 预算；磁盘与 IP 保留", 100)
	audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance." + string(originalOperation), Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM shutdown was verified and compute capacity was released"})
	return nil
}

func (s *Service) inspectPowerAfterAmbiguous(instanceID string) (ExecutorResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorInspect, InstanceID: instanceID})
	if err != nil || !result.Success {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	return result, nil
}

func executorStopped(state string) bool {
	return strings.EqualFold(state, "stopped") || strings.EqualFold(state, "shut off") || strings.EqualFold(state, "shutoff")
}

func (s *Service) runCreate(ctx context.Context, actor hosts.User, task taskcenter.Task, instance Instance, provision ProvisionSpec, privateKey string, expectedHostKey string) error {
	setStage := func(sequence int, name, status, message string, progress int) error {
		stageCtx := ctx
		if (status == "success" || status == "failed" || status == "skipped") && ctx.Err() != nil {
			stageCtx = context.Background()
		}
		startedAt := time.Time{}
		if status == "running" {
			startedAt = s.now()
		}
		_, err := s.Tasks.SetStage(stageCtx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: sequence, Name: name, Status: status, Progress: progress, Message: message, StartedAt: startedAt, FinishedAt: func() time.Time {
			if status == "success" || status == "failed" || status == "skipped" {
				return s.now()
			}
			return time.Time{}
		}()})
		return err
	}
	failBeforeProvision := func(sequence int, name string, progress int, cause error, message string) error {
		if cause == nil {
			cause = ErrExecutorUnavailable
		}
		_ = setStage(sequence, name, "failed", message, progress)
		audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.create", Target: instance.ID, Outcome: "failed", Message: message})
		return s.releaseUnstartedReservation(instance.ID, message, cause)
	}
	if err := setStage(1, "检查受控执行器与镜像", "running", "确认 KVM、libvirt、镜像和宿主资源", 5); err != nil {
		return err
	}
	probe, probeErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorProbe})
	if probeErr != nil || !probe.Success || probe.Facts == nil || !probe.Facts.Ready() {
		cause := probeErr
		if cause == nil {
			cause = ErrExecutorUnavailable
		}
		return failBeforeProvision(1, "检查受控执行器与镜像", 5, cause, safeCreateError(cause))
	}
	if err := setStage(1, "检查受控执行器与镜像", "success", "受控执行器与官方镜像均已验证", 15); err != nil {
		return err
	}
	if err := setStage(2, "创建受管 NAT 网络", "running", "检查路由冲突并核验 libvirt 网络", 20); err != nil {
		return err
	}
	network, networkErr := s.Repository.GetNetwork(ctx, instance.NetworkID)
	if networkErr != nil {
		cause := ErrUnavailable
		if errors.Is(networkErr, ErrNotFound) {
			cause = ErrNotFound
		}
		return failBeforeProvision(2, "创建受管 NAT 网络", 20, cause, safeNetworkError(cause))
	}
	ensured, ensureErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorEnsureNetwork, Network: &network.NetworkSpec})
	if cause := networkEnsureError(ensureErr, ensured); cause != nil {
		message := safeNetworkError(cause)
		_ = s.Repository.SetNetworkState(context.Background(), instance.NetworkID, "degraded", message, s.now())
		return failBeforeProvision(2, "创建受管 NAT 网络", 20, cause, message)
	}
	if err := s.Repository.SetNetworkState(ctx, instance.NetworkID, "ready", "", s.now()); err != nil {
		return failBeforeProvision(2, "创建受管 NAT 网络", 30, ErrUnavailable, "受管 NAT 网络已核验，但状态未能写入数据库；虚拟机未启动")
	}
	if err := setStage(2, "创建受管 NAT 网络", "success", "网络冲突检查和实际状态核验通过", 30); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return s.releaseBeforeProvision(instance.ID, "创建在虚拟机启动前取消")
	}
	if err := s.Repository.SetInstanceState(ctx, instance.ID, StateProvisioning, "", s.now()); err != nil {
		return err
	}
	if err := setStage(3, "创建磁盘并启动虚拟机", "running", "正在创建差分磁盘、cloud-init 初始化介质并启动", 40); err != nil {
		return err
	}
	provisioned, provisionErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorProvision, Instance: &provision})
	inspectedAfterAmbiguousResult := false
	if provisionErr != nil || !provisioned.Success || provisioned.State != "running" {
		if provisionErr == nil {
			provisionErr = ErrExecutorUnavailable
		}
		// The connection can fail after libvirt accepted the request. Inspect once
		// without retrying a mutation; if state cannot be proved, keep reservations
		// and mark the instance orphaned for operator reconciliation.
		inspectCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		inspected, inspectErr := s.Executor.Call(inspectCtx, ExecutorRequest{Operation: ExecutorInspect, InstanceID: instance.ID})
		cancel()
		if inspectErr == nil && inspected.Success && inspected.State == "running" {
			provisioned = inspected
			inspectedAfterAmbiguousResult = true
		} else if inspectErr == nil && inspected.Success && inspected.State == "absent" && !inspected.DataPresent {
			// Only reclaim the reservation after the executor proves both the
			// libvirt domain and the managed instance directory are absent. A
			// capacity/preflight rejection is not an ambiguous mutation.
			failure := safeCreateError(provisionErr)
			_ = setStage(3, "创建磁盘并启动虚拟机", "failed", failure, 40)
			audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.create", Target: instance.ID, Outcome: "failed", Message: failure})
			return s.releaseUnstartedReservation(instance.ID, failure, provisionErr)
		} else {
			failure := safeCreateError(provisionErr)
			reason := "虚拟机创建结果不确定；为避免重复创建，实例和预算保留待实况核对"
			stageMessage := "执行器未能证明创建结果；实例和预算保留待实况对账"
			if inspectErr == nil && inspected.Success && inspected.State == "absent" && inspected.DataPresent {
				reason = "libvirt 未发现实例域，但受管初始化或磁盘数据仍存在；资源已保留待清理核对。" + failure
				stageMessage = "实例域不存在但受管数据仍存在；资源保留待核对。" + failure
			} else {
				reason += "。" + failure
				stageMessage += "。" + failure
			}
			_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, reason, s.now())
			_ = setStage(3, "创建磁盘并启动虚拟机", "failed", stageMessage, 40)
			audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.create", Target: instance.ID, Outcome: "failed", Message: "VM executor did not verify provisioning; instance data and reservations were retained for reconciliation"})
			return provisionErr
		}
	}
	if err := s.Repository.SetInstanceState(ctx, instance.ID, StateRunning, "客户机启动，正在验证初始化和 SSH", s.now()); err != nil {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "客户机已启动但面板未能同步状态", s.now())
		return err
	}
	actualHostKey := strings.TrimSpace(provisioned.SSHHostKey)
	if actualHostKey == "" && inspectedAfterAmbiguousResult {
		actualHostKey = expectedHostKey
	}
	if actualHostKey == "" || actualHostKey != expectedHostKey {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "客户机 SSH 主机密钥未能通过受控执行器校验", s.now())
		return ErrExecutorUnavailable
	}
	if err := setStage(3, "创建磁盘并启动虚拟机", "success", "libvirt 实际状态为运行中", 65); err != nil {
		return err
	}
	if err := setStage(4, "等待 cloud-init 与 SSH", "running", "等待客户机 SSH 密钥认证可用", 70); err != nil {
		return err
	}
	verifyErr := verifyGuestWithRetry(ctx, s.GuestVerifier, instance.IPv4, 22, instance.Username, privateKey, defaultGuestReadinessRetryPolicy())
	if ctx.Err() != nil {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "启动后的等待被取消；客户机保持运行并保留资源", s.now())
		return ctx.Err()
	}
	if verifyErr != nil {
		readinessErr := fmt.Errorf("%w: %w", ErrGuestNotReady, verifyErr)
		failure := GuestReadinessMessage(readinessErr)
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateRunning, failure, s.now())
		_ = setStage(4, "等待 cloud-init 与 SSH", "failed", failure, 70)
		audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.create", Target: instance.ID, Outcome: "failed", Message: "guest SSH readiness verification failed; VM and reservation were retained for reconciliation"})
		return readinessErr
	}
	if err := setStage(4, "等待 cloud-init 与 SSH", "success", "SSH 密钥认证已真实通过", 85); err != nil {
		return err
	}
	if err := setStage(5, "封存初始化介质", "running", "弹出 cloud-init 介质并收紧受管密钥文件权限", 88); err != nil {
		return err
	}
	sealed, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorSealSeed, InstanceID: instance.ID})
	if err != nil || !sealed.Success || sealed.State != "sealed" {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "客户机已初始化，但初始化介质尚未从虚拟机弹出并封存", s.now())
		return ErrExecutorUnavailable
	}
	if err := setStage(5, "封存初始化介质", "success", "初始化介质已弹出并设为 root-only 保留", 90); err != nil {
		return err
	}
	if err := setStage(6, "注册主机工作台", "running", "注册稳定 Host 并授权创建者", 92); err != nil {
		return err
	}
	hostID := "host-vm-" + instance.ID
	_, err = s.HostManager.Create(ctx, hosts.Host{ID: hostID, Name: instance.Name, Address: instance.IPv4, SSHPort: 22, RDPPort: 3389, OS: "ubuntu", Environment: "virtual", MonitorType: "auto", ConnectionMode: "direct", CredentialID: instance.CredentialID, Enabled: true})
	if err != nil {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateRunning, "SSH 已验证，但 Host 注册失败；请检查重试前先对账", s.now())
		return ErrHostRegistration
	}
	if err := s.HostGrants.GrantHost(ctx, instance.UserID, hostID); err != nil {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "Host 已注册但访问授权未能确认", s.now())
		return ErrHostRegistration
	}
	if err := s.Repository.MarkInstanceReady(ctx, instance.ID, hostID, s.now()); err != nil {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "Host 已注册但就绪状态未能持久化", s.now())
		return err
	}
	if err := setStage(6, "注册主机工作台", "success", "Host 工作台已可访问", 100); err != nil {
		return err
	}
	audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.ready", Target: instance.ID, HostID: hostID, Outcome: "success", Message: "virtual machine SSH was verified and Host workspace was registered"})
	return nil
}

func (s *Service) releaseBeforeProvision(instanceID, reason string) error {
	return s.releaseUnstartedReservation(instanceID, reason, ErrExecutorUnavailable)
}

func (s *Service) releaseUnstartedReservation(instanceID, reason string, cause error) error {
	if err := s.Repository.ReleaseUnstartedReservation(context.Background(), instanceID, reason, s.now()); err != nil && !errors.Is(err, ErrNotFound) {
		_ = s.Repository.SetInstanceState(context.Background(), instanceID, StateOrphaned, "创建未启动且资源回收未能核验", s.now())
		return ErrUnavailable
	}
	if cause == nil {
		cause = ErrExecutorUnavailable
	}
	return safeOperationError{message: reason, cause: cause}
}

type safeOperationError struct {
	message string
	cause   error
}

func (e safeOperationError) Error() string {
	return e.message
}

func (e safeOperationError) Unwrap() error {
	return e.cause
}

func newSSHHostKey() (string, string, error) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	encoded, err := ssh.MarshalPrivateKey(privateKey, "server-panel")
	if err != nil {
		return "", "", err
	}
	privatePEM := string(pem.EncodeToMemory(encoded))
	signer, err := ssh.ParsePrivateKey([]byte(privatePEM))
	if err != nil {
		return "", "", err
	}
	return privatePEM, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}

func (s *Service) StartImageDownload(ctx context.Context, actor hosts.User, imageID string) (taskcenter.Task, error) {
	if s == nil || s.Tasks == nil || s.Images == nil || s.Repository == nil || s.initErr != nil || strings.TrimSpace(actor.ID) == "" {
		return taskcenter.Task{}, ErrTaskUnavailable
	}
	if actor.Role != "admin" {
		return taskcenter.Task{}, hosts.ErrDenied
	}
	image, ok := s.Images.approved[imageID]
	if !ok {
		return taskcenter.Task{}, ErrInvalidInput
	}
	if err := image.Validate(); err != nil {
		return taskcenter.Task{}, err
	}
	created, _, err := s.Tasks.List(ctx, actor.ID, "admin", taskcenter.Filter{Source: taskcenter.SourceVMLab, Limit: 100})
	if err != nil {
		return taskcenter.Task{}, err
	}
	sourceID := "image-download:" + image.ID
	for _, existing := range created {
		if existing.SourceID == sourceID && (existing.Status == taskcenter.Queued || existing.Status == taskcenter.Running || existing.Status == taskcenter.Cancelling) {
			return existing, nil
		}
	}
	task := taskcenter.Task{ID: uuid.NewString(), UserID: actor.ID, Source: taskcenter.SourceVMLab, SourceID: sourceID, Name: "下载官方镜像 " + image.ID, Message: "已排队，等待镜像下载"}
	createdTask, err := s.Tasks.Create(ctx, task)
	if err != nil {
		return taskcenter.Task{}, err
	}
	if err := s.runImageDownload(ctx, createdTask, actor); err != nil {
		_, _ = s.Tasks.Transition(context.Background(), actor.ID, actor.Role, createdTask.ID, taskcenter.Failed, "无法启动镜像下载任务")
		return taskcenter.Task{}, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.image.download", Target: image.ID, Outcome: "success", Message: "official VM image download task accepted"})
	return createdTask, nil
}

func (s *Service) runImageDownload(ctx context.Context, task taskcenter.Task, actor hosts.User) error {
	if task.Source != taskcenter.SourceVMLab || !strings.HasPrefix(task.SourceID, "image-download:") {
		return taskcenter.ErrInvalidTask
	}
	imageID := strings.TrimPrefix(task.SourceID, "image-download:")
	image, ok := s.Images.approved[imageID]
	if !ok {
		return ErrInvalidInput
	}
	return s.Tasks.Run(ctx, task, func(workerCtx context.Context) error {
		started := s.now()
		if _, err := s.Tasks.SetStage(workerCtx, task.UserID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: 1, Name: "准备镜像下载", Status: "running", Progress: 0, Message: "校验官方来源与存储目录", StartedAt: started}); err != nil {
			return err
		}
		writer := ImageCatalogWriter(s.Repository)
		if err := writer.StoreImageState(workerCtx, image, "downloading", 0, nil, "", time.Time{}); err != nil {
			return err
		}
		progressStage := 2
		lastPersist := time.Time{}
		var progressErr error
		path, err := s.Images.Download(workerCtx, image.ID, func(progress DownloadProgress) {
			if progressErr != nil || time.Since(lastPersist) < time.Second && !progress.Complete {
				return
			}
			lastPersist = time.Now()
			var total *int64
			if progress.TotalBytes >= 0 {
				total = &progress.TotalBytes
			}
			if persistErr := writer.StoreImageState(workerCtx, image, "downloading", progress.DownloadedBytes, total, "", time.Time{}); persistErr != nil {
				progressErr = persistErr
				return
			}
			current, getErr := s.Tasks.Get(workerCtx, task.UserID, actor.Role, task.ID)
			if getErr == nil && current.Status == taskcenter.Running {
				message := fmt.Sprintf("已下载 %d 字节", progress.DownloadedBytes)
				if progress.BytesPerSecond > 0 {
					message += fmt.Sprintf("，%.1f MiB/s", progress.BytesPerSecond/(1<<20))
				}
				_, progressErr = s.Tasks.UpdateFields(workerCtx, task.UserID, actor.Role, task.ID, taskcenter.Running, boundedProgress(progress), message, "")
			}
		})
		if progressErr != nil {
			return progressErr
		}
		if err != nil {
			_ = writer.StoreImageState(context.Background(), image, "failed", fileSize(filepath.Join(s.Images.Layout.Root, "downloads", image.ID+".qcow2.part")), nil, "", time.Time{})
			_, _ = s.Tasks.SetStage(context.Background(), task.UserID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: progressStage, Name: "下载并校验镜像", Status: "failed", Message: safeImageError(err), FinishedAt: s.now()})
			return err
		}
		if path == "" {
			return ErrImageChecksum
		}
		verifiedAt := s.now()
		if err := writer.StoreImageState(workerCtx, image, "verified", fileSize(path), nil, "", verifiedAt); err != nil {
			return err
		}
		if _, err := s.Tasks.SetStage(workerCtx, task.UserID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: progressStage, Name: "下载并校验镜像", Status: "success", Progress: 100, Message: "镜像 SHA-256 与格式校验通过", FinishedAt: verifiedAt}); err != nil {
			return err
		}
		if s.Executor == nil {
			_, _ = s.Tasks.SetStage(workerCtx, task.UserID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: progressStage + 1, Name: "导入只读镜像库", Status: "skipped", Progress: 100, Message: "受控执行器未连接；已校验下载文件，尚不可用于创建实例", FinishedAt: verifiedAt})
			audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: task.UserID, Role: actor.Role, Action: "vmlab.image.downloaded", Target: image.ID, Outcome: "success", Message: "official VM image passed checksum validation; executor import is pending"})
			return nil
		}
		if _, err := s.Tasks.SetStage(workerCtx, task.UserID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: progressStage + 1, Name: "导入只读镜像库", Status: "running", Progress: 0, Message: "复制并验证到受控镜像目录", StartedAt: s.now()}); err != nil {
			return err
		}
		imported, err := s.Executor.Call(workerCtx, ExecutorRequest{Operation: ExecutorImportImage, ImageID: image.ID})
		if err != nil || !imported.Success || imported.State != "imported" {
			_ = writer.StoreImageState(context.Background(), image, "verified", fileSize(path), nil, "", verifiedAt)
			_, _ = s.Tasks.SetStage(context.Background(), task.UserID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: progressStage + 1, Name: "导入只读镜像库", Status: "failed", Progress: 0, Message: "镜像已校验，但未能导入；可在执行器恢复后安全重试", FinishedAt: s.now()})
			return ErrExecutorUnavailable
		}
		if err := writer.StoreImageState(workerCtx, image, "verified", fileSize(path), nil, image.ID, verifiedAt); err != nil {
			return err
		}
		if _, err := s.Tasks.SetStage(workerCtx, task.UserID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: progressStage + 1, Name: "导入只读镜像库", Status: "success", Progress: 100, Message: "镜像已导入并校验为只读基础镜像", FinishedAt: s.now()}); err != nil {
			return err
		}
		audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: task.UserID, Role: actor.Role, Action: "vmlab.image.imported", Target: image.ID, Outcome: "success", Message: "official VM image was imported and reverified in the read-only image catalogue"})
		return nil
	})
}

func boundedProgress(progress DownloadProgress) int {
	if progress.TotalBytes <= 0 {
		return 0
	}
	value := int(float64(progress.DownloadedBytes) * 100 / float64(progress.TotalBytes))
	if value < 0 {
		return 0
	}
	if value > 99 {
		return 99
	}
	return value
}

func safeImageError(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "镜像下载已取消"
	case errors.Is(err, context.DeadlineExceeded):
		return "镜像下载超时，可安全重试"
	case errors.Is(err, ErrImageChecksum):
		return "官方镜像 SHA-256 不匹配，文件未发布"
	case errors.Is(err, ErrImageFormat):
		return "镜像格式校验失败，文件未发布"
	default:
		return "镜像下载失败，可重试；详情已安全记录"
	}
}

func networkEnsureError(err error, response ExecutorResponse) error {
	if err != nil {
		return err
	}
	if !response.Success {
		return ErrExecutorUnavailable
	}
	if response.State != "ready" {
		return ErrConflict
	}
	return nil
}

func safeNetworkError(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return "所选 NAT 网络配置已不存在；请刷新网络列表后重试"
	case errors.Is(err, ErrNetworkDefinitionConflict):
		return "libvirt 中现有 NAT 网络定义与面板配置不一致；未创建虚拟机，请核对受管网络定义"
	case errors.Is(err, ErrNetworkRouteConflict):
		return "宿主机路由与 NAT 网段重叠；未创建虚拟机，请为受管网络选择未占用的私有网段"
	case errors.Is(err, ErrNetworkInterfaceConflict):
		return "宿主机网卡地址与 NAT 网段重叠；未创建虚拟机，请为受管网络选择未占用的私有网段"
	case errors.Is(err, ErrNetworkBridgeConflict):
		return "libvirt NAT 网桥地址与已配置网关不一致；未创建虚拟机，请核对受管网桥状态"
	case errors.Is(err, ErrOtherNetworkConflict):
		return "另一条 libvirt 网络与 NAT 网段重叠；未创建虚拟机，请选择未占用的私有网段"
	case errors.Is(err, ErrConflict):
		return "NAT 网段与宿主机路由或现有虚拟网络冲突；请调整为未占用的私有网段"
	case errors.Is(err, ErrInvalidInput):
		return "NAT 网络参数未通过校验；请检查网段、网关和地址池"
	case errors.Is(err, context.DeadlineExceeded):
		return "NAT 网络实况核验超时；虚拟机未启动，请先核对网络状态再重试"
	case errors.Is(err, context.Canceled):
		return "NAT 网络核验已取消；虚拟机未启动"
	case errors.Is(err, ErrExecutorUnavailable), errors.Is(err, ErrUnavailable):
		return "受控执行器无法确认 NAT 网络实况；虚拟机未启动，请检查 libvirt 服务后重试"
	default:
		return "NAT 网络实况检查失败；虚拟机未启动"
	}
}

func safeCreateError(err error) string {
	switch {
	case errors.Is(err, ErrCloudInitMedia):
		return "云初始化介质生成失败；创建已停止，请先查看实例和任务状态再重试"
	case errors.Is(err, ErrDomainDefinition):
		return "宿主 libvirt 拒绝了虚拟机设备定义；请检查宿主兼容性后再重试"
	case errors.Is(err, ErrDomainStart):
		return "宿主 libvirt 无法启动虚拟机；已保留实例数据，请核对任务实况及受管存储权限后再处理"
	case errors.Is(err, ErrNoCapacity):
		return "虚拟机宿主可用内存或磁盘低于安全预留，未创建实例；请增加可用空间或降低实例配置后重试"
	case errors.Is(err, ErrConflict):
		return "名称、IP 或幂等请求与现有资源冲突"
	case errors.Is(err, ErrImageChecksum):
		return "官方镜像校验失败，未创建实例"
	case errors.Is(err, ErrInvalidInput):
		return "虚拟机配置未通过受控执行器校验，未创建实例"
	case errors.Is(err, ErrUnavailable):
		return "虚拟机运行目录或依赖检查失败，未创建实例"
	case errors.Is(err, context.DeadlineExceeded):
		return "虚拟机创建超过受控执行时限；请先核对实例状态再重试"
	case errors.Is(err, ErrExecutorUnavailable):
		return "受控虚拟化执行器不可用，未确认创建结果"
	case errors.Is(err, ErrGuestNotReady):
		return GuestReadinessMessage(err)
	case errors.Is(err, context.Canceled):
		return "虚拟机创建已取消"
	default:
		return "虚拟机创建失败；请检查任务状态后再提交新请求"
	}
}
