//go:build linux

package vmlab

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type networkDefinitionRunner struct {
	definitions map[string]string
	listErr     error
	dumpErr     map[string]error
	routeOutput string
	routeErr    error
}

type dhcpCleanupRunner struct {
	definition    string
	active        bool
	domainPresent bool
	updates       int
	updateArgs    []string
}

func (r *dhcpCleanupRunner) Run(_ context.Context, binary string, args ...string) (string, error) {
	if binary != virshPath {
		return "", errors.New("unexpected command")
	}
	if len(args) >= 2 && args[0] == "-c" && args[1] == libvirtURI {
		args = args[2:]
	}
	if len(args) == 2 && args[0] == "domuuid" {
		if r.domainPresent {
			return "c0ffee00-0000-4000-8000-000000000001", nil
		}
		return "failed to get domain: domain not found", errors.New("domain not found")
	}
	switch {
	case len(args) == 2 && args[0] == "domstate" && r.domainPresent:
		return "shut off", nil
	case (len(args) == 2 || len(args) == 3 && args[2] == "--inactive") && args[0] == "net-dumpxml":
		return r.definition, nil
	case len(args) == 2 && args[0] == "net-info":
		if r.active {
			return "Name: managed\nActive: yes\nPersistent: yes", nil
		}
		return "Name: managed\nActive: no\nPersistent: yes", nil
	case len(args) >= 5 && args[0] == "net-update" && args[2] == "delete" && args[3] == "ip-dhcp-host":
		r.updates++
		r.updateArgs = append([]string(nil), args...)
		r.definition = strings.Replace(r.definition, args[4], "", 1)
		return "", nil
	default:
		return "", errors.New("unexpected virsh command")
	}
}

func acceptanceVMDataRoot(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("managed VM data root lifecycle validation requires root on the Linux executor")
	}
	root := filepath.Join(t.TempDir(), "vm-data")
	if err := os.Mkdir(root, 0751); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"images": 0755, "downloads": 0770, "instances": 0711, "backups": 0700, "tmp": 0700} {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCloudInitToolsAvailableRequiresISOGenerator(t *testing.T) {
	for _, test := range []struct {
		name      string
		available map[string]bool
		want      bool
	}{
		{name: "ISO generator available", available: map[string]bool{cloudISOPath: true}, want: true},
		{name: "legacy cloud-localds does not replace ISO generator", available: map[string]bool{"/usr/bin/cloud-localds": true}, want: false},
		{name: "ISO generator missing", available: map[string]bool{}, want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := cloudInitToolsAvailable(func(path string) bool { return test.available[path] })
			if got != test.want {
				t.Fatalf("cloudInitToolsAvailable() = %v, want %v", got, test.want)
			}
		})
	}
	if cloudInitToolsAvailable(nil) {
		t.Fatal("nil executable probe must fail closed")
	}
}

func TestManagedSeedISOOutputRejectsExistingSymlink(t *testing.T) {
	root := acceptanceVMDataRoot(t)
	instanceID := "00000000-0000-4000-8000-000000000001"
	seedDir := filepath.Join(root, "instances", instanceID, "seed")
	if err := os.MkdirAll(filepath.Dir(seedDir), 0711); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(seedDir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(seedDir, 0750); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(seedDir, "seed.iso")
	outside := filepath.Join(t.TempDir(), "outside.iso")
	if err := os.Symlink(outside, output); err != nil {
		t.Fatal(err)
	}
	backend := NewLibvirtBackend(root, nil)
	if err := backend.checkManagedOutputPath(output); !errors.Is(err, ErrConflict) {
		t.Fatalf("existing seed output symlink was not rejected before generator execution: %v", err)
	}
}

func TestManagedSeedISOOutputRequiresAbsentPathUnderVMRoot(t *testing.T) {
	root := acceptanceVMDataRoot(t)
	instanceID := "00000000-0000-4000-8000-000000000001"
	seedDir := filepath.Join(root, "instances", instanceID, "seed")
	if err := os.MkdirAll(filepath.Dir(seedDir), 0711); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(seedDir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(seedDir, 0750); err != nil {
		t.Fatal(err)
	}
	backend := NewLibvirtBackend(root, nil)
	if err := backend.checkManagedOutputPath(filepath.Join(seedDir, "seed.iso")); err != nil {
		t.Fatalf("safe absent NoCloud output path was rejected: %v", err)
	}
	if err := backend.checkManagedOutputPath(filepath.Join(t.TempDir(), "seed.iso")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("output outside the VM data root was not rejected: %v", err)
	}
}

func (r networkDefinitionRunner) Run(_ context.Context, binary string, args ...string) (string, error) {
	if binary == ipPath && len(args) == 4 && args[0] == "route" && args[1] == "show" && args[2] == "table" && args[3] == "all" {
		return r.routeOutput, r.routeErr
	}
	if binary != virshPath || len(args) < 2 {
		return "", errors.New("unexpected command")
	}
	if len(args) >= 2 && args[0] == "-c" && args[1] == libvirtURI {
		args = args[2:]
	}
	if len(args) < 2 {
		return "", errors.New("unexpected libvirt command")
	}
	switch {
	case args[0] == "net-list" && args[1] == "--all":
		if r.listErr != nil {
			return "", r.listErr
		}
		var names []string
		for name := range r.definitions {
			names = append(names, name)
		}
		return strings.Join(names, "\n"), nil
	case args[0] == "net-dumpxml" && len(args) == 2:
		if err := r.dumpErr[args[1]]; err != nil {
			return "", err
		}
		value, ok := r.definitions[args[1]]
		if !ok {
			return "", errors.New("network missing")
		}
		return value, nil
	default:
		return "", errors.New("unexpected command")
	}
}

func TestEnsureNetworkRejectsOverlapWithInactiveLibvirtNetwork(t *testing.T) {
	runner := networkDefinitionRunner{definitions: map[string]string{
		"inactive": "<network><name>inactive</name><ip address='10.77.0.1' netmask='255.255.255.0'/></network>",
	}}
	backend := NewLibvirtBackend("/tmp/vm-data", runner)
	err := backend.ensureNoOtherLibvirtNetworkOverlap(context.Background(), NetworkSpec{CIDR: "10.77.0.0/24"}, "")
	if !errors.Is(err, ErrOtherNetworkConflict) || !errors.Is(err, ErrConflict) {
		t.Fatalf("overlapping inactive network error = %v, want categorized ErrConflict", err)
	}
}

func TestEnsureNetworkClassifiesHostRouteOverlap(t *testing.T) {
	runner := networkDefinitionRunner{routeOutput: "10.77.0.0/24 dev ens33 proto kernel scope link src 10.77.0.2"}
	backend := NewLibvirtBackend("/tmp/vm-data", runner)
	err := backend.ensureNoRouteOverlap(context.Background(), NetworkSpec{CIDR: "10.77.0.0/24", Gateway: "10.77.0.1"}, "")
	if !errors.Is(err, ErrNetworkRouteConflict) || !errors.Is(err, ErrConflict) {
		t.Fatalf("host route overlap error=%v, want categorized ErrConflict", err)
	}
}

func TestParseLibvirtNetworkActiveAcceptsVirshAlignedWhitespace(t *testing.T) {
	for _, output := range []string{
		"Name: spvm-test\nActive: yes\nPersistent: yes",
		"Name:           spvm-test\nActive:         yes\nPersistent:     yes",
		"Name: spvm-test\r\nActive:\tyes\r\nPersistent: yes",
	} {
		active, err := parseLibvirtNetworkActive(output)
		if err != nil || !active {
			t.Fatalf("aligned active network state = %v, %v; want true, nil", active, err)
		}
	}

	active, err := parseLibvirtNetworkActive("Name: spvm-test\nActive:       no")
	if err != nil || active {
		t.Fatalf("inactive network state = %v, %v; want false, nil", active, err)
	}

	for _, output := range []string{
		"Name: spvm-test",
		"Name: spvm-test\nActive: maybe",
		"Name: spvm-test\nActive: yes\nActive: no",
	} {
		if _, err := parseLibvirtNetworkActive(output); !errors.Is(err, ErrExecutorUnavailable) {
			t.Fatalf("invalid libvirt state %q error=%v, want fail-closed executor error", output, err)
		}
	}
}

func TestRealManagedNATPreflightOnAcceptanceHost(t *testing.T) {
	if os.Getenv("SERVER_PANEL_REAL_LB01_NAT_PREFLIGHT") != "1" {
		t.Skip("set SERVER_PANEL_REAL_LB01_NAT_PREFLIGHT=1 only on the authorized acceptance host")
	}
	network := NetworkSpec{ID: "default-nat", CIDR: "10.253.0.0/24", Gateway: "10.253.0.1"}
	backend := NewLibvirtBackend("/var/lib/server-panel/vm-data", nil)
	state, err := backend.runVirsh(context.Background(), "net-info", networkDomainName(network.ID))
	if err != nil {
		t.Fatalf("read managed libvirt network state: %v", err)
	}
	active, err := parseLibvirtNetworkActive(state)
	if err != nil || !active {
		t.Fatalf("managed network active=%v parse error=%v", active, err)
	}
	if err := backend.ensureNoRouteOverlap(context.Background(), network, networkBridgeName(networkDomainName(network.ID))); err != nil {
		t.Fatalf("managed bridge routes should not conflict with their own network: %v", err)
	}
}

func TestEnsureNetworkIgnoresOnlyTheReconciledNetwork(t *testing.T) {
	runner := networkDefinitionRunner{definitions: map[string]string{
		"panel-own": "<network><name>panel-own</name><ip address='10.78.0.1' prefix='24'/></network>",
		"other":     "<network><name>other</name><ip address='10.79.0.1' prefix='24'/></network>",
	}}
	backend := NewLibvirtBackend("/tmp/vm-data", runner)
	if err := backend.ensureNoOtherLibvirtNetworkOverlap(context.Background(), NetworkSpec{CIDR: "10.78.0.0/24"}, "panel-own"); err != nil {
		t.Fatalf("own network should be excluded during reconcile: %v", err)
	}
	if err := backend.ensureNoOtherLibvirtNetworkOverlap(context.Background(), NetworkSpec{CIDR: "10.79.0.0/24"}, "panel-own"); !errors.Is(err, ErrConflict) {
		t.Fatalf("other network overlap error = %v, want ErrConflict", err)
	}
}

func TestRetainRemovesOnlyItsManagedDHCPReservationAndIsIdempotent(t *testing.T) {
	network := DefaultNetwork()
	id := "c0ffee00-0000-4000-8000-000000000001"
	entry := fmt.Sprintf("<host mac='%s' name='%s' ip='10.253.0.100'/>", instanceMAC(id), domainName(id))
	definition := strings.Replace(networkXML(network, networkDomainName(network.ID)), "</dhcp>", entry+"</dhcp>", 1)
	runner := &dhcpCleanupRunner{definition: definition, active: true}
	backend := NewLibvirtBackend(acceptanceVMDataRoot(t), runner)

	for attempt := 0; attempt < 2; attempt++ {
		result, err := backend.Retain(context.Background(), id, network)
		if err != nil || result.State != "retained" || result.DataPresent {
			t.Fatalf("retain attempt %d = %+v, %v; want retained without instance data", attempt+1, result, err)
		}
	}
	if runner.updates != 1 {
		t.Fatalf("DHCP delete calls = %d, want exactly one across idempotent retries", runner.updates)
	}
	if !strings.Contains(strings.Join(runner.updateArgs, "\n"), "--live") || !strings.Contains(strings.Join(runner.updateArgs, "\n"), "--config") {
		t.Fatalf("active network update flags = %v, want --live and --config", runner.updateArgs)
	}
	if strings.Contains(runner.definition, entry) {
		t.Fatal("managed DHCP mapping remained after successful retain")
	}
}

func TestRetainFailsClosedForDHCPMappingWithUnexpectedOwnership(t *testing.T) {
	network := DefaultNetwork()
	id := "c0ffee00-0000-4000-8000-000000000001"
	entry := fmt.Sprintf("<host mac='%s' name='unrelated-domain' ip='10.253.0.100'/>", instanceMAC(id))
	definition := strings.Replace(networkXML(network, networkDomainName(network.ID)), "</dhcp>", entry+"</dhcp>", 1)
	runner := &dhcpCleanupRunner{definition: definition, active: true}
	backend := NewLibvirtBackend(acceptanceVMDataRoot(t), runner)
	if _, err := backend.Retain(context.Background(), id, network); !errors.Is(err, ErrConflict) {
		t.Fatalf("retain with mismatched DHCP ownership error = %v, want ErrConflict", err)
	}
	if runner.updates != 0 {
		t.Fatalf("unexpected mapping was modified %d times", runner.updates)
	}
}

func TestRetainUpdatesOnlyPersistentStateForInactiveNetwork(t *testing.T) {
	network := DefaultNetwork()
	id := "c0ffee00-0000-4000-8000-000000000001"
	entry := fmt.Sprintf("<host mac='%s' name='%s' ip='10.253.0.100'/>", instanceMAC(id), domainName(id))
	definition := strings.Replace(networkXML(network, networkDomainName(network.ID)), "</dhcp>", entry+"</dhcp>", 1)
	runner := &dhcpCleanupRunner{definition: definition, active: false}
	backend := NewLibvirtBackend(acceptanceVMDataRoot(t), runner)
	if _, err := backend.Retain(context.Background(), id, network); err != nil {
		t.Fatal(err)
	}
	if runner.updates != 1 || !strings.Contains(strings.Join(runner.updateArgs, "\n"), "--config") || strings.Contains(strings.Join(runner.updateArgs, "\n"), "--live") {
		t.Fatalf("inactive network update args = %v, want one --config-only update", runner.updateArgs)
	}
}

func TestReleaseDHCPReservationNeverChangesNetworkWhileDomainExists(t *testing.T) {
	network := DefaultNetwork()
	id := "c0ffee00-0000-4000-8000-000000000001"
	entry := fmt.Sprintf("<host mac='%s' name='%s' ip='10.253.0.100'/>", instanceMAC(id), domainName(id))
	definition := strings.Replace(networkXML(network, networkDomainName(network.ID)), "</dhcp>", entry+"</dhcp>", 1)
	runner := &dhcpCleanupRunner{definition: definition, active: true, domainPresent: true}
	backend := NewLibvirtBackend(acceptanceVMDataRoot(t), runner)
	if _, err := backend.ReleaseDHCPReservation(context.Background(), id, network); !errors.Is(err, ErrConflict) {
		t.Fatalf("release with existing VM domain error = %v, want ErrConflict", err)
	}
	if runner.updates != 0 || !strings.Contains(runner.definition, entry) {
		t.Fatal("address release changed DHCP state while the VM domain existed")
	}
}

func TestLibvirtNetworkPrefixParsingFailsClosedForMalformedIPv4(t *testing.T) {
	if _, _, err := libvirtNetworkPrefixes("<network><name>unknown</name><ip address='10.80.0.1'/></network>"); err == nil {
		t.Fatal("IPv4 network without a prefix was accepted")
	}
	if _, _, err := libvirtNetworkPrefixes("<network><name>broken</network>"); err == nil {
		t.Fatal("malformed network XML was accepted")
	}
}

func TestManagedBridgeAddressMustMatchConfiguredGatewayAndPrefix(t *testing.T) {
	network := NetworkSpec{CIDR: "10.77.0.0/24", Gateway: "10.77.0.1"}
	if err := validateManagedBridgeAddresses(network, []string{"10.77.0.1/24"}); err != nil {
		t.Fatalf("expected configured bridge address to be accepted: %v", err)
	}
	for _, addresses := range [][]string{
		{},
		{"10.77.0.2/24"},
		{"10.77.0.1/25"},
		{"10.77.0.1/24", "10.77.0.2/24"},
	} {
		if err := validateManagedBridgeAddresses(network, addresses); !errors.Is(err, ErrConflict) {
			t.Fatalf("bridge addresses %v error=%v, want conflict", addresses, err)
		}
	}
	if err := validateManagedBridgeAddresses(network, []string{"malformed"}); !errors.Is(err, ErrExecutorUnavailable) {
		t.Fatalf("malformed live bridge address error=%v, want fail-closed unavailable", err)
	}
}

func TestCentOS7RouteOutputParserAndManagedBridgeRoutes(t *testing.T) {
	output := strings.Join([]string{
		"default via 192.168.64.2 dev ens33 proto static metric 100",
		"192.168.64.0/24 dev ens33 proto kernel scope link src 192.168.64.126 metric 100",
		"broadcast 10.77.0.0 dev virbr-panel table local proto kernel scope link src 10.77.0.1",
		"local 10.77.0.1 dev virbr-panel table local proto kernel scope host src 10.77.0.1",
		"broadcast 10.77.0.255 dev virbr-panel table local proto kernel scope link src 10.77.0.1",
		"unreachable ::/96 dev lo metric 1024 error -113 pref medium",
	}, "\n")
	routes, err := parseIPRouteTable(output)
	if err != nil || len(routes) != 5 {
		t.Fatalf("CentOS 7 route table parse routes=%+v err=%v", routes, err)
	}
	network := NetworkSpec{CIDR: "10.77.0.0/24", Gateway: "10.77.0.1"}
	if !managedBridgeRoute(routes[1], network) || !managedBridgeRoute(routes[2], network) || !managedBridgeRoute(routes[3], network) {
		t.Fatalf("expected bridge connected/local/broadcast routes to be recognized: %+v", routes[1:4])
	}
	unexpected, err := parseIPRouteTable("10.77.1.0/24 dev virbr-panel proto static")
	if err != nil || len(unexpected) != 1 || managedBridgeRoute(unexpected[0], network) {
		t.Fatalf("unexpected route must not be exempted: routes=%+v err=%v", unexpected, err)
	}
	if _, err := parseIPRouteTable("not-a-route dev virbr0"); !errors.Is(err, ErrExecutorUnavailable) {
		t.Fatalf("malformed route output error=%v, want fail-closed unavailable", err)
	}
}

func TestSealSeedMaterialRemovesBootstrapUserDataAndPreservesRebootMedia(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root-owned seed validation requires the Linux executor identity")
	}
	if _, err := qemuGroupID(); err != nil {
		t.Skip("libvirt QEMU group is unavailable")
	}
	directory := filepath.Join(t.TempDir(), "seed")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"user-data":      "ssh_keys: bootstrap-private-key",
		"seed.iso":       "cloud-init-media",
		"meta-data":      "instance-id: vm-test",
		"network-config": "version: 2",
	} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := sealSeedMaterial(directory); err != nil {
		t.Fatalf("seal seed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(directory, "user-data")); !os.IsNotExist(err) {
		t.Fatalf("bootstrap user-data remains: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(directory, "seed.iso")); err != nil {
		t.Fatalf("credential-free reboot media must remain available: %v", err)
	}
	for _, name := range []string{"meta-data", "network-config"} {
		info, err := os.Lstat(filepath.Join(directory, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("retained metadata %q info=%v err=%v", name, info, err)
		}
	}
	if err := sealSeedMaterial(directory); err != nil {
		t.Fatalf("repeat seal should be idempotent: %v", err)
	}
}

func TestSealSeedMaterialAcceptsLibvirtOwnedISOAfterEject(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing the temporary ISO owner requires the Linux executor identity")
	}
	qemuUID, err := qemuUserID()
	if err != nil || qemuUID == 0 {
		t.Skip("libvirt QEMU account is unavailable")
	}
	directory := filepath.Join(t.TempDir(), "seed")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"user-data":      "ssh_keys: bootstrap-private-key",
		"seed.iso":       "cloud-init-media",
		"meta-data":      "instance-id: vm-test",
		"network-config": "version: 2",
	} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chown(filepath.Join(directory, "seed.iso"), int(qemuUID), -1); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(directory, "seed.iso"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := sealSeedMaterial(directory); err != nil {
		t.Fatalf("seal seed with detached libvirt-owned ISO: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(directory, "user-data")); !os.IsNotExist(err) {
		t.Fatalf("bootstrap user-data remains: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(directory, "seed.iso")); err != nil {
		t.Fatalf("reboot media was removed: %v", err)
	}
}
