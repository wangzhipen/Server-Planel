//go:build linux

package vmlab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

type CommandRunner interface {
	Run(context.Context, string, ...string) (string, error)
}

type localCommandRunner struct{}

func (localCommandRunner) Run(ctx context.Context, binary string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, binary, args...)
	command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C", "LC_ALL=C"}
	output := &boundedCommandOutput{limit: 1 << 20}
	command.Stdout, command.Stderr = output, output
	if err := command.Run(); err != nil {
		return output.String(), err
	}
	return output.String(), nil
}

type boundedCommandOutput struct {
	value strings.Builder
	limit int
}

func (b *boundedCommandOutput) Write(data []byte) (int, error) {
	original := len(data)
	remaining := b.limit - b.value.Len()
	if remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = b.value.Write(data)
	}
	return original, nil
}
func (b *boundedCommandOutput) String() string { return b.value.String() }

// LibvirtBackend implements the closed VM executor operations. The command
// paths, operation names and all host storage paths are fixed by the service;
// requests cannot choose an executable, host path, or XML document.
type LibvirtBackend struct {
	DataRoot string
	Runner   CommandRunner
	importMu sync.Mutex
}

func NewLibvirtBackend(dataRoot string, runner CommandRunner) *LibvirtBackend {
	if runner == nil {
		runner = localCommandRunner{}
	}
	return &LibvirtBackend{DataRoot: filepath.Clean(dataRoot), Runner: runner}
}

const (
	virshPath    = "/usr/bin/virsh"
	qemuImgPath  = "/usr/bin/qemu-img"
	cloudISOPath = "/usr/bin/genisoimage"
	ipPath       = "/usr/sbin/ip"
	sysctlPath   = "/usr/sbin/sysctl"
	libvirtURI   = "qemu:///system"
)

type libvirtDHCPHost struct {
	MAC  string `xml:"mac,attr"`
	Name string `xml:"name,attr"`
	IP   string `xml:"ip,attr"`
}

type libvirtDHCPNetwork struct {
	XMLName xml.Name `xml:"network"`
	Name    string   `xml:"name"`
	IP      struct {
		Hosts []libvirtDHCPHost `xml:"dhcp>host"`
	} `xml:"ip"`
}

var ErrDomainNotFound = errors.New("managed virtual machine domain does not exist")

func (b *LibvirtBackend) Probe(ctx context.Context) (ExecutorHostFacts, error) {
	facts := ExecutorHostFacts{CPUCount: uint32(runtime.NumCPU())}
	if _, err := os.Stat("/dev/kvm"); err == nil {
		if info, statErr := os.Stat("/dev/kvm"); statErr == nil && info.Mode()&os.ModeDevice != 0 && info.Mode()&os.ModeCharDevice != 0 {
			facts.KVMAvailable = true
		}
	}
	if isExecutable(virshPath) {
		if _, err := b.runVirsh(ctx, "list", "--all", "--name"); err == nil {
			facts.LibvirtAvailable = true
		}
	}
	facts.QEMUImageAvailable = isExecutable(qemuImgPath)
	facts.CloudInitAvailable = cloudInitToolsAvailable(isExecutable)
	_, qemuGroupErr := qemuGroupID()
	facts.QEMUGroupAvailable = qemuGroupErr == nil
	if info, err := readMemoryInfo(); err == nil {
		facts.MemoryTotalBytes, facts.MemoryAvailable = info["MemTotal"], info["MemAvailable"]
	}
	if _, err := os.Stat(b.DataRoot); err == nil {
		var stat syscall.Statfs_t
		if syscall.Statfs(b.DataRoot, &stat) == nil {
			facts.DiskTotalBytes = uint64(stat.Blocks) * uint64(stat.Bsize)
			facts.DataFree = uint64(stat.Bavail) * uint64(stat.Bsize)
		}
	}
	switch {
	case !facts.KVMAvailable:
		facts.Reason = "KVM device is unavailable"
	case !facts.LibvirtAvailable:
		facts.Reason = "libvirt system service is unavailable"
	case !facts.QEMUImageAvailable:
		facts.Reason = "qemu-img is unavailable"
	case !facts.CloudInitAvailable:
		facts.Reason = "cloud-init seed ISO tools are unavailable"
	case !facts.QEMUGroupAvailable:
		facts.Reason = "libvirt QEMU service group is unavailable"
	case facts.CPUCount == 0 || facts.MemoryAvailable == 0 || facts.DataFree == 0:
		facts.Reason = "host resource measurements are unavailable"
	default:
		facts.Reason = ""
	}
	return facts, nil
}

func (b *LibvirtBackend) ImportImage(ctx context.Context, id string) error {
	b.importMu.Lock()
	defer b.importMu.Unlock()
	var image Image
	found := false
	for _, approved := range OfficialImages() {
		if approved.ID == id {
			image, found = approved, true
			break
		}
	}
	if !found || image.Validate() != nil {
		return ErrInvalidInput
	}
	if err := b.ensureVMDataRoot(); err != nil {
		return err
	}
	destination := filepath.Join(b.DataRoot, "images", image.ID+".qcow2")
	if _, err := os.Lstat(destination); err == nil {
		verified, verifyErr := verifyImageFile(destination, image.SHA256)
		if verifyErr == nil && verified && isImportedReadOnlyBase(destination) && b.verifyQcow2(ctx, destination, 1, "") == nil {
			return nil
		}
		return ErrConflict
	} else if !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	source := filepath.Join(b.DataRoot, "downloads", image.ID+".qcow2.part")
	fd, err := syscall.Open(source, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ErrUnavailable
	}
	input := os.NewFile(uintptr(fd), "verified-image-download")
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxApprovedImageBytes {
		return ErrInvalidInput
	}
	if err := checkImageDownloadSpace(b.DataRoot, uint64(info.Size()), GiB); err != nil {
		return err
	}
	stage := filepath.Join(b.DataRoot, "tmp", image.ID+".qcow2.import")
	defer os.Remove(stage)
	stageFD, err := syscall.Open(stage, syscall.O_CREAT|syscall.O_TRUNC|syscall.O_WRONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return ErrUnavailable
	}
	output := os.NewFile(uintptr(stageFD), "protected-image-import")
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(output, hasher), io.LimitReader(input, maxApprovedImageBytes+1))
	if copyErr != nil || written <= 0 || written > maxApprovedImageBytes || hex.EncodeToString(hasher.Sum(nil)) != image.SHA256 {
		_ = output.Close()
		return ErrImageChecksum
	}
	if err := output.Sync(); err != nil {
		_ = output.Close()
		return ErrUnavailable
	}
	if err := output.Close(); err != nil {
		return ErrUnavailable
	}
	if err := verifyQcow2Magic(stage); err != nil || b.verifyQcow2(ctx, stage, 1, "") != nil {
		return ErrImageFormat
	}
	if err := os.Chown(stage, 0, 0); err != nil {
		return ErrUnavailable
	}
	if err := os.Chmod(stage, 0444); err != nil {
		return ErrUnavailable
	}
	if err := os.Link(stage, destination); err != nil {
		return ErrConflict
	}
	verified, verifyErr := verifyImageFile(destination, image.SHA256)
	if verifyErr != nil || !verified || b.verifyQcow2(ctx, destination, 1, "") != nil {
		return ErrImageFormat
	}
	return nil
}

func (b *LibvirtBackend) EnsureNetwork(ctx context.Context, network NetworkSpec) error {
	if err := network.Validate(); err != nil {
		return err
	}
	if err := b.requireNATForwarding(ctx); err != nil {
		return err
	}
	if err := b.requireRuntime(ctx); err != nil {
		return err
	}
	name := networkDomainName(network.ID)
	listed, err := b.runVirsh(ctx, "net-list", "--all", "--name")
	if err != nil {
		return ErrExecutorUnavailable
	}
	if containsLine(listed, name) {
		actual, err := b.runVirsh(ctx, "net-dumpxml", name)
		if err != nil || !networkXMLMatches(actual, network, name) {
			return ErrNetworkDefinitionConflict
		}
		state, err := b.runVirsh(ctx, "net-info", name)
		if err != nil {
			return ErrExecutorUnavailable
		}
		active, err := parseLibvirtNetworkActive(state)
		if err != nil {
			return ErrExecutorUnavailable
		}
		bridge := ""
		if active {
			bridge = networkBridgeName(name)
		}
		if err := b.ensureNoRouteOverlap(ctx, network, bridge); err != nil {
			return err
		}
		if err := b.ensureNoOtherLibvirtNetworkOverlap(ctx, network, name); err != nil {
			return err
		}
		if bridge == "" {
			if _, err := b.runVirsh(ctx, "net-start", name); err != nil {
				return ErrExecutorUnavailable
			}
		}
		_, err = b.runVirsh(ctx, "net-autostart", name)
		return commandFailure(err)
	}
	if err := b.ensureNoRouteOverlap(ctx, network, ""); err != nil {
		return err
	}
	if err := b.ensureNoOtherLibvirtNetworkOverlap(ctx, network, ""); err != nil {
		return err
	}
	if err := b.ensureVMDataRoot(); err != nil {
		return err
	}
	path := filepath.Join(b.DataRoot, "tmp", networkFileName(network.ID))
	if err := writeManagedFile(path, []byte(networkXML(network, name)), 0600); err != nil {
		return err
	}
	defer os.Remove(path)
	if _, err := b.runVirsh(ctx, "net-define", path); err != nil {
		return ErrExecutorUnavailable
	}
	if _, err := b.runVirsh(ctx, "net-autostart", name); err != nil {
		return ErrExecutorUnavailable
	}
	if _, err := b.runVirsh(ctx, "net-start", name); err != nil {
		// A network created but not started remains an explicitly visible
		// incomplete resource. A retry reconciles this exact Panel-owned XML.
		return ErrExecutorUnavailable
	}
	return nil
}

func (b *LibvirtBackend) Provision(ctx context.Context, spec ProvisionSpec) (ExecutorResponse, error) {
	if err := spec.Validate(); err != nil {
		return ExecutorResponse{}, err
	}
	hostSigner, err := ssh.ParsePrivateKey([]byte(spec.SSHHostPrivateKey))
	if err != nil || hostSigner.PublicKey().Type() != "ssh-ed25519" {
		return ExecutorResponse{}, ErrInvalidInput
	}
	hostPublicKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostSigner.PublicKey())))
	facts, err := b.Probe(ctx)
	if err != nil || !facts.KVMAvailable || !facts.LibvirtAvailable || !facts.QEMUImageAvailable || !facts.CloudInitAvailable || !facts.QEMUGroupAvailable {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	resources, err := (CreateRequest{UserID: "executor-validation", IdempotencyKey: "executor-request-0001", Name: spec.Name,
		ImageID: spec.ImageID, VCPU: spec.VCPU, MemoryBytes: spec.MemoryBytes, SystemDiskBytes: spec.SystemDiskSize,
		DataDisks: spec.DataDisks, NetworkID: spec.Network.ID, CredentialID: "server-managed", Username: spec.Username}).Resources()
	if err != nil {
		return ExecutorResponse{}, err
	}
	// Query the machine type before creating any network, disk, DHCP, or domain
	// resources. QEMU machine names vary across host releases; the default
	// machine reported by libvirt is the compatible choice for this executor.
	machine, err := b.domainMachine(ctx)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if resources.CPUs > facts.CPUCount || facts.MemoryAvailable < resources.MemoryBytes+(1<<30) || facts.DataFree < resources.DiskBytes+(2<<30) {
		return ExecutorResponse{}, ErrNoCapacity
	}
	if err := b.ensureVMDataRoot(); err != nil {
		return ExecutorResponse{}, err
	}
	if err := b.EnsureNetwork(ctx, spec.Network); err != nil {
		return ExecutorResponse{}, err
	}
	instanceID := strings.ToLower(spec.InstanceID)
	domain := domainName(instanceID)
	if response, err := b.inspectDomain(ctx, instanceID); err == nil {
		if response.State == "running" {
			response.SSHHostKey = hostPublicKey
			return response, nil
		}
		response, startErr := b.Start(ctx, instanceID)
		response.SSHHostKey = hostPublicKey
		return response, startErr
	} else if !errors.Is(err, ErrDomainNotFound) {
		return ExecutorResponse{}, err
	}
	baseImage, err := b.approvedImagePath(spec.ImageID)
	if err != nil {
		return ExecutorResponse{}, err
	}
	instanceRoot := filepath.Join(b.DataRoot, "instances", instanceID)
	diskDir := filepath.Join(instanceRoot, "disks")
	seedDir := filepath.Join(instanceRoot, "seed")
	if err := os.Mkdir(instanceRoot, 0700); err != nil {
		// An existing directory without a matching libvirt domain is treated as
		// an orphan. Never reuse or clean it implicitly on a retry.
		return ExecutorResponse{}, ErrConflict
	}
	if err := os.Chmod(instanceRoot, 0711); err != nil {
		return ExecutorResponse{}, ErrUnavailable
	}
	if err := os.Mkdir(diskDir, 0700); err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	if err := os.Mkdir(seedDir, 0700); err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	if err := setQEMUAccess(diskDir, 0750); err != nil {
		return ExecutorResponse{}, err
	}
	if err := setQEMUAccess(seedDir, 0750); err != nil {
		return ExecutorResponse{}, err
	}
	systemDisk := filepath.Join(diskDir, "system.qcow2")
	if _, err := b.Runner.Run(ctx, qemuImgPath, "create", "-f", "qcow2", "-F", "qcow2", "-b", baseImage, systemDisk, strconv.FormatUint(spec.SystemDiskSize, 10)); err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	if err := setQEMUAccess(systemDisk, 0660); err != nil {
		return ExecutorResponse{}, err
	}
	diskPaths := []string{systemDisk}
	for index, disk := range spec.DataDisks {
		label := fmt.Sprintf("data-%02d", index+1)
		path := filepath.Join(diskDir, label+".qcow2")
		if _, err := b.Runner.Run(ctx, qemuImgPath, "create", "-f", "qcow2", path, strconv.FormatUint(disk.SizeBytes, 10)); err != nil {
			return ExecutorResponse{}, ErrExecutorUnavailable
		}
		if err := setQEMUAccess(path, 0660); err != nil {
			return ExecutorResponse{}, err
		}
		diskPaths = append(diskPaths, path)
	}
	if err := b.verifyQcow2(ctx, systemDisk, spec.SystemDiskSize, baseImage); err != nil {
		return ExecutorResponse{}, err
	}
	for index, disk := range spec.DataDisks {
		if err := b.verifyQcow2(ctx, diskPaths[index+1], disk.SizeBytes, ""); err != nil {
			return ExecutorResponse{}, err
		}
	}
	mac := instanceMAC(instanceID)
	if err := b.ensureDHCPReservation(ctx, spec.Network, mac, spec.IPv4, domain); err != nil {
		return ExecutorResponse{}, err
	}
	seedISO := filepath.Join(seedDir, "seed.iso")
	if err := b.writeCloudInit(ctx, spec, seedDir, seedISO); err != nil {
		return ExecutorResponse{}, err
	}
	domainXMLPath := filepath.Join(b.DataRoot, "tmp", "domain-"+strings.ReplaceAll(instanceID, "-", "")+".xml")
	if err := writeManagedFile(domainXMLPath, []byte(domainXML(spec, domain, mac, diskPaths, seedISO, networkDomainName(spec.Network.ID), machine)), 0600); err != nil {
		return ExecutorResponse{}, err
	}
	defer os.Remove(domainXMLPath)
	if _, err := b.runVirsh(ctx, "define", domainXMLPath); err != nil {
		return ExecutorResponse{}, ErrDomainDefinition
	}
	if _, err := b.runVirsh(ctx, "start", domain); err != nil {
		return ExecutorResponse{}, ErrDomainStart
	}
	response, err := b.inspectDomain(ctx, instanceID)
	if err == nil {
		response.SSHHostKey = hostPublicKey
	}
	return response, err
}

func (b *LibvirtBackend) Inspect(ctx context.Context, id string) (ExecutorResponse, error) {
	if !validInstanceUUID(id) {
		return ExecutorResponse{}, ErrInvalidInput
	}
	current, err := b.inspectDomain(ctx, id)
	if errors.Is(err, ErrDomainNotFound) {
		present, pathErr := b.managedInstanceDataPresent(id)
		if pathErr != nil {
			return ExecutorResponse{}, pathErr
		}
		return ExecutorResponse{State: "absent", DataPresent: present}, nil
	}
	if err != nil {
		return ExecutorResponse{}, err
	}
	present, pathErr := b.managedInstanceDataPresent(id)
	if pathErr != nil {
		return ExecutorResponse{}, pathErr
	}
	current.DataPresent = present
	return current, nil
}

// OpenConsole returns only the serial PTY that libvirt assigned to this
// managed domain. No caller-provided path is accepted; the path comes from
// `virsh ttyconsole` and is rechecked as a character device before and after
// opening without following symlinks.
func (b *LibvirtBackend) OpenConsole(ctx context.Context, id string) (io.ReadWriteCloser, error) {
	if !validInstanceUUID(id) {
		return nil, ErrInvalidInput
	}
	state, err := b.inspectDomain(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("%w: serial-console/inspect-domain", ErrExecutorUnavailable)
	}
	if state.State != "running" {
		return nil, ErrConflict
	}
	output, err := b.runVirsh(ctx, "ttyconsole", domainName(id))
	if err != nil {
		return nil, fmt.Errorf("%w: serial-console/resolve-pty", ErrExecutorUnavailable)
	}
	path := strings.TrimSpace(output)
	if !validSerialConsolePath(path) {
		return nil, serialPTYFailure("invalid_libvirt_console")
	}
	file, err := openValidatedSerialPTY(path)
	if err != nil {
		return nil, err
	}
	return file, nil
}

// openValidatedSerialPTY opens only a libvirt-assigned PTY. QEMU owns the
// slave as qemu:tty (normally mode 0620), while the executor intentionally
// lacks CAP_DAC_OVERRIDE. Temporarily transfer ownership of the already-opened
// O_PATH inode to the executor UID, open that exact device, and immediately
// restore the original owner through the opened descriptor. This preserves
// the executor's narrow capability set and never changes the path target.
func openValidatedSerialPTY(path string) (*os.File, error) {
	if !validSerialConsolePath(path) {
		return nil, serialPTYFailure("invalid_path")
	}
	pathFD, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, serialPTYFailure("open_path")
	}
	defer unix.Close(pathFD)
	var before unix.Stat_t
	if err := unix.Fstat(pathFD, &before); err != nil || before.Mode&unix.S_IFMT != unix.S_IFCHR {
		return nil, serialPTYFailure("stat_path")
	}

	ownerChanged := false
	restoreOwner := func() error {
		if !ownerChanged {
			return nil
		}
		if err := unix.Fchownat(pathFD, "", int(before.Uid), int(before.Gid), unix.AT_EMPTY_PATH); err != nil {
			return err
		}
		ownerChanged = false
		return nil
	}
	if before.Uid != uint32(os.Geteuid()) {
		if err := unix.Fchownat(pathFD, "", os.Geteuid(), int(before.Gid), unix.AT_EMPTY_PATH); err != nil {
			return nil, serialPTYFailure("transfer_owner")
		}
		ownerChanged = true
		var transferred unix.Stat_t
		if err := unix.Fstat(pathFD, &transferred); err != nil || transferred.Dev != before.Dev || transferred.Ino != before.Ino || transferred.Uid != uint32(os.Geteuid()) {
			_ = restoreOwner()
			return nil, serialPTYFailure("verify_transferred_owner")
		}
	}

	fd, openErr := unix.Open(path, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if openErr != nil {
		_ = restoreOwner()
		return nil, serialPTYFailure("open_device")
	}
	var opened unix.Stat_t
	if err := unix.Fstat(fd, &opened); err != nil || opened.Mode&unix.S_IFMT != unix.S_IFCHR || opened.Dev != before.Dev || opened.Ino != before.Ino {
		_ = unix.Close(fd)
		_ = restoreOwner()
		return nil, serialPTYFailure("verify_opened_device")
	}
	if ownerChanged {
		if err := unix.Fchown(fd, int(before.Uid), int(before.Gid)); err != nil {
			_ = unix.Close(fd)
			_ = restoreOwner()
			return nil, serialPTYFailure("restore_owner")
		}
		ownerChanged = false
		var restored unix.Stat_t
		if err := unix.Fstat(pathFD, &restored); err != nil || restored.Dev != before.Dev || restored.Ino != before.Ino || restored.Uid != before.Uid || restored.Gid != before.Gid {
			_ = unix.Fchownat(pathFD, "", int(before.Uid), int(before.Gid), unix.AT_EMPTY_PATH)
			_ = unix.Close(fd)
			return nil, serialPTYFailure("verify_restored_owner")
		}
	}
	file := os.NewFile(uintptr(fd), path)
	if file == nil {
		_ = unix.Close(fd)
		return nil, serialPTYFailure("wrap_device")
	}
	return file, nil
}

func serialPTYFailure(stage string) error {
	return fmt.Errorf("%w: serial-pty/%s", ErrExecutorUnavailable, stage)
}

func (b *LibvirtBackend) Start(ctx context.Context, id string) (ExecutorResponse, error) {
	if !validInstanceUUID(id) {
		return ExecutorResponse{}, ErrInvalidInput
	}
	current, err := b.inspectDomain(ctx, id)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if err := b.requireNATForwarding(ctx); err != nil {
		return ExecutorResponse{}, err
	}
	if current.State == "running" {
		return current, nil
	}
	if _, err := b.runVirsh(ctx, "start", domainName(id)); err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	return b.inspectDomain(ctx, id)
}

// Forwarding is a deployment prerequisite. The restricted executor may read
// it but cannot broaden its own system privileges or rewrite host networking.
func (b *LibvirtBackend) requireNATForwarding(ctx context.Context) error {
	value, err := b.Runner.Run(ctx, sysctlPath, "-n", "net.ipv4.ip_forward")
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if err != nil {
		return ErrExecutorUnavailable
	}
	if strings.TrimSpace(value) != "1" {
		return ErrNATForwarding
	}
	return nil
}

func (b *LibvirtBackend) Stop(ctx context.Context, id string) (ExecutorResponse, error) {
	if !validInstanceUUID(id) {
		return ExecutorResponse{}, ErrInvalidInput
	}
	current, err := b.inspectDomain(ctx, id)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if current.State == "shut off" || current.State == "shutoff" {
		current.State = "stopped"
		return current, nil
	}
	if _, err := b.runVirsh(ctx, "shutdown", domainName(id)); err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ExecutorResponse{}, ctx.Err()
		case <-deadline.C:
			return ExecutorResponse{}, context.DeadlineExceeded
		case <-ticker.C:
			current, err = b.inspectDomain(ctx, id)
			if err != nil {
				return ExecutorResponse{}, err
			}
			if current.State == "shut off" || current.State == "shutoff" {
				current.State = "stopped"
				return current, nil
			}
		}
	}
}

// Retain removes only the libvirt definition and its matching DHCP reservation.
// It never removes disks, seeds, or the instance data directory.
func (b *LibvirtBackend) Retain(ctx context.Context, id string, network NetworkSpec) (ExecutorResponse, error) {
	if !validInstanceUUID(id) || network.Validate() != nil {
		return ExecutorResponse{}, ErrInvalidInput
	}
	if err := b.ensureVMDataRoot(); err != nil {
		return ExecutorResponse{}, err
	}
	current, err := b.inspectDomain(ctx, id)
	if err == nil {
		if current.State == "running" {
			current, err = b.Stop(ctx, id)
			if err != nil || !executorStopped(current.State) {
				return ExecutorResponse{}, ErrConflict
			}
		} else if !executorStopped(current.State) {
			return ExecutorResponse{}, ErrConflict
		}
		if _, err := b.runVirsh(ctx, "undefine", domainName(id)); err != nil {
			return ExecutorResponse{}, ErrExecutorUnavailable
		}
	} else if !errors.Is(err, ErrDomainNotFound) {
		return ExecutorResponse{}, err
	}
	if err := b.requireDomainAbsent(ctx, id); err != nil {
		return ExecutorResponse{}, err
	}
	if err := b.clearEgressFor(ctx, network, id); err != nil {
		return ExecutorResponse{}, err
	}
	if err := b.removeDHCPReservation(ctx, network, id); err != nil {
		return ExecutorResponse{}, err
	}
	present, err := b.managedInstanceDataPresent(id)
	if err != nil {
		return ExecutorResponse{}, err
	}
	return ExecutorResponse{State: "retained", DataPresent: present}, nil
}

// ReleaseDHCPReservation reconciles only the per-instance address mapping. It
// refuses to run while the managed domain exists and never stops or undefines it.
func (b *LibvirtBackend) ReleaseDHCPReservation(ctx context.Context, id string, network NetworkSpec) (ExecutorResponse, error) {
	if !validInstanceUUID(id) || network.Validate() != nil {
		return ExecutorResponse{}, ErrInvalidInput
	}
	if err := b.ensureVMDataRoot(); err != nil {
		return ExecutorResponse{}, err
	}
	if err := b.requireDomainAbsent(ctx, id); err != nil {
		return ExecutorResponse{}, err
	}
	if err := b.clearEgressFor(ctx, network, id); err != nil {
		return ExecutorResponse{}, err
	}
	if err := b.removeDHCPReservation(ctx, network, id); err != nil {
		return ExecutorResponse{}, err
	}
	return ExecutorResponse{State: "address-released"}, nil
}

// Purge removes only the exact root-owned directory for a canonical VM UUID,
// after the libvirt definition is verified absent. Unknown names, symlinks,
// special files, or extra files fail closed and leave SQL reservations intact.
func (b *LibvirtBackend) Purge(ctx context.Context, id string, network NetworkSpec) (ExecutorResponse, error) {
	retained, err := b.Retain(ctx, id, network)
	if err != nil {
		return ExecutorResponse{}, err
	}
	if retained.DataPresent {
		if err := b.removeManagedInstanceData(id); err != nil {
			return ExecutorResponse{}, err
		}
	}
	present, err := b.managedInstanceDataPresent(id)
	if err != nil || present {
		return ExecutorResponse{}, ErrUnavailable
	}
	return ExecutorResponse{State: "purged", DataPresent: false}, nil
}

func (b *LibvirtBackend) managedInstanceDataPresent(id string) (bool, error) {
	if !validInstanceUUID(id) || b.ensureVMDataRoot() != nil {
		return false, ErrUnavailable
	}
	root := filepath.Join(b.DataRoot, "instances", strings.ToLower(id))
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	stat, statOK := (*syscall.Stat_t)(nil), false
	if err == nil {
		stat, statOK = info.Sys().(*syscall.Stat_t)
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !statOK || stat.Uid != 0 || info.Mode().Perm()&^os.FileMode(0711) != 0 || info.Mode().Perm()&0700 != 0700 {
		return false, ErrUnavailable
	}
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(root))
	instancesRoot, rootErr := filepath.EvalSymlinks(filepath.Join(b.DataRoot, "instances"))
	resolved, pathErr := filepath.EvalSymlinks(root)
	if err != nil || rootErr != nil || pathErr != nil || filepath.Clean(resolvedParent) != filepath.Clean(instancesRoot) || filepath.Clean(resolved) != filepath.Clean(root) {
		return false, ErrUnavailable
	}
	return true, nil
}

func (b *LibvirtBackend) removeManagedInstanceData(id string) error {
	present, err := b.managedInstanceDataPresent(id)
	if err != nil || !present {
		return err
	}
	root := filepath.Join(b.DataRoot, "instances", strings.ToLower(id))
	entries, err := os.ReadDir(root)
	if err != nil {
		return ErrUnavailable
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != "disks" && name != "seed" {
			return ErrConflict
		}
		directory := filepath.Join(root, name)
		info, statErr := os.Lstat(directory)
		stat, statOK := (*syscall.Stat_t)(nil), false
		if statErr == nil {
			stat, statOK = info.Sys().(*syscall.Stat_t)
		}
		if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !statOK || stat.Uid != 0 {
			return ErrConflict
		}
		files, readErr := os.ReadDir(directory)
		if readErr != nil {
			return ErrUnavailable
		}
		for _, file := range files {
			fileName := file.Name()
			if !managedInstanceFileAllowed(name, fileName) || file.IsDir() {
				return ErrConflict
			}
			filePath := filepath.Join(directory, fileName)
			fileInfo, fileErr := os.Lstat(filePath)
			fileStat, fileStatOK := (*syscall.Stat_t)(nil), false
			if fileErr == nil {
				fileStat, fileStatOK = fileInfo.Sys().(*syscall.Stat_t)
			}
			if fileErr != nil || !fileInfo.Mode().IsRegular() || fileInfo.Mode()&os.ModeSymlink != 0 || !fileStatOK {
				return ErrConflict
			}
			qemuUID := uint32(0)
			if fileStat.Uid != 0 && name == "seed" && fileName == "seed.iso" {
				qemuUID, _ = qemuUserID()
			}
			if !managedInstanceFileOwnerAllowed(name, fileName, fileStat.Uid, qemuUID) {
				return ErrConflict
			}
		}
	}
	// Paths have all been checked above and consist only of the two managed
	// subdirectories and their allowlisted regular files.
	for _, directoryName := range []string{"disks", "seed"} {
		directory := filepath.Join(root, directoryName)
		files, readErr := os.ReadDir(directory)
		if errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return ErrUnavailable
		}
		for _, file := range files {
			if err := os.Remove(filepath.Join(directory, file.Name())); err != nil {
				return ErrUnavailable
			}
		}
		if err := os.Remove(directory); err != nil {
			return ErrUnavailable
		}
	}
	if err := os.Remove(root); err != nil {
		return ErrUnavailable
	}
	return nil
}

// SealSeed replaces bootstrap NoCloud media with a minimal, credential-free
// seed that preserves the instance ID across reboots. The guest must not fall
// back to the generic "nocloud" ID, which would rerun first-boot key handling.
func (b *LibvirtBackend) SealSeed(ctx context.Context, id string) error {
	if !validInstanceUUID(id) {
		return ErrInvalidInput
	}
	if err := b.requireRuntime(ctx); err != nil {
		return err
	}
	current, err := b.inspectDomain(ctx, id)
	if err != nil || current.State != "running" {
		return ErrConflict
	}
	domain := domainName(id)
	instanceRoot := filepath.Join(b.DataRoot, "instances", strings.ToLower(id))
	seedDir := filepath.Join(instanceRoot, "seed")
	seedISO := filepath.Join(seedDir, "seed.iso")
	liveXML, err := b.runVirsh(ctx, "dumpxml", domain)
	if err != nil {
		return ErrExecutorUnavailable
	}
	liveAttached := verifySeedMedia(liveXML, strings.ToLower(id), seedISO, true) == nil
	liveDetached := verifySeedMedia(liveXML, strings.ToLower(id), seedISO, false) == nil
	if !liveAttached && !liveDetached {
		return ErrConflict
	}
	inactiveXML, err := b.runVirsh(ctx, "dumpxml", domain, "--inactive")
	if err != nil {
		return ErrExecutorUnavailable
	}
	configAttached := verifySeedMedia(inactiveXML, strings.ToLower(id), seedISO, true) == nil
	configDetached := verifySeedMedia(inactiveXML, strings.ToLower(id), seedISO, false) == nil
	if !configAttached && !configDetached {
		return ErrConflict
	}
	if liveAttached || configAttached {
		if _, err = b.runVirsh(ctx, "change-media", domain, "sda", "--eject", "--live", "--config"); err != nil {
			return ErrExecutorUnavailable
		}
	}
	for _, args := range [][]string{{"dumpxml", domain}, {"dumpxml", domain, "--inactive"}} {
		actual, dumpErr := b.runVirsh(ctx, args...)
		if dumpErr != nil || verifySeedMedia(actual, strings.ToLower(id), seedISO, false) != nil {
			return ErrExecutorUnavailable
		}
	}
	dirInfo, err := os.Lstat(seedDir)
	dirStat, dirStatOK := (*syscall.Stat_t)(nil), false
	if err == nil {
		dirStat, dirStatOK = dirInfo.Sys().(*syscall.Stat_t)
	}
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 || !dirStatOK || dirStat.Uid != 0 || os.Chown(seedDir, 0, 0) != nil || os.Chmod(seedDir, 0700) != nil {
		return ErrUnavailable
	}
	if err := b.writePersistentSeedISO(ctx, seedDir, seedISO); err != nil {
		return err
	}
	if err := sealSeedMaterial(seedDir); err != nil {
		return err
	}
	if _, err := b.runVirsh(ctx, "change-media", domain, "sda", "--source", seedISO, "--insert", "--live", "--config"); err != nil {
		return ErrExecutorUnavailable
	}
	for _, args := range [][]string{{"dumpxml", domain}, {"dumpxml", domain, "--inactive"}} {
		actual, dumpErr := b.runVirsh(ctx, args...)
		if dumpErr != nil || verifySeedMedia(actual, strings.ToLower(id), seedISO, true) != nil {
			return ErrExecutorUnavailable
		}
	}
	return nil
}

func (b *LibvirtBackend) writePersistentSeedISO(ctx context.Context, seedDir, seedISO string) error {
	if b == nil || b.Runner == nil || !filepath.IsAbs(seedISO) || filepath.Dir(seedISO) != seedDir {
		return ErrUnavailable
	}
	metaData := filepath.Join(seedDir, "meta-data")
	networkConfig := filepath.Join(seedDir, "network-config")
	for _, source := range []string{metaData, networkConfig} {
		if err := b.checkManagedPath(source); err != nil {
			return ErrUnavailable
		}
	}
	userData := filepath.Join(seedDir, "user-data")
	if info, err := os.Lstat(userData); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return ErrConflict
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	} else if err := b.checkManagedOutputPath(userData); err != nil {
		return ErrUnavailable
	}
	if err := writeManagedFile(userData, persistentSeedUserData(), 0600); err != nil {
		return err
	}
	nextISO := seedISO + ".next"
	if info, err := os.Lstat(nextISO); err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || !ok || stat.Uid != 0 {
			return ErrConflict
		}
		if err := os.Remove(nextISO); err != nil {
			return ErrUnavailable
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	if err := b.checkManagedOutputPath(nextISO); err != nil {
		return err
	}
	if _, err := b.Runner.Run(ctx, cloudISOPath, noCloudISOGeneratorArgs(seedDir, nextISO)...); err != nil {
		_ = removeRootOwnedRegularFile(nextISO)
		return ErrCloudInitMedia
	}
	if err := b.checkManagedPath(nextISO); err != nil {
		_ = removeRootOwnedRegularFile(nextISO)
		return ErrCloudInitMedia
	}
	info, err := os.Stat(nextISO)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 16*2048 {
		_ = removeRootOwnedRegularFile(nextISO)
		return ErrCloudInitMedia
	}
	if info, err := os.Lstat(seedISO); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			_ = removeRootOwnedRegularFile(nextISO)
			return ErrConflict
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		_ = removeRootOwnedRegularFile(nextISO)
		return ErrUnavailable
	}
	if err := os.Rename(nextISO, seedISO); err != nil {
		_ = removeRootOwnedRegularFile(nextISO)
		return ErrCloudInitMedia
	}
	if err := b.checkManagedPath(seedISO); err != nil {
		return ErrCloudInitMedia
	}
	return nil
}

func removeRootOwnedRegularFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	stat, ok := (*syscall.Stat_t)(nil), false
	if err == nil {
		stat, ok = info.Sys().(*syscall.Stat_t)
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || !ok || stat.Uid != 0 {
		return ErrConflict
	}
	if err := os.Remove(path); err != nil {
		return ErrUnavailable
	}
	return nil
}

func sealSeedMaterial(seedDir string) error {
	directory, err := os.Lstat(seedDir)
	if err != nil || !directory.IsDir() || directory.Mode()&os.ModeSymlink != 0 {
		return ErrUnavailable
	}
	directoryStat, ok := directory.Sys().(*syscall.Stat_t)
	if !ok || directoryStat.Uid != 0 || os.Chmod(seedDir, 0700) != nil {
		return ErrUnavailable
	}
	entries, err := os.ReadDir(seedDir)
	if err != nil {
		return ErrUnavailable
	}
	allowed := map[string]bool{"user-data": true, "meta-data": true, "network-config": true, "seed.iso": true, "seed.iso.next": true}
	for _, entry := range entries {
		name := entry.Name()
		if !allowed[name] || entry.IsDir() {
			return ErrConflict
		}
		path := filepath.Join(seedDir, name)
		info, statErr := os.Lstat(path)
		stat, statOK := (*syscall.Stat_t)(nil), false
		if statErr == nil {
			stat, statOK = info.Sys().(*syscall.Stat_t)
		}
		if statErr != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || !statOK {
			return ErrUnavailable
		}
		qemuUID := uint32(0)
		if stat.Uid != 0 && name == "seed.iso" {
			qemuUID, _ = qemuUserID()
		}
		if !managedInstanceFileOwnerAllowed("seed", name, stat.Uid, qemuUID) || os.Chown(path, 0, 0) != nil || os.Chmod(path, 0600) != nil {
			return ErrUnavailable
		}
		if name == "user-data" || name == "seed.iso.next" {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return ErrUnavailable
			}
		}
	}
	for _, secret := range []string{"user-data", "seed.iso.next"} {
		if _, err := os.Lstat(filepath.Join(seedDir, secret)); !errors.Is(err, os.ErrNotExist) {
			return ErrUnavailable
		}
	}
	seedISO := filepath.Join(seedDir, "seed.iso")
	if err := setQEMUAccess(seedISO, 0640); err != nil {
		return err
	}
	if err := setQEMUAccess(seedDir, 0711); err != nil {
		return err
	}
	return nil
}

func verifySeedMedia(encoded, expectedUUID, expectedPath string, allowAttached bool) error {
	var domain struct {
		UUID    string `xml:"uuid"`
		Devices struct {
			Disks []struct {
				Device string `xml:"device,attr"`
				Source struct {
					File string `xml:"file,attr"`
				} `xml:"source"`
				Target struct {
					Dev string `xml:"dev,attr"`
				} `xml:"target"`
			} `xml:"disk"`
		} `xml:"devices"`
	}
	if xml.Unmarshal([]byte(encoded), &domain) != nil || !strings.EqualFold(strings.TrimSpace(domain.UUID), expectedUUID) {
		return ErrConflict
	}
	var found bool
	for _, disk := range domain.Devices.Disks {
		if disk.Device != "cdrom" {
			continue
		}
		if found || disk.Target.Dev != "sda" {
			return ErrConflict
		}
		found = true
		if disk.Source.File != "" && filepath.Clean(disk.Source.File) != expectedPath {
			return ErrConflict
		}
		if !allowAttached && disk.Source.File != "" {
			return ErrConflict
		}
		if allowAttached && disk.Source.File != expectedPath {
			return ErrConflict
		}
	}
	if !found {
		return ErrConflict
	}
	return nil
}

func (b *LibvirtBackend) inspectDomain(ctx context.Context, id string) (ExecutorResponse, error) {
	if !validInstanceUUID(id) {
		return ExecutorResponse{}, ErrInvalidInput
	}
	domain := domainName(id)
	actualID, err := b.runVirsh(ctx, "domuuid", domain)
	if err != nil {
		if strings.Contains(strings.ToLower(actualID), "failed to get domain") || strings.Contains(strings.ToLower(actualID), "domain not found") || strings.Contains(strings.ToLower(actualID), "no domain with matching") {
			return ExecutorResponse{}, ErrDomainNotFound
		}
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	parsed, parseErr := uuid.Parse(strings.TrimSpace(actualID))
	expected, expectedErr := uuid.Parse(id)
	if parseErr != nil || expectedErr != nil || parsed != expected {
		return ExecutorResponse{}, ErrConflict
	}
	stateText, err := b.runVirsh(ctx, "domstate", domain)
	if err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	state := strings.ToLower(strings.TrimSpace(stateText))
	if state != "running" && state != "shut off" && state != "shutoff" && state != "paused" && state != "in shutdown" {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	response := ExecutorResponse{State: state}
	if state == "shut off" || state == "shutoff" {
		response.State = "stopped"
	}
	return response, nil
}

func (b *LibvirtBackend) requireDomainAbsent(ctx context.Context, id string) error {
	if _, err := b.inspectDomain(ctx, id); errors.Is(err, ErrDomainNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	return ErrConflict
}

func (b *LibvirtBackend) requireRuntime(ctx context.Context) error {
	facts, err := b.Probe(ctx)
	if err != nil || !facts.KVMAvailable || !facts.LibvirtAvailable || !facts.QEMUImageAvailable || !facts.CloudInitAvailable || !facts.QEMUGroupAvailable || facts.CPUCount == 0 || facts.MemoryAvailable == 0 || facts.DataFree == 0 {
		return ErrExecutorUnavailable
	}
	return b.ensureVMDataRoot()
}

func (b *LibvirtBackend) runVirsh(ctx context.Context, args ...string) (string, error) {
	return b.Runner.Run(ctx, virshPath, append([]string{"-c", libvirtURI}, args...)...)
}

func (b *LibvirtBackend) domainMachine(ctx context.Context) (string, error) {
	output, err := b.runVirsh(ctx, "domcapabilities", "--arch", "x86_64", "--virttype", "kvm")
	if err != nil {
		return "", ErrExecutorUnavailable
	}
	machine, err := parseDomainMachineCapabilities(output)
	if err != nil {
		return "", ErrExecutorUnavailable
	}
	return machine, nil
}

func (b *LibvirtBackend) approvedImagePath(id string) (string, error) {
	var image Image
	found := false
	for _, approved := range OfficialImages() {
		if approved.ID == id {
			image, found = approved, true
			break
		}
	}
	if !found || image.Validate() != nil {
		return "", ErrInvalidInput
	}
	path := filepath.Join(b.DataRoot, "images", image.ID+".qcow2")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || !isImportedReadOnlyBase(path) {
		return "", ErrUnavailable
	}
	verified, err := verifyImageFile(path, image.SHA256)
	if err != nil || !verified {
		return "", ErrImageChecksum
	}
	return path, nil
}

func (b *LibvirtBackend) verifyQcow2(ctx context.Context, path string, size uint64, backing string) error {
	if err := b.checkManagedPath(path); err != nil {
		return err
	}
	out, err := b.Runner.Run(ctx, qemuImgPath, "info", "--output=json", path)
	if err != nil {
		return ErrImageFormat
	}
	var info struct {
		Format      string `json:"format"`
		VirtualSize uint64 `json:"virtual-size"`
		BackingFile string `json:"backing-filename"`
		FullBacking string `json:"full-backing-filename"`
	}
	if json.Unmarshal([]byte(out), &info) != nil || info.Format != "qcow2" || info.VirtualSize < size {
		return ErrImageFormat
	}
	if backing == "" && (info.BackingFile != "" || info.FullBacking != "") {
		return ErrImageFormat
	}
	if backing != "" {
		resolvedBacking, err := filepath.EvalSymlinks(backing)
		if err != nil || filepath.Clean(info.FullBacking) != filepath.Clean(resolvedBacking) && filepath.Clean(info.BackingFile) != filepath.Clean(backing) {
			return ErrImageFormat
		}
	}
	return nil
}

func (b *LibvirtBackend) ensureDHCPReservation(ctx context.Context, network NetworkSpec, mac, address, domain string) error {
	name := networkDomainName(network.ID)
	output, err := b.runVirsh(ctx, "net-dumpxml", name)
	if err != nil {
		return ErrExecutorUnavailable
	}
	var xmlNetwork libvirtDHCPNetwork
	if xml.Unmarshal([]byte(output), &xmlNetwork) != nil || xmlNetwork.Name != name {
		return ErrConflict
	}
	for _, host := range xmlNetwork.IP.Hosts {
		if strings.EqualFold(host.MAC, mac) && host.IP == address {
			return nil
		}
		if strings.EqualFold(host.MAC, mac) || host.IP == address {
			return ErrConflict
		}
	}
	entry := fmt.Sprintf("<host mac='%s' name='%s' ip='%s'/>", mac, domain, address)
	if _, err := b.runVirsh(ctx, "net-update", name, "add-last", "ip-dhcp-host", entry, "--live", "--config"); err != nil {
		return ErrExecutorUnavailable
	}
	return nil
}

// removeDHCPReservation releases only the deterministic lease for a VM whose
// UUID, MAC and libvirt domain name all match the Panel-owned naming scheme.
// It is idempotent so a retry can finish cleanup after a partial delete.
func (b *LibvirtBackend) removeDHCPReservation(ctx context.Context, network NetworkSpec, id string) error {
	if network.Validate() != nil || !validInstanceUUID(id) {
		return ErrInvalidInput
	}
	name := networkDomainName(network.ID)
	state, err := b.runVirsh(ctx, "net-info", name)
	if err != nil {
		return ErrExecutorUnavailable
	}
	active, err := parseLibvirtNetworkActive(state)
	if err != nil {
		return err
	}
	readNetwork := func(inactive bool) (string, error) {
		args := []string{"net-dumpxml", name}
		if inactive {
			args = append(args, "--inactive")
		}
		encoded, err := b.runVirsh(ctx, args...)
		if err != nil || !networkXMLMatches(encoded, network, name) {
			return "", ErrNetworkDefinitionConflict
		}
		return encoded, nil
	}
	configXML, err := readNetwork(true)
	if err != nil {
		return err
	}
	configEntry, configPresent, err := managedDHCPReservation(configXML, network, id)
	if err != nil {
		return err
	}
	type reservationState struct {
		entry   string
		present bool
		flag    string
	}
	states := []reservationState{{entry: configEntry, present: configPresent, flag: "--config"}}
	if active {
		liveXML, err := readNetwork(false)
		if err != nil {
			return err
		}
		liveEntry, livePresent, err := managedDHCPReservation(liveXML, network, id)
		if err != nil {
			return err
		}
		states = append(states, reservationState{entry: liveEntry, present: livePresent, flag: "--live"})
	}
	if !configPresent && (len(states) == 1 || !states[1].present) {
		return nil
	}
	// Combine only identical live/config entries. Divergent state is repaired
	// with separate targeted updates so one side never deletes another IP.
	if len(states) == 2 && states[0].present && states[1].present && states[0].entry == states[1].entry {
		if _, err := b.runVirsh(ctx, "net-update", name, "delete", "ip-dhcp-host", states[0].entry, "--live", "--config"); err != nil {
			return ErrExecutorUnavailable
		}
	} else {
		for _, item := range states {
			if !item.present {
				continue
			}
			if _, err := b.runVirsh(ctx, "net-update", name, "delete", "ip-dhcp-host", item.entry, item.flag); err != nil {
				return ErrExecutorUnavailable
			}
		}
	}
	verify := []bool{true}
	if active {
		verify = append(verify, false)
	}
	for _, inactive := range verify {
		updated, err := readNetwork(inactive)
		if err != nil {
			return err
		}
		_, stillPresent, err := managedDHCPReservation(updated, network, id)
		if err != nil || stillPresent {
			return ErrConflict
		}
	}
	return nil
}

func managedDHCPReservation(encoded string, network NetworkSpec, id string) (string, bool, error) {
	var current libvirtDHCPNetwork
	if !validInstanceUUID(id) || network.Validate() != nil || xml.Unmarshal([]byte(encoded), &current) != nil {
		return "", false, ErrConflict
	}
	expectedMAC, expectedName := instanceMAC(id), domainName(id)
	reservationCount := 0
	entry := ""
	for _, host := range current.IP.Hosts {
		macMatch := strings.EqualFold(host.MAC, expectedMAC)
		nameMatch := host.Name == expectedName
		if !macMatch && !nameMatch {
			continue
		}
		if !macMatch || !nameMatch {
			return "", false, ErrConflict
		}
		address, addressErr := netip.ParseAddr(host.IP)
		prefix, prefixErr := netip.ParsePrefix(network.CIDR)
		poolStart, startErr := netip.ParseAddr(network.PoolStart)
		poolEnd, endErr := netip.ParseAddr(network.PoolEnd)
		if addressErr != nil || prefixErr != nil || startErr != nil || endErr != nil || !address.Is4() || !prefix.Contains(address) || address.Compare(poolStart) < 0 || address.Compare(poolEnd) > 0 {
			return "", false, ErrConflict
		}
		reservationCount++
		entry = fmt.Sprintf("<host mac='%s' name='%s' ip='%s'/>", expectedMAC, expectedName, address.String())
	}
	if reservationCount > 1 {
		return "", false, ErrConflict
	}
	return entry, reservationCount == 1, nil
}

func (b *LibvirtBackend) writeCloudInit(ctx context.Context, spec ProvisionSpec, seedDir, seedISO string) error {
	network, err := netip.ParsePrefix(spec.Network.CIDR)
	if err != nil {
		return ErrInvalidInput
	}
	meta := "instance-id: " + yamlString(spec.InstanceID) + "\nlocal-hostname: " + yamlString(spec.Name) + "\n"
	netConfig := strings.Join([]string{"version: 2", "ethernets:", "  panel0:", "    match:", "      macaddress: " + yamlString(instanceMAC(spec.InstanceID)), "    set-name: panel0", "    addresses:", "      - " + spec.IPv4 + "/" + strconv.Itoa(network.Bits()), "    routes:", "      - to: 0.0.0.0/0", "        via: " + spec.Network.Gateway, "    nameservers:", "      addresses: [" + spec.Network.Gateway + "]", ""}, "\n")
	if err := writeManagedFile(filepath.Join(seedDir, "user-data"), cloudInitUserData(spec), 0600); err != nil {
		return err
	}
	if err := writeManagedFile(filepath.Join(seedDir, "meta-data"), []byte(meta), 0600); err != nil {
		return err
	}
	if err := writeManagedFile(filepath.Join(seedDir, "network-config"), []byte(netConfig), 0600); err != nil {
		return err
	}
	if err := b.checkManagedOutputPath(seedISO); err != nil {
		return ErrCloudInitMedia
	}
	if _, err = b.Runner.Run(ctx, cloudISOPath, noCloudISOGeneratorArgs(seedDir, seedISO)...); err != nil {
		return ErrCloudInitMedia
	}
	if err := b.checkManagedPath(seedISO); err != nil {
		return ErrCloudInitMedia
	}
	seedInfo, err := os.Stat(seedISO)
	if err != nil || !seedInfo.Mode().IsRegular() || seedInfo.Size() < 16*2048 {
		return ErrCloudInitMedia
	}
	for _, name := range []string{"user-data", "meta-data", "network-config", "seed.iso"} {
		if err := setQEMUAccess(filepath.Join(seedDir, name), 0640); err != nil {
			return err
		}
	}
	return nil
}

func cloudInitUserData(spec ProvisionSpec) []byte {
	userData := []string{"#cloud-config", "users:", "  - name: " + yamlString(spec.Username), "    groups: [adm, sudo]", "    shell: /bin/bash", "    sudo: 'ALL=(ALL) NOPASSWD:ALL'", "    lock_passwd: true", "    ssh_authorized_keys:", "      - " + yamlString(spec.AuthorizedKey), "ssh_pwauth: false", "disable_root: true", "ssh_deletekeys: false", "ssh_genkeytypes: []", "package_update: false", "growpart:", "  mode: auto", "  devices: ['/']", "ssh_keys:", "  ed25519_private: |"}
	for _, line := range strings.Split(strings.TrimSpace(spec.SSHHostPrivateKey), "\n") {
		userData = append(userData, "    "+line)
	}
	// Minimal cloud images can ship openssh-server without enabling its unit.
	// Make the management channel explicit before Panel waits for SSH readiness.
	userData = append(userData, "runcmd:", "  - [systemctl, enable, --now, ssh]")
	if len(spec.DataDisks) > 0 {
		userData = append(userData, "disk_setup:")
		for index := range spec.DataDisks {
			device := fmt.Sprintf("/dev/vd%c", 'b'+index)
			userData = append(userData, "  "+device+":", "    table_type: gpt", "    layout: true", "    overwrite: false")
		}
		userData = append(userData, "fs_setup:")
		for index, disk := range spec.DataDisks {
			device := fmt.Sprintf("/dev/vd%c", 'b'+index)
			label := fmt.Sprintf("panel-data-%02d", index+1)
			userData = append(userData, "  - label: "+label, "    filesystem: "+disk.Filesystem, "    device: "+device+"1", "    partition: auto")
		}
		userData = append(userData, "mounts:")
		for index, disk := range spec.DataDisks {
			label := fmt.Sprintf("panel-data-%02d", index+1)
			userData = append(userData, "  - ["+yamlString("LABEL="+label)+", "+yamlString(disk.MountPoint)+", "+yamlString(disk.Filesystem)+", "+yamlString("defaults,nofail")+", '0', '2']")
		}
	}
	return []byte(strings.Join(userData, "\n") + "\n")
}

// persistentSeedUserData keeps the NoCloud instance identity available on
// later boots without retaining the one-time user/host credentials.
func persistentSeedUserData() []byte {
	return []byte("#cloud-config\nssh_deletekeys: false\nssh_genkeytypes: []\n")
}

func parseLibvirtNetworkActive(output string) (bool, error) {
	found := false
	active := false
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "Active") {
			continue
		}
		if found {
			return false, ErrExecutorUnavailable
		}
		fields := strings.Fields(value)
		if len(fields) != 1 {
			return false, ErrExecutorUnavailable
		}
		switch {
		case strings.EqualFold(fields[0], "yes"):
			active = true
		case strings.EqualFold(fields[0], "no"):
			active = false
		default:
			return false, ErrExecutorUnavailable
		}
		found = true
	}
	if !found {
		return false, ErrExecutorUnavailable
	}
	return active, nil
}

func (b *LibvirtBackend) ensureNoRouteOverlap(ctx context.Context, network NetworkSpec, ignoredBridge string) error {
	// CentOS 7 ships iproute2 builds without JSON output support. Use the
	// stable human-readable route format and parse only its destination/device
	// fields so managed-network readiness works on the supported host baseline.
	out, err := b.Runner.Run(ctx, ipPath, "route", "show", "table", "all")
	if err != nil {
		return ErrExecutorUnavailable
	}
	routes, err := parseIPRouteTable(out)
	if err != nil {
		return ErrExecutorUnavailable
	}
	wanted, _ := netip.ParsePrefix(network.CIDR)
	for _, route := range routes {
		if prefixesOverlap(wanted, route.Prefix) {
			if ignoredBridge != "" && route.Device == ignoredBridge && managedBridgeRoute(route, network) {
				continue
			}
			return ErrNetworkRouteConflict
		}
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return ErrExecutorUnavailable
	}
	bridgeAddressVerified := ignoredBridge == ""
	for _, iface := range interfaces {
		addresses, err := iface.Addrs()
		if err != nil {
			return ErrExecutorUnavailable
		}
		if ignoredBridge != "" && iface.Name == ignoredBridge {
			values := make([]string, 0, len(addresses))
			for _, raw := range addresses {
				values = append(values, raw.String())
			}
			if err := validateManagedBridgeAddresses(network, values); err != nil {
				if errors.Is(err, ErrConflict) {
					return ErrNetworkBridgeConflict
				}
				return err
			}
			bridgeAddressVerified = true
			continue
		}
		for _, raw := range addresses {
			if prefix, parseErr := netip.ParsePrefix(raw.String()); parseErr == nil && prefixesOverlap(wanted, prefix) {
				return ErrNetworkInterfaceConflict
			}
		}
	}
	if !bridgeAddressVerified {
		return ErrNetworkBridgeConflict
	}
	return nil
}

type ipRouteEntry struct {
	Kind      string
	Device    string
	Prefix    netip.Prefix
	LocalAddr netip.Addr
}

func parseIPRouteTable(output string) ([]ipRouteEntry, error) {
	knownKinds := map[string]struct{}{
		"anycast": {}, "blackhole": {}, "broadcast": {}, "local": {}, "multicast": {},
		"nat": {}, "prohibit": {}, "throw": {}, "unicast": {}, "unreachable": {},
	}
	var routes []ipRouteEntry
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		kind, destination, offset := "", fields[0], 1
		if _, exists := knownKinds[fields[0]]; exists {
			if len(fields) < 2 {
				return nil, ErrExecutorUnavailable
			}
			kind, destination, offset = fields[0], fields[1], 2
		}
		if destination == "default" {
			continue
		}
		entry := ipRouteEntry{Kind: kind}
		if parsed, err := netip.ParsePrefix(destination); err == nil {
			entry.Prefix = parsed
		} else if address, err := netip.ParseAddr(destination); err == nil {
			entry.LocalAddr = address
			bits := 128
			if address.Is4() {
				bits = 32
			}
			entry.Prefix = netip.PrefixFrom(address, bits)
		} else {
			return nil, ErrExecutorUnavailable
		}
		for index := offset; index+1 < len(fields); index++ {
			if fields[index] == "dev" {
				entry.Device = fields[index+1]
				break
			}
		}
		routes = append(routes, entry)
	}
	return routes, nil
}

func managedBridgeRoute(route ipRouteEntry, network NetworkSpec) bool {
	wanted, err := netip.ParsePrefix(network.CIDR)
	if err != nil {
		return false
	}
	if route.Kind == "" && route.Prefix.Bits() == wanted.Bits() && route.Prefix.Masked() == wanted.Masked() {
		return true
	}
	if route.LocalAddr.IsValid() {
		gateway, gatewayErr := netip.ParseAddr(network.Gateway)
		if gatewayErr == nil && route.Kind == "local" && route.LocalAddr == gateway {
			return true
		}
		if route.Kind == "broadcast" && (route.LocalAddr == wanted.Masked().Addr() || route.LocalAddr == ipv4Broadcast(wanted)) {
			return true
		}
	}
	return false
}

func ipv4Broadcast(prefix netip.Prefix) netip.Addr {
	if !prefix.IsValid() || !prefix.Addr().Is4() {
		return netip.Addr{}
	}
	address := prefix.Masked().Addr().As4()
	value := uint32(address[0])<<24 | uint32(address[1])<<16 | uint32(address[2])<<8 | uint32(address[3])
	hostBits := 32 - prefix.Bits()
	if hostBits == 32 {
		value = ^uint32(0)
	} else if hostBits > 0 {
		value |= (uint32(1) << hostBits) - 1
	}
	return netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)})
}

func validateManagedBridgeAddresses(network NetworkSpec, addresses []string) error {
	wanted, err := netip.ParsePrefix(network.CIDR)
	if err != nil {
		return ErrInvalidInput
	}
	gateway, err := netip.ParseAddr(network.Gateway)
	if err != nil || !gateway.Is4() || !wanted.Contains(gateway) {
		return ErrInvalidInput
	}
	matched := false
	for _, raw := range addresses {
		prefix, parseErr := netip.ParsePrefix(raw)
		if parseErr != nil {
			return ErrExecutorUnavailable
		}
		if !prefixesOverlap(wanted, prefix) {
			continue
		}
		if prefix.Addr() != gateway || prefix.Masked() != wanted.Masked() || prefix.Bits() != wanted.Bits() {
			return ErrConflict
		}
		matched = true
	}
	if !matched {
		return ErrConflict
	}
	return nil
}

func (b *LibvirtBackend) ensureNoOtherLibvirtNetworkOverlap(ctx context.Context, wanted NetworkSpec, ignoredName string) error {
	listed, err := b.runVirsh(ctx, "net-list", "--all", "--name")
	if err != nil {
		return ErrExecutorUnavailable
	}
	wantedPrefix, err := netip.ParsePrefix(wanted.CIDR)
	if err != nil {
		return ErrInvalidInput
	}
	for _, name := range strings.Fields(listed) {
		if name == ignoredName {
			continue
		}
		encoded, dumpErr := b.runVirsh(ctx, "net-dumpxml", name)
		if dumpErr != nil {
			return ErrExecutorUnavailable
		}
		actualName, prefixes, parseErr := libvirtNetworkPrefixes(encoded)
		if parseErr != nil || actualName != name {
			return ErrExecutorUnavailable
		}
		for _, prefix := range prefixes {
			if prefixesOverlap(wantedPrefix, prefix) {
				return ErrOtherNetworkConflict
			}
		}
	}
	return nil
}

func libvirtNetworkPrefixes(encoded string) (string, []netip.Prefix, error) {
	var definition struct {
		Name string `xml:"name"`
		IPs  []struct {
			Address string `xml:"address,attr"`
			Netmask string `xml:"netmask,attr"`
			Prefix  string `xml:"prefix,attr"`
		} `xml:"ip"`
		Routes []struct {
			Address string `xml:"address,attr"`
			Netmask string `xml:"netmask,attr"`
			Prefix  string `xml:"prefix,attr"`
		} `xml:"route"`
	}
	if err := xml.Unmarshal([]byte(encoded), &definition); err != nil || strings.TrimSpace(definition.Name) == "" {
		return "", nil, ErrInvalidInput
	}
	var prefixes []netip.Prefix
	appendPrefix := func(address, mask, bits string) error {
		if address == "" {
			return nil
		}
		parsed, err := netip.ParseAddr(address)
		if err != nil {
			return ErrInvalidInput
		}
		if !parsed.Is4() {
			return nil
		}
		prefixBits := -1
		if bits != "" {
			prefixBits, err = strconv.Atoi(bits)
			if err != nil || prefixBits < 0 || prefixBits > 32 {
				return ErrInvalidInput
			}
		} else if mask != "" {
			maskIP := net.ParseIP(mask).To4()
			if maskIP == nil {
				return ErrInvalidInput
			}
			prefixBits, _ = net.IPMask(maskIP).Size()
			if prefixBits < 0 {
				return ErrInvalidInput
			}
		} else {
			return ErrInvalidInput
		}
		prefixes = append(prefixes, netip.PrefixFrom(parsed, prefixBits).Masked())
		return nil
	}
	for _, item := range definition.IPs {
		if err := appendPrefix(item.Address, item.Netmask, item.Prefix); err != nil {
			return "", nil, err
		}
	}
	for _, item := range definition.Routes {
		if err := appendPrefix(item.Address, item.Netmask, item.Prefix); err != nil {
			return "", nil, err
		}
	}
	return definition.Name, prefixes, nil
}

func (b *LibvirtBackend) ensureVMDataRoot() error {
	if b == nil || b.DataRoot == "" || !filepath.IsAbs(b.DataRoot) || filepath.Clean(b.DataRoot) != b.DataRoot || filepath.Base(b.DataRoot) != "vm-data" {
		return ErrUnavailable
	}
	root, err := filepath.EvalSymlinks(b.DataRoot)
	if err != nil || filepath.Clean(root) != b.DataRoot {
		return ErrUnavailable
	}
	rootInfo, err := os.Lstat(root)
	rootStat, ok := (*syscall.Stat_t)(nil), false
	if err == nil {
		rootStat, ok = rootInfo.Sys().(*syscall.Stat_t)
	}
	if err != nil || !ok || rootStat.Uid != 0 || rootInfo.Mode().Perm()&^os.FileMode(0751) != 0 || rootStat.Gid != uint32(os.Getgid()) {
		return ErrUnavailable
	}
	for _, directory := range []string{"images", "downloads", "instances", "backups", "tmp"} {
		path := filepath.Join(root, directory)
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return ErrUnavailable
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 {
			return ErrUnavailable
		}
		switch directory {
		case "images":
			if stat.Gid != 0 || info.Mode().Perm()&^os.FileMode(0755) != 0 || info.Mode().Perm()&0555 != 0555 {
				return ErrUnavailable
			}
		case "downloads":
			if stat.Gid != uint32(os.Getgid()) || info.Mode().Perm()&^os.FileMode(0770) != 0 || info.Mode().Perm()&0030 != 0030 {
				return ErrUnavailable
			}
		case "instances":
			if stat.Gid != 0 || info.Mode().Perm()&^os.FileMode(0711) != 0 || info.Mode().Perm()&0711 != 0711 {
				return ErrUnavailable
			}
		default:
			if stat.Gid != 0 || info.Mode().Perm()&^os.FileMode(0700) != 0 {
				return ErrUnavailable
			}
		}
	}
	return nil
}

func (b *LibvirtBackend) checkManagedPath(path string) error {
	root, err := filepath.EvalSymlinks(b.DataRoot)
	if err != nil {
		return ErrUnavailable
	}
	parent := filepath.Dir(path)
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil || !pathWithin(resolvedParent, root) {
		return ErrUnavailable
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return ErrUnavailable
	}
	return nil
}

// checkManagedOutputPath verifies the parent is a real directory under the
// managed VM data root and that the generator output does not already exist.
// This prevents an external ISO tool from following a planted symlink before
// the generated file can be checked after creation.
func (b *LibvirtBackend) checkManagedOutputPath(path string) error {
	if b == nil || b.DataRoot == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrUnavailable
	}
	root, err := filepath.EvalSymlinks(b.DataRoot)
	if err != nil {
		return ErrUnavailable
	}
	parent := filepath.Dir(path)
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil || filepath.Clean(parent) != filepath.Clean(resolvedParent) || !pathWithin(resolvedParent, root) {
		return ErrUnavailable
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return ErrUnavailable
	}
	return ErrConflict
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0
}

func cloudInitToolsAvailable(executable func(string) bool) bool {
	return executable != nil && executable(cloudISOPath)
}

func commandFailure(err error) error {
	if err != nil {
		return ErrExecutorUnavailable
	}
	return nil
}

func readMemoryInfo() (map[string]uint64, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil, err
	}
	values := map[string]uint64{}
	for _, line := range strings.Split(string(data), "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			continue
		}
		parsed, parseErr := strconv.ParseUint(fields[0], 10, 64)
		if parseErr == nil {
			values[name] = parsed * 1024
		}
	}
	if values["MemTotal"] == 0 || values["MemAvailable"] == 0 {
		return nil, ErrUnavailable
	}
	return values, nil
}

func containsLine(lines, wanted string) bool {
	for _, line := range strings.Split(lines, "\n") {
		if strings.TrimSpace(line) == wanted {
			return true
		}
	}
	return false
}

func prefixesOverlap(left, right netip.Prefix) bool {
	return left.Contains(right.Addr()) || right.Contains(left.Addr())
}

func networkFileName(id string) string { return "network-" + networkDomainName(id) + ".xml" }
func domainName(id string) string      { return "spvm-" + strings.ReplaceAll(strings.ToLower(id), "-", "") }

func validInstanceUUID(id string) bool {
	parsed, err := uuid.Parse(strings.TrimSpace(id))
	return err == nil && parsed.String() == strings.ToLower(strings.TrimSpace(id))
}

func instanceMAC(id string) string {
	digest := sha256.Sum256([]byte(id))
	return fmt.Sprintf("52:54:%02x:%02x:%02x:%02x", digest[0], digest[1], digest[2], digest[3])
}

func yamlString(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func qemuGroupID() (uint32, error) {
	if data, err := os.ReadFile("/etc/libvirt/qemu.conf"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "#") || !strings.HasPrefix(line, "group") {
				continue
			}
			_, value, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			groupName := strings.Trim(strings.TrimSpace(value), "\"'")
			if groupName == "" || groupName == "-1" {
				break
			}
			group, lookupErr := user.LookupGroup(groupName)
			if lookupErr != nil {
				return 0, ErrUnavailable
			}
			id, parseErr := strconv.ParseUint(group.Gid, 10, 32)
			if parseErr != nil {
				return 0, ErrUnavailable
			}
			return uint32(id), nil
		}
	}
	for _, name := range []string{"libvirt-qemu", "qemu"} {
		group, err := user.LookupGroup(name)
		if err == nil {
			id, parseErr := strconv.ParseUint(group.Gid, 10, 32)
			if parseErr == nil {
				return uint32(id), nil
			}
		}
	}
	return 0, ErrUnavailable
}

func qemuUserID() (uint32, error) {
	if data, err := os.ReadFile("/etc/libvirt/qemu.conf"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "#") {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok || strings.TrimSpace(key) != "user" {
				continue
			}
			userName := strings.Trim(strings.TrimSpace(value), "\"'")
			if userName == "" || userName == "-1" {
				break
			}
			account, lookupErr := user.Lookup(userName)
			if lookupErr != nil {
				return 0, ErrUnavailable
			}
			id, parseErr := strconv.ParseUint(account.Uid, 10, 32)
			if parseErr != nil {
				return 0, ErrUnavailable
			}
			return uint32(id), nil
		}
	}
	for _, name := range []string{"qemu", "libvirt-qemu"} {
		account, err := user.Lookup(name)
		if err == nil {
			id, parseErr := strconv.ParseUint(account.Uid, 10, 32)
			if parseErr == nil && id > 0 {
				return uint32(id), nil
			}
		}
	}
	return 0, ErrUnavailable
}

func setQEMUAccess(path string, mode os.FileMode) error {
	if _, err := os.Lstat(path); err != nil {
		return ErrUnavailable
	}
	group, err := qemuGroupID()
	if err != nil || os.Chown(path, 0, int(group)) != nil || os.Chmod(path, mode) != nil {
		return ErrUnavailable
	}
	return nil
}

func writeManagedFile(path string, data []byte, mode os.FileMode) error {
	info, err := os.Lstat(path)
	if err == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
		return ErrConflict
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return ErrUnavailable
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return ErrUnavailable
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return ErrUnavailable
	}
	if err := file.Close(); err != nil {
		return ErrUnavailable
	}
	if err := os.Chmod(path, mode); err != nil {
		return ErrUnavailable
	}
	return nil
}

func networkXML(network NetworkSpec, name string) string {
	prefix, _ := netip.ParsePrefix(network.CIDR)
	bridge := networkBridgeName(name)
	return fmt.Sprintf("<network><name>%s</name><uuid>%s</uuid><forward mode='nat'/><bridge name='%s' stp='on' delay='0'/><ip address='%s' netmask='%s'><dhcp><range start='%s' end='%s'/></dhcp></ip></network>\n",
		xmlText(name), networkUUID(network.ID), xmlAttr(bridge), xmlAttr(network.Gateway), ipv4Netmask(prefix.Bits()), xmlAttr(network.PoolStart), xmlAttr(network.PoolEnd))
}

func networkUUID(id string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("server-panel-vmlab-network:"+id)).String()
}

func networkBridgeName(name string) string {
	return "spv" + strings.TrimPrefix(name, "spvm-")
}

func ipv4Netmask(bits int) string {
	mask := net.CIDRMask(bits, 32)
	return net.IP(mask).String()
}

func networkXMLMatches(value string, network NetworkSpec, name string) bool {
	var parsed struct {
		Name    string `xml:"name"`
		UUID    string `xml:"uuid"`
		Forward struct {
			Mode string `xml:"mode,attr"`
		} `xml:"forward"`
		Bridge struct {
			Name string `xml:"name,attr"`
		} `xml:"bridge"`
		IP struct {
			Address string `xml:"address,attr"`
			Netmask string `xml:"netmask,attr"`
			DHCP    struct {
				Range struct {
					Start string `xml:"start,attr"`
					End   string `xml:"end,attr"`
				} `xml:"range"`
			} `xml:"dhcp"`
		} `xml:"ip"`
	}
	prefix, _ := netip.ParsePrefix(network.CIDR)
	return xml.Unmarshal([]byte(value), &parsed) == nil && parsed.Name == name && parsed.UUID == networkUUID(network.ID) && parsed.Forward.Mode == "nat" && parsed.Bridge.Name == networkBridgeName(name) && parsed.IP.Address == network.Gateway && parsed.IP.Netmask == ipv4Netmask(prefix.Bits()) && parsed.IP.DHCP.Range.Start == network.PoolStart && parsed.IP.DHCP.Range.End == network.PoolEnd
}

func xmlText(value string) string {
	var buffer strings.Builder
	_ = xml.EscapeText(&buffer, []byte(value))
	return buffer.String()
}

func xmlAttr(value string) string {
	return strings.NewReplacer("&", "&amp;", "'", "&apos;", "\"", "&quot;", "<", "&lt;", ">", "&gt;").Replace(value)
}

func domainXML(spec ProvisionSpec, name, mac string, disks []string, seed, network, machine string) string {
	var output strings.Builder
	output.WriteString("<domain type='kvm'><name>")
	output.WriteString(xmlText(name))
	output.WriteString("</name><uuid>")
	output.WriteString(xmlText(spec.InstanceID))
	output.WriteString("</uuid><memory unit='bytes'>")
	output.WriteString(strconv.FormatUint(spec.MemoryBytes, 10))
	output.WriteString("</memory><currentMemory unit='bytes'>")
	output.WriteString(strconv.FormatUint(spec.MemoryBytes, 10))
	output.WriteString("</currentMemory><vcpu placement='static'>")
	output.WriteString(strconv.FormatUint(uint64(spec.VCPU), 10))
	output.WriteString("</vcpu>")
	output.WriteString(noCloudSMBIOSXML())
	output.WriteString("<os><type arch='x86_64' machine='")
	output.WriteString(xmlAttr(machine))
	output.WriteString("'>hvm</type><smbios mode='sysinfo'/><boot dev='hd'/></os><features><acpi/><apic/></features><cpu mode='host-model'/><clock offset='utc'/><devices>")
	for index, path := range disks {
		device := fmt.Sprintf("vd%c", 'a'+index)
		output.WriteString("<disk type='file' device='disk'><driver name='qemu' type='qcow2'/><source file='")
		output.WriteString(xmlAttr(path))
		// Keep DAC ownership stable on both the system overlay (backing chain)
		// and managed data disks so an unclean QEMU exit never leaves files
		// owned by qemu UID and blocks managed Purge ownership checks.
		output.WriteString("'><seclabel model='dac' relabel='no'/></source><target dev='")
		output.WriteString(device)
		output.WriteString("' bus='virtio'/></disk>")
	}
	output.WriteString("<disk type='file' device='cdrom'><driver name='qemu' type='raw'/><source file='")
	output.WriteString(xmlAttr(seed))
	output.WriteString("'/><target dev='sda' bus='sata'/><readonly/></disk><interface type='network'><mac address='")
	output.WriteString(xmlAttr(mac))
	output.WriteString("'/><source network='")
	output.WriteString(xmlAttr(network))
	output.WriteString("'/><model type='virtio'/></interface><channel type='unix'><target type='virtio' name='org.qemu.guest_agent.0'/></channel><graphics type='vnc' port='-1' autoport='yes' listen='127.0.0.1'/><video><model type='virtio'/></video><serial type='pty'><target type='isa-serial' port='0'/></serial><console type='pty'><target type='serial' port='0'/></console></devices></domain>\n")
	return output.String()
}
