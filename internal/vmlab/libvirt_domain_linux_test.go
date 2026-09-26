//go:build linux

package vmlab

import (
	"strings"
	"testing"
)

func TestHeadlessDomainUsesSerialConsoleWithoutUnsupportedGraphicsDevice(t *testing.T) {
	spec := ProvisionSpec{
		InstanceID:  "00000000-0000-4000-8000-000000000001",
		MemoryBytes: 1 << 30,
		VCPU:        1,
	}
	definition := domainXML(spec, "panel-vm-test", "52:54:00:00:00:01", []string{"/vm-data/disks/system.qcow2"}, "/vm-data/seed/seed.iso", "spvm-test")
	if strings.Contains(definition, "<graphics") {
		t.Fatalf("headless server domain unexpectedly declares a graphics device: %s", definition)
	}
	if !strings.Contains(definition, "<serial type='pty'>") || !strings.Contains(definition, "<console type='pty'>") {
		t.Fatalf("headless domain must retain the serial console used for product troubleshooting: %s", definition)
	}
}
