//go:build linux

package vmlab

import (
	"os"
	"strings"
	"testing"
)

func TestExecutorSystemdUnitAllowsOnlyManagedPTYAccess(t *testing.T) {
	unit, err := os.ReadFile("../../deploy/systemd/server-panel-vm-executor.service")
	if err != nil {
		t.Fatalf("read VM executor unit: %v", err)
	}
	text := string(unit)
	for _, required := range []string{
		"CapabilityBoundingSet=CAP_CHOWN",
		"DevicePolicy=closed",
		"DeviceAllow=char-pts rw",
		"ReadWriteDirectories=/var/lib/server-panel/vm-data /run/libvirt /run/server-panel-vm-executor /dev/pts",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("VM executor unit is missing required isolation setting %q", required)
		}
	}
	if strings.Contains(text, "CAP_DAC_OVERRIDE") || strings.Contains(text, "CAP_SYS_ADMIN") {
		t.Fatal("VM executor unit grants a broader capability than managed PTY access requires")
	}
}
