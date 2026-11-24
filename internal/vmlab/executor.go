package vmlab

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

const ExecutorSocketPath = "/run/server-panel-vm-executor/executor.sock"

var (
	ErrNATForwarding             = errors.New("VM NAT requires host IPv4 forwarding; run the authorized VM executor network setup")
	ErrExecutorUnavailable       = errors.New("controlled virtual machine executor is unavailable")
	ErrImageNotImported          = errors.New("approved VM image has not been imported as a read-only base")
	ErrCredentialNotUsable       = errors.New("VM login credential must contain a matching valid SSH private key")
	ErrGuestNotReady             = errors.New("VM is running but guest SSH readiness was not verified")
	ErrGuestHostKeyUnverified    = errors.New("VM guest SSH host key did not match the pinned identity")
	ErrGuestAuthenticationFailed = errors.New("VM guest rejected the managed SSH login key")
	ErrGuestCloudInitIncomplete  = errors.New("VM guest cloud-init did not complete successfully")
	ErrGuestSSHUnavailable       = errors.New("VM guest SSH service is not reachable")
	ErrGuestVerifyTimeout        = errors.New("VM guest SSH readiness verification timed out")
	ErrHostRegistration          = errors.New("VM is running but its authorized Host workspace could not be registered")
	ErrCloudInitMedia            = errors.New("cloud-init seed media could not be generated")
	ErrDomainDefinition          = errors.New("libvirt rejected the managed VM domain definition")
	ErrDomainStart               = errors.New("libvirt could not start the managed VM domain")
)

type GuestCloudInitFailure struct {
	State       string
	Module      string
	ErrorCount  int
	ErrorsKnown bool
}

func (e *GuestCloudInitFailure) Error() string { return ErrGuestCloudInitIncomplete.Error() }
func (e *GuestCloudInitFailure) Unwrap() error { return ErrGuestCloudInitIncomplete }

func NewGuestCloudInitFailure(state, module string, errorCount int, errorsKnown bool) error {
	if state != "error" && state != "running" && state != "done" && state != "disabled" && state != "not run" && state != "unknown" {
		state = "unknown"
	}
	if module != "" {
		if len(module) > 64 {
			return ErrGuestCloudInitIncomplete
		}
		for _, char := range module {
			if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
				(char >= '0' && char <= '9') || char == '_' || char == '-' {
				continue
			}
			return ErrGuestCloudInitIncomplete
		}
	}
	if errorCount < 0 || errorCount > 1000 {
		return ErrGuestCloudInitIncomplete
	}
	return &GuestCloudInitFailure{State: state, Module: module, ErrorCount: errorCount, ErrorsKnown: errorsKnown}
}

// GuestReadinessMessage returns a safe, actionable description. It deliberately
// hides raw SSH and cloud-init output, which can contain host data or secrets.
func GuestReadinessMessage(err error) string {
	var cloudFailure *GuestCloudInitFailure
	if errors.As(err, &cloudFailure) && cloudFailure != nil {
		detail := "cloud-init 状态为 " + cloudFailure.State
		if cloudFailure.ErrorsKnown {
			detail += fmt.Sprintf("，错误项 %d 个", cloudFailure.ErrorCount)
		} else {
			detail += "，错误项未知"
		}
		if cloudFailure.Module != "" {
			detail += "，失败模块 " + cloudFailure.Module
		}
		return "SSH 私钥认证已通过，但 " + detail + "；修复该初始化阶段后再恢复工作台。"
	}
	switch {
	case errors.Is(err, ErrGuestHostKeyUnverified):
		return "虚拟机 SSH 主机身份与首次创建时固定的身份不一致，已拒绝连接；检查 cloud-init 是否正确安装了受管主机密钥。"
	case errors.Is(err, ErrGuestAuthenticationFailed):
		return "SSH 主机身份已验证，但客户机拒绝了所选私钥；请核对初始化授权公钥与凭据。"
	case errors.Is(err, ErrGuestCloudInitIncomplete):
		return "SSH 私钥认证已通过，但 cloud-init 尚未成功完成；检查客户机初始化状态后再恢复工作台。"
	case errors.Is(err, ErrGuestVerifyTimeout):
		return "虚拟机 SSH 就绪检查超时；确认客户机仍在启动后再恢复工作台。"
	case errors.Is(err, ErrGuestSSHUnavailable):
		return "虚拟机正在运行，但 SSH 服务或网络握手不可用；检查客户机网卡与 sshd。"
	default:
		return "虚拟机 SSH 就绪状态未能验证；请检查客户机初始化和 SSH 服务。"
	}
}

type ExecutorOperation string

const (
	ExecutorProbe                  ExecutorOperation = "probe"
	ExecutorImportImage            ExecutorOperation = "image.import"
	ExecutorEnsureNetwork          ExecutorOperation = "network.ensure"
	ExecutorProvision              ExecutorOperation = "instance.create"
	ExecutorInspect                ExecutorOperation = "instance.inspect"
	ExecutorStart                  ExecutorOperation = "instance.start"
	ExecutorStop                   ExecutorOperation = "instance.stop"
	ExecutorRetainInstance         ExecutorOperation = "instance.retain"
	ExecutorPurgeInstance          ExecutorOperation = "instance.purge"
	ExecutorReleaseDHCPReservation ExecutorOperation = "network.release-instance-address"
	ExecutorSealSeed               ExecutorOperation = "instance.seed.seal"
	ExecutorOpenConsole            ExecutorOperation = "instance.console.open"
	// ExecutorSetEgress sets a restore-drill machine's outbound rule.
	ExecutorSetEgress      ExecutorOperation = "instance.egress"
	ExecutorForceStop      ExecutorOperation = "instance.force-stop"
	ExecutorAutostart      ExecutorOperation = "instance.autostart"
	ExecutorSnapshotList   ExecutorOperation = "instance.snapshot.list"
	ExecutorSnapshotCreate ExecutorOperation = "instance.snapshot.create"
	ExecutorSnapshotRevert ExecutorOperation = "instance.snapshot.revert"
	ExecutorSnapshotDelete ExecutorOperation = "instance.snapshot.delete"
	ExecutorDomainStats    ExecutorOperation = "instance.stats"
	ExecutorResize         ExecutorOperation = "instance.resize"
	ExecutorBackupList     ExecutorOperation = "instance.backup.list"
	ExecutorBackupCreate   ExecutorOperation = "instance.backup.create"
	ExecutorBackupDelete   ExecutorOperation = "instance.backup.delete"
	ExecutorMedia          ExecutorOperation = "instance.media"
	ExecutorVNCDisplay     ExecutorOperation = "instance.vnc"
)

// ProvisionSpec is deliberately closed: it carries approved identifiers and
// resource values, never a command, raw domain XML, or host filesystem path.
// AuthorizedKey is a single public key derived inside Panel from the encrypted
// private key credential; user-login private keys/passwords are never sent here.
// A generated guest host key is sent only over the authenticated local Unix
// socket, encrypted at rest by Panel, and sealed away from QEMU after cloud-init.
type ProvisionSpec struct {
	InstanceID        string      `json:"instanceId"`
	Name              string      `json:"name"`
	ImageID           string      `json:"imageId"`
	VCPU              uint32      `json:"vCpu"`
	MemoryBytes       uint64      `json:"memoryBytes"`
	SystemDiskSize    uint64      `json:"systemDiskBytes"`
	DataDisks         []DataDisk  `json:"dataDisks"`
	Network           NetworkSpec `json:"network"`
	IPv4              string      `json:"ipv4"`
	Username          string      `json:"username"`
	AuthorizedKey     string      `json:"authorizedKey"`
	SSHHostPrivateKey string      `json:"sshHostPrivateKey"`
}

type SnapshotInfo struct {
	Name        string `json:"name"`
	State       string `json:"state,omitempty"`
	CreatedAt   string `json:"createdAt,omitempty"`
	Description string `json:"description,omitempty"`
}

type DomainStats struct {
	State           string `json:"state"`
	CPUTimeNs       uint64 `json:"cpuTimeNs"`
	VCPUCount       uint32 `json:"vCpuCount"`
	MemCurrentKiB   uint64 `json:"memCurrentKiB"`
	MemAvailableKiB uint64 `json:"memAvailableKiB"`
	MemUnusedKiB    uint64 `json:"memUnusedKiB"`
	DiskReadBytes   uint64 `json:"diskReadBytes"`
	DiskWriteBytes  uint64 `json:"diskWriteBytes"`
	NetRxBytes      uint64 `json:"netRxBytes"`
	NetTxBytes      uint64 `json:"netTxBytes"`
}

type BackupInfo struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
	CreatedAt string `json:"createdAt"`
}

type ResizeSpec struct {
	VCPU            uint32 `json:"vCpu,omitempty"`
	MemoryBytes     uint64 `json:"memoryBytes,omitempty"`
	SystemDiskBytes uint64 `json:"systemDiskBytes,omitempty"`
}

type MediaSpec struct {
	Action  string `json:"action"` // eject | insert
	ISOName string `json:"isoName,omitempty"`
}

type ExecutorRequest struct {
	Operation    ExecutorOperation `json:"operation"`
	Network      *NetworkSpec      `json:"network,omitempty"`
	Instance     *ProvisionSpec    `json:"instance,omitempty"`
	InstanceID   string            `json:"instanceId,omitempty"`
	ImageID      string            `json:"imageId,omitempty"`
	Egress       *EgressSpec       `json:"egress,omitempty"`
	Autostart    *bool             `json:"autostart,omitempty"`
	SnapshotName string            `json:"snapshotName,omitempty"`
	SnapshotNote string            `json:"snapshotNote,omitempty"`
	Resize       *ResizeSpec       `json:"resize,omitempty"`
	BackupName   string            `json:"backupName,omitempty"`
	Media        *MediaSpec        `json:"media,omitempty"`
}

type ExecutorHostFacts struct {
	KVMAvailable       bool   `json:"kvmAvailable"`
	LibvirtAvailable   bool   `json:"libvirtAvailable"`
	QEMUImageAvailable bool   `json:"qemuImageAvailable"`
	QEMUGroupAvailable bool   `json:"qemuGroupAvailable"`
	CloudInitAvailable bool   `json:"cloudInitAvailable"`
	CPUCount           uint32 `json:"cpuCount"`
	MemoryTotalBytes   uint64 `json:"memoryTotalBytes"`
	MemoryAvailable    uint64 `json:"memoryAvailableBytes"`
	DiskTotalBytes     uint64 `json:"diskTotalBytes"`
	DataFree           uint64 `json:"dataFreeBytes"`
	Reason             string `json:"reason,omitempty"`
}

func (f ExecutorHostFacts) Ready() bool {
	return f.KVMAvailable && f.LibvirtAvailable && f.QEMUImageAvailable && f.QEMUGroupAvailable && f.CloudInitAvailable && f.CPUCount > 0 && f.MemoryAvailable > 0 && f.DataFree > 0
}

type ExecutorResponse struct {
	Success     bool               `json:"success"`
	ErrorCode   string             `json:"errorCode,omitempty"`
	Facts       *ExecutorHostFacts `json:"facts,omitempty"`
	State       string             `json:"state,omitempty"`
	IPv4        string             `json:"ipv4,omitempty"`
	Reason      string             `json:"reason,omitempty"`
	SSHHostKey  string             `json:"sshHostKey,omitempty"`
	DataPresent bool               `json:"dataPresent"`
	Autostart   bool               `json:"autostart,omitempty"`
	Snapshots   []SnapshotInfo     `json:"snapshots,omitempty"`
	Stats       *DomainStats       `json:"stats,omitempty"`
	Backups     []BackupInfo       `json:"backups,omitempty"`
	VNCDisplay  string             `json:"vncDisplay,omitempty"`
}

func executorErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrNATForwarding):
		return "nat_forwarding"
	case errors.Is(err, ErrNoCapacity):
		return "capacity"
	case errors.Is(err, ErrCloudInitMedia):
		return "cloud_init_media"
	case errors.Is(err, ErrDomainDefinition):
		return "domain_definition"
	case errors.Is(err, ErrDomainStart):
		return "domain_start"
	case errors.Is(err, ErrNetworkDefinitionConflict):
		return "network_definition_conflict"
	case errors.Is(err, ErrNetworkRouteConflict):
		return "network_route_conflict"
	case errors.Is(err, ErrNetworkInterfaceConflict):
		return "network_interface_conflict"
	case errors.Is(err, ErrNetworkBridgeConflict):
		return "network_bridge_conflict"
	case errors.Is(err, ErrOtherNetworkConflict):
		return "other_network_conflict"
	case errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, ErrInvalidInput):
		return "invalid_input"
	case errors.Is(err, ErrImageChecksum):
		return "image_checksum"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, ErrUnavailable):
		return "unavailable"
	default:
		return "executor_unavailable"
	}
}

func executorErrorFromCode(code string) error {
	switch code {
	case "nat_forwarding":
		return ErrNATForwarding
	case "capacity":
		return ErrNoCapacity
	case "cloud_init_media":
		return ErrCloudInitMedia
	case "domain_definition":
		return ErrDomainDefinition
	case "domain_start":
		return ErrDomainStart
	case "network_definition_conflict":
		return ErrNetworkDefinitionConflict
	case "network_route_conflict":
		return ErrNetworkRouteConflict
	case "network_interface_conflict":
		return ErrNetworkInterfaceConflict
	case "network_bridge_conflict":
		return ErrNetworkBridgeConflict
	case "other_network_conflict":
		return ErrOtherNetworkConflict
	case "conflict":
		return ErrConflict
	case "invalid_input":
		return ErrInvalidInput
	case "image_checksum":
		return ErrImageChecksum
	case "timeout":
		return context.DeadlineExceeded
	case "cancelled":
		return context.Canceled
	case "unavailable":
		return ErrUnavailable
	default:
		return ErrExecutorUnavailable
	}
}

type Executor interface {
	Call(context.Context, ExecutorRequest) (ExecutorResponse, error)
}

// ConsoleExecutor exposes only the per-instance serial stream. It is kept
// separate from Executor so non-Linux executors fail closed unless they
// explicitly implement this capability.
type ConsoleExecutor interface {
	OpenConsole(context.Context, string) (io.ReadWriteCloser, error)
}

func (r ExecutorRequest) Validate() error {
	if r.Egress != nil && r.Operation != ExecutorSetEgress {
		return ErrInvalidInput
	}
	switch r.Operation {
	case ExecutorSetEgress:
		id, err := uuid.Parse(r.InstanceID)
		if err != nil || id.String() != r.InstanceID || r.Network == nil || r.Network.Validate() != nil || r.Instance != nil || r.ImageID != "" || r.Egress == nil || r.Egress.Validate() != nil {
			return ErrInvalidInput
		}
	case ExecutorProbe:
		if r.Network != nil || r.Instance != nil || r.InstanceID != "" || r.ImageID != "" {
			return ErrInvalidInput
		}
	case ExecutorImportImage:
		if r.Network != nil || r.Instance != nil || r.InstanceID != "" || r.ImageID != UbuntuMinimalImageID {
			return ErrInvalidInput
		}
	case ExecutorEnsureNetwork:
		if r.Network == nil || r.Instance != nil || r.InstanceID != "" || r.ImageID != "" || r.Network.Validate() != nil {
			return ErrInvalidInput
		}
	case ExecutorProvision:
		if r.Network != nil || r.Instance == nil || r.InstanceID != "" || r.ImageID != "" || r.Instance.Validate() != nil {
			return ErrInvalidInput
		}
	case ExecutorRetainInstance, ExecutorPurgeInstance, ExecutorReleaseDHCPReservation:
		id, err := uuid.Parse(r.InstanceID)
		if err != nil || id.String() != r.InstanceID || r.Network == nil || r.Network.Validate() != nil || r.Instance != nil || r.ImageID != "" {
			return ErrInvalidInput
		}
	case ExecutorInspect, ExecutorStart, ExecutorStop, ExecutorForceStop, ExecutorSealSeed, ExecutorOpenConsole, ExecutorSnapshotList, ExecutorDomainStats, ExecutorBackupList, ExecutorVNCDisplay:
		id, err := uuid.Parse(r.InstanceID)
		if err != nil || id.String() != r.InstanceID || r.Network != nil || r.Instance != nil || r.ImageID != "" {
			return ErrInvalidInput
		}
	case ExecutorResize:
		id, err := uuid.Parse(r.InstanceID)
		if err != nil || id.String() != r.InstanceID || r.Resize == nil || r.Network != nil || r.Instance != nil || r.ImageID != "" {
			return ErrInvalidInput
		}
		if (r.Resize.VCPU > MaxVCPU) || (r.Resize.MemoryBytes > 0 && (r.Resize.MemoryBytes < MinGuestMemory || r.Resize.MemoryBytes%MiB != 0)) || (r.Resize.SystemDiskBytes > 0 && (r.Resize.SystemDiskBytes < MinSystemDisk || r.Resize.SystemDiskBytes > MaxDiskSize || r.Resize.SystemDiskBytes%MiB != 0)) {
			return ErrInvalidInput
		}
	case ExecutorBackupCreate, ExecutorBackupDelete:
		id, err := uuid.Parse(r.InstanceID)
		if err != nil || id.String() != r.InstanceID || !validSnapshotName(r.BackupName) || r.Network != nil || r.Instance != nil || r.ImageID != "" {
			return ErrInvalidInput
		}
	case ExecutorMedia:
		id, err := uuid.Parse(r.InstanceID)
		if err != nil || id.String() != r.InstanceID || r.Media == nil || (r.Media.Action != "eject" && r.Media.Action != "insert") {
			return ErrInvalidInput
		}
		if r.Media.Action == "insert" && (!validSnapshotName(strings.TrimSuffix(r.Media.ISOName, ".iso")) || !strings.HasSuffix(r.Media.ISOName, ".iso")) {
			return ErrInvalidInput
		}
	case ExecutorAutostart:
		id, err := uuid.Parse(r.InstanceID)
		if err != nil || id.String() != r.InstanceID || r.Autostart == nil || r.Network != nil || r.Instance != nil || r.ImageID != "" {
			return ErrInvalidInput
		}
	case ExecutorSnapshotCreate, ExecutorSnapshotRevert, ExecutorSnapshotDelete:
		id, err := uuid.Parse(r.InstanceID)
		if err != nil || id.String() != r.InstanceID || !validSnapshotName(r.SnapshotName) || len(r.SnapshotNote) > 256 || r.Network != nil || r.Instance != nil || r.ImageID != "" {
			return ErrInvalidInput
		}
	default:
		return ErrInvalidInput
	}
	return nil
}

func validSnapshotName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for i, ch := range name {
		ok := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || (i > 0 && (ch == '.' || ch == '_' || ch == '-'))
		if !ok {
			return false
		}
	}
	return true
}

func validSerialConsolePath(path string) bool {
	if !strings.HasPrefix(path, "/dev/pts/") {
		return false
	}
	index := strings.TrimPrefix(path, "/dev/pts/")
	if index == "" {
		return false
	}
	for _, digit := range index {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func managedInstanceFileAllowed(directory, name string) bool {
	if directory == "disks" {
		return name == "system.qcow2" || len(name) == 13 && strings.HasPrefix(name, "data-") && strings.HasSuffix(name, ".qcow2") && name[5:7] >= "01" && name[5:7] <= "08"
	}
	if directory == "seed" {
		return name == "user-data" || name == "meta-data" || name == "network-config" || name == "seed.iso" || name == "seed.iso.next"
	}
	return false
}

func managedInstanceFileOwnerAllowed(directory, name string, ownerUID, qemuUID uint32) bool {
	if ownerUID == 0 {
		return true
	}
	// libvirt's DAC security driver may transfer the immutable cloud-init ISO
	// to its dedicated QEMU service account when a domain is defined. It is the
	// only managed file that may be owned by that account; disks and seed
	// configuration must remain root-owned.
	return directory == "seed" && name == "seed.iso" && qemuUID != 0 && ownerUID == qemuUID
}

func (p ProvisionSpec) Validate() error {
	id, err := uuid.Parse(p.InstanceID)
	if err != nil || id.String() != p.InstanceID {
		return fmt.Errorf("%w: instance identifier must be a UUID", ErrInvalidInput)
	}
	request := CreateRequest{UserID: "executor-validation", IdempotencyKey: "executor-request-0001", Name: p.Name,
		ImageID: p.ImageID, VCPU: p.VCPU, MemoryBytes: p.MemoryBytes, SystemDiskBytes: p.SystemDiskSize,
		DataDisks: p.DataDisks, NetworkID: p.Network.ID, IPv4: p.IPv4, CredentialID: "server-managed",
		Username: p.Username}
	if err := request.Validate(); err != nil {
		return err
	}
	if err := p.Network.Validate(); err != nil {
		return err
	}
	address, err := netip.ParseAddr(strings.TrimSpace(p.IPv4))
	start, startErr := netip.ParseAddr(p.Network.PoolStart)
	end, endErr := netip.ParseAddr(p.Network.PoolEnd)
	if err != nil || startErr != nil || endErr != nil || address.Compare(start) < 0 || address.Compare(end) > 0 || address.String() == p.Network.Gateway {
		return fmt.Errorf("%w: virtual machine address is outside the reserved network pool", ErrInvalidInput)
	}
	key, _, _, rest, keyErr := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(p.AuthorizedKey)))
	if keyErr != nil || key == nil || len(strings.TrimSpace(string(rest))) != 0 {
		return fmt.Errorf("%w: exactly one valid SSH public key is required", ErrInvalidInput)
	}
	hostSigner, hostErr := ssh.ParsePrivateKey([]byte(strings.TrimSpace(p.SSHHostPrivateKey)))
	if hostErr != nil || hostSigner == nil || hostSigner.PublicKey().Type() != "ssh-ed25519" {
		return fmt.Errorf("%w: generated Ed25519 host key is required", ErrInvalidInput)
	}
	return nil
}
