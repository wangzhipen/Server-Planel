package vmlab

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestExecutorErrorCodesPreserveSafeFailureClasses(t *testing.T) {
	for _, expected := range []struct {
		err  error
		code string
	}{
		{ErrNATForwarding, "nat_forwarding"},
		{ErrNoCapacity, "capacity"},
		{ErrCloudInitMedia, "cloud_init_media"},
		{ErrDomainDefinition, "domain_definition"},
		{ErrDomainStart, "domain_start"},
		{ErrNetworkDefinitionConflict, "network_definition_conflict"},
		{ErrNetworkRouteConflict, "network_route_conflict"},
		{ErrNetworkInterfaceConflict, "network_interface_conflict"},
		{ErrNetworkBridgeConflict, "network_bridge_conflict"},
		{ErrOtherNetworkConflict, "other_network_conflict"},
		{ErrConflict, "conflict"},
		{ErrInvalidInput, "invalid_input"},
		{ErrImageChecksum, "image_checksum"},
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "cancelled"},
		{ErrUnavailable, "unavailable"},
		{ErrExecutorUnavailable, "executor_unavailable"},
	} {
		code := executorErrorCode(expected.err)
		if code != expected.code {
			t.Errorf("executorErrorCode(%v)=%q want %q", expected.err, code, expected.code)
		}
		if actual := executorErrorFromCode(code); !errors.Is(actual, expected.err) {
			t.Errorf("executorErrorFromCode(%q)=%v want %v", code, actual, expected.err)
		}
	}
	if actual := executorErrorFromCode("unknown-private-host-error"); !errors.Is(actual, ErrExecutorUnavailable) {
		t.Fatalf("unknown error code leaked or did not fail closed: %v", actual)
	}
}

func TestGuestReadinessMessageShowsOnlyValidatedCloudInitModule(t *testing.T) {
	err := NewGuestCloudInitFailure("error", "scripts_user", 1, true)
	wrapped := fmt.Errorf("%w: %w", ErrGuestNotReady, err)
	message := GuestReadinessMessage(wrapped)
	if !strings.Contains(message, "scripts_user") || !strings.Contains(message, "错误项 1 个") {
		t.Fatalf("message=%q does not identify the failed safe module", message)
	}
	for _, unsafe := range []string{"/root", "password", "secret"} {
		if strings.Contains(message, unsafe) {
			t.Fatalf("message leaked %q: %q", unsafe, message)
		}
	}
	if unsafe := NewGuestCloudInitFailure("error", "module; rm -rf /", 0, true); !errors.Is(unsafe, ErrGuestCloudInitIncomplete) {
		t.Fatalf("unvalidated module=%v, want generic cloud-init failure", unsafe)
	}
}

func TestSafeCreateErrorExplainsDomainStartFailureWithoutLeakingHostOutput(t *testing.T) {
	message := safeCreateError(ErrDomainStart)
	if !strings.Contains(message, "libvirt") || !strings.Contains(message, "存储权限") || !strings.Contains(message, "核对任务实况") {
		t.Fatalf("domain-start feedback is not actionable: %q", message)
	}
	if strings.Contains(message, "/var/lib/") || strings.Contains(message, "qemu.conf") || strings.Contains(message, "Permission denied") {
		t.Fatalf("domain-start feedback leaked host details: %q", message)
	}
}

func TestSafeCreateErrorExplainsDomainDefinitionFailureWithoutLeakingHostOutput(t *testing.T) {
	message := safeCreateError(ErrDomainDefinition)
	if !strings.Contains(message, "libvirt") || !strings.Contains(message, "设备定义") || !strings.Contains(message, "兼容性") {
		t.Fatalf("domain-definition feedback is not actionable: %q", message)
	}
	if strings.Contains(message, "/var/lib/") || strings.Contains(message, "seed.iso") || strings.Contains(message, "virsh error") {
		t.Fatalf("domain-definition feedback leaked host details: %q", message)
	}
}

func TestSafeCreateErrorExplainsCloudInitMediaFailureWithoutLeakingHostDetails(t *testing.T) {
	message := safeCreateError(ErrCloudInitMedia)
	if !strings.Contains(message, "云初始化介质生成失败") || !strings.Contains(message, "先查看实例和任务状态") {
		t.Fatalf("cloud-init failure feedback is missing the actionable cause or reconciliation warning: %q", message)
	}
	if strings.Contains(strings.ToLower(message), "seed.iso") || strings.Contains(message, "/var/lib/") || strings.Contains(message, "私钥") {
		t.Fatalf("cloud-init failure feedback leaked host paths or secret details: %q", message)
	}
}

func TestNetworkEnsureErrorPreservesExecutorFailureAndSafeFeedback(t *testing.T) {
	if err := networkEnsureError(ErrConflict, ExecutorResponse{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("executor conflict was flattened: %v", err)
	}
	if err := networkEnsureError(nil, ExecutorResponse{Success: false}); !errors.Is(err, ErrExecutorUnavailable) {
		t.Fatalf("unsuccessful executor response error=%v", err)
	}
	if err := networkEnsureError(nil, ExecutorResponse{Success: true, State: "degraded"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("unexpected executor state error=%v", err)
	}
	if err := networkEnsureError(nil, ExecutorResponse{Success: true, State: "ready"}); err != nil {
		t.Fatalf("ready network should succeed: %v", err)
	}
	conflictMessage := safeNetworkError(ErrConflict)
	if !strings.Contains(conflictMessage, "NAT") || !strings.Contains(conflictMessage, "冲突") || strings.Contains(conflictMessage, "私钥") {
		t.Fatalf("unsafe or imprecise network conflict message: %q", conflictMessage)
	}
	for _, expected := range []struct {
		err     error
		message string
	}{
		{ErrNetworkDefinitionConflict, "定义与面板配置不一致"},
		{ErrNetworkRouteConflict, "宿主机路由与 NAT 网段重叠"},
		{ErrNetworkInterfaceConflict, "宿主机网卡地址与 NAT 网段重叠"},
		{ErrNetworkBridgeConflict, "网桥地址与已配置网关不一致"},
		{ErrOtherNetworkConflict, "另一条 libvirt 网络与 NAT 网段重叠"},
	} {
		if message := safeNetworkError(expected.err); !strings.Contains(message, expected.message) || !errors.Is(expected.err, ErrConflict) {
			t.Fatalf("network failure %v message=%q want fragment %q and ErrConflict identity", expected.err, message, expected.message)
		}
	}
	safe := safeOperationError{message: "network check failed safely", cause: ErrNetworkRouteConflict}
	if safe.Error() != "network check failed safely" || !errors.Is(safe, ErrNetworkRouteConflict) || !errors.Is(safe, ErrConflict) {
		t.Fatalf("safe task feedback lost its message or typed cause: %q / %v", safe.Error(), safe)
	}
	unavailableMessage := safeNetworkError(ErrExecutorUnavailable)
	if !strings.Contains(unavailableMessage, "libvirt") || strings.Contains(unavailableMessage, "名称") {
		t.Fatalf("unsafe or imprecise executor message: %q", unavailableMessage)
	}
}

func validProvisionSpec(t *testing.T) ProvisionSpec {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := ssh.NewPublicKey(privateKey.Public())
	if err != nil {
		t.Fatal(err)
	}
	hostPrivateKey, _, err := newSSHHostKey()
	if err != nil {
		t.Fatal(err)
	}
	return ProvisionSpec{
		InstanceID: "00000000-0000-4000-8000-000000000001", Name: "test-vm-1", ImageID: UbuntuMinimalImageID,
		VCPU: 2, MemoryBytes: 2 * GiB, SystemDiskSize: 20 * GiB,
		DataDisks: []DataDisk{{SizeBytes: 10 * GiB, Filesystem: "ext4", MountPoint: "/srv/data"}},
		Network:   NetworkSpec{ID: "nat-test", CIDR: "10.76.0.0/24", Gateway: "10.76.0.1", PoolStart: "10.76.0.20", PoolEnd: "10.76.0.200"},
		IPv4:      "10.76.0.25", Username: "ubuntu", AuthorizedKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(publicKey))), SSHHostPrivateKey: hostPrivateKey,
	}
}

func TestExecutorProtocolRejectsCommandsPathsAndPrivateCredentials(t *testing.T) {
	valid := validProvisionSpec(t)
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid provision spec failed its own validation: %v", err)
	}
	request := ExecutorRequest{Operation: ExecutorProvision, Instance: &valid}
	if err := request.Validate(); err != nil {
		t.Fatalf("valid structured provision rejected: %v", err)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"password", "domainXML", "hostPath", "command"} {
		if strings.Contains(strings.ToLower(string(encoded)), strings.ToLower(forbidden)) {
			t.Fatalf("executor request leaked or accepted forbidden field %q: %s", forbidden, encoded)
		}
	}
	if err := (ExecutorRequest{Operation: "shell", Instance: &valid}).Validate(); err == nil {
		t.Fatal("arbitrary executor operation was accepted")
	}
	valid.Name = "../../host"
	if err := (ExecutorRequest{Operation: ExecutorProvision, Instance: &valid}).Validate(); err == nil {
		t.Fatal("unsafe instance name was accepted")
	}
	valid = validProvisionSpec(t)
	valid.AuthorizedKey = "-----BEGIN OPENSSH PRIVATE KEY----- secret"
	if err := (ExecutorRequest{Operation: ExecutorProvision, Instance: &valid}).Validate(); err == nil {
		t.Fatal("private key material was accepted as the guest public key")
	}
}

func TestExecutorRequestRejectsOutOfPoolIPAndPathFields(t *testing.T) {
	valid := validProvisionSpec(t)
	valid.IPv4 = "10.76.1.5"
	if err := (ExecutorRequest{Operation: ExecutorProvision, Instance: &valid}).Validate(); err == nil {
		t.Fatal("IP outside the approved pool was accepted")
	}
	var request ExecutorRequest
	if err := json.Unmarshal([]byte(`{"operation":"probe","hostPath":"/etc/passwd"}`), &request); err != nil {
		t.Fatal(err)
	}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	// The Unix server uses DisallowUnknownFields; exercise the same decode
	// policy here so path/command additions cannot silently widen this contract.
	decoder := json.NewDecoder(strings.NewReader(`{"operation":"probe","hostPath":"/etc/passwd"}`))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err == nil {
		t.Fatal("unknown host path field was silently accepted")
	}
}

func TestExecutorSealSeedAcceptsOnlyInstanceIdentity(t *testing.T) {
	id := "c0ffee00-0000-4000-8000-000000000001"
	if err := (ExecutorRequest{Operation: ExecutorSealSeed, InstanceID: id}).Validate(); err != nil {
		t.Fatalf("valid seal request rejected: %v", err)
	}
	for _, request := range []ExecutorRequest{
		{Operation: ExecutorSealSeed, InstanceID: "../../etc/passwd"},
		{Operation: ExecutorSealSeed, InstanceID: id, ImageID: UbuntuMinimalImageID},
		{Operation: ExecutorSealSeed, InstanceID: id, Network: &NetworkSpec{ID: "default-nat"}},
	} {
		if err := request.Validate(); err == nil {
			t.Fatalf("unsafe seal request accepted: %+v", request)
		}
	}
}

func TestExecutorConsoleRequestAcceptsOnlyCanonicalInstanceIdentity(t *testing.T) {
	id := "c0ffee00-0000-4000-8000-000000000001"
	if err := (ExecutorRequest{Operation: ExecutorOpenConsole, InstanceID: id}).Validate(); err != nil {
		t.Fatalf("valid console request rejected: %v", err)
	}
	for _, value := range []string{"../dev/pts/1", "C0FFEE00-0000-4000-8000-000000000001", " " + id} {
		if err := (ExecutorRequest{Operation: ExecutorOpenConsole, InstanceID: value}).Validate(); err == nil {
			t.Fatalf("invalid console target accepted: %q", value)
		}
	}
	for _, item := range []struct {
		path    string
		allowed bool
	}{{"/dev/pts/0", true}, {"/dev/pts/17", true}, {"/dev/pts/", false}, {"/dev/pts/1/../../etc/passwd", false}, {"/dev/tty0", false}, {"/tmp/pts/1", false}, {"/dev/pts/1x", false}} {
		if actual := validSerialConsolePath(item.path); actual != item.allowed {
			t.Errorf("validSerialConsolePath(%q)=%v want %v", item.path, actual, item.allowed)
		}
	}
}

func TestExecutorPurgeIsUUIDScopedAndDiskAllowlistIsClosed(t *testing.T) {
	id := "c0ffee00-0000-4000-8000-000000000001"
	network := DefaultNetwork()
	if err := (ExecutorRequest{Operation: ExecutorPurgeInstance, InstanceID: id, Network: &network}).Validate(); err != nil {
		t.Fatalf("canonical purge request rejected: %v", err)
	}
	if err := (ExecutorRequest{Operation: ExecutorRetainInstance, InstanceID: id, Network: &network}).Validate(); err != nil {
		t.Fatalf("canonical retain request rejected: %v", err)
	}
	if err := (ExecutorRequest{Operation: ExecutorReleaseDHCPReservation, InstanceID: id, Network: &network}).Validate(); err != nil {
		t.Fatalf("canonical address-release request rejected: %v", err)
	}
	for _, operation := range []ExecutorOperation{ExecutorRetainInstance, ExecutorPurgeInstance, ExecutorReleaseDHCPReservation} {
		if err := (ExecutorRequest{Operation: operation, InstanceID: id}).Validate(); err == nil {
			t.Fatalf("%s without a persisted managed network was accepted", operation)
		}
	}
	for _, value := range []string{"../outside", "/tmp/vm", strings.ToUpper(id), " " + id} {
		if err := (ExecutorRequest{Operation: ExecutorPurgeInstance, InstanceID: value, Network: &network}).Validate(); err == nil {
			t.Fatalf("unsafe purge target accepted: %q", value)
		}
	}
	for _, item := range []struct {
		directory, name string
		allowed         bool
	}{
		{"disks", "system.qcow2", true},
		{"disks", "data-01.qcow2", true},
		{"disks", "data-08.qcow2", true},
		{"disks", "data-09.qcow2", false},
		{"disks", "../../important.qcow2", false},
		{"disks", "my-data-01.qcow2", false},
		{"seed", "seed.iso", true},
		{"seed", "seed.iso.next", true},
		{"seed", "user-data", true},
		{"seed", "private-key", false},
		{"etc", "passwd", false},
	} {
		if actual := managedInstanceFileAllowed(item.directory, item.name); actual != item.allowed {
			t.Errorf("allowlist(%q,%q)=%v want %v", item.directory, item.name, actual, item.allowed)
		}
	}
}

func TestManagedInstanceFileOwnerAllowlist(t *testing.T) {
	tests := []struct {
		name     string
		dir      string
		file     string
		ownerUID uint32
		qemuUID  uint32
		want     bool
	}{
		{name: "root-owned disk", dir: "disks", file: "system.qcow2", ownerUID: 0, want: true},
		{name: "root-owned seed", dir: "seed", file: "seed.iso", ownerUID: 0, qemuUID: 107, want: true},
		{name: "qemu-owned cloud-init ISO", dir: "seed", file: "seed.iso", ownerUID: 107, qemuUID: 107, want: true},
		{name: "unknown owner ISO", dir: "seed", file: "seed.iso", ownerUID: 1001, qemuUID: 107, want: false},
		{name: "qemu-owned disk", dir: "disks", file: "system.qcow2", ownerUID: 107, qemuUID: 107, want: false},
		{name: "qemu-owned seed config", dir: "seed", file: "user-data", ownerUID: 107, qemuUID: 107, want: false},
		{name: "unknown qemu identity", dir: "seed", file: "seed.iso", ownerUID: 107, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := managedInstanceFileOwnerAllowed(test.dir, test.file, test.ownerUID, test.qemuUID); got != test.want {
				t.Fatalf("owner allowlist = %v, want %v", got, test.want)
			}
		})
	}
}
