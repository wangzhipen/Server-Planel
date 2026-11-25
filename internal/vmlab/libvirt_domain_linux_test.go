//go:build linux

package vmlab

import (
	"strings"
	"testing"
)

func TestServerDomainUsesSerialConsoleAndLoopbackOnlyVNC(t *testing.T) {
	spec := ProvisionSpec{
		InstanceID:  "00000000-0000-4000-8000-000000000001",
		MemoryBytes: 1 << 30,
		VCPU:        1,
	}
	definition := domainXML(spec, "panel-vm-test", "52:54:00:00:00:01", []string{"/vm-data/disks/system.qcow2"}, "/vm-data/seed/seed.iso", "spvm-test", "pc-i440fx-rhel7.0.0")
	// r433 added the in-browser VNC console for server VMs. The display must
	// stay on loopback; the panel reaches it through its own authenticated
	// proxy, never by exposing a VNC port on the host network.
	if strings.Count(definition, "<graphics") != 1 || !strings.Contains(definition, "<graphics type='vnc' port='-1' autoport='yes' listen='127.0.0.1'/>") {
		t.Fatalf("server domain must declare exactly one loopback-only VNC display: %s", definition)
	}
	if !strings.Contains(definition, "machine='pc-i440fx-rhel7.0.0'") || strings.Contains(definition, "machine='q35'") {
		t.Fatalf("domain must use the machine type reported by the host: %s", definition)
	}
	if !strings.Contains(definition, "<serial type='pty'>") || !strings.Contains(definition, "<console type='pty'>") {
		t.Fatalf("headless domain must retain the serial console used for product troubleshooting: %s", definition)
	}
	if !strings.Contains(definition, noCloudSMBIOSXML()) || !strings.Contains(definition, "<smbios mode='sysinfo'/>") {
		t.Fatalf("domain must expose the NoCloud datasource hint through SMBIOS so systemd's early cloud-init generator can enable initialization before the CD-ROM appears: %s", definition)
	}
	sharedBaseDisk := "<source file='/vm-data/disks/system.qcow2'><seclabel model='dac' relabel='no'/></source>"
	if !strings.Contains(definition, sharedBaseDisk) {
		t.Fatalf("system disk must prevent libvirt from changing ownership of its shared read-only backing image: %s", definition)
	}
}
