//go:build windows

package agentclient

import "testing"

func TestWindowsIdentityCapabilityContractIsNonEmpty(t *testing.T) {
	capabilities := InventoryCapabilities()
	if len(capabilities) == 0 {
		t.Fatal("Windows Agent advertised no capabilities")
	}
	for _, required := range []string{"monitoring", "files", "terminal", BlackboxCapability} {
		found := false
		for _, capability := range capabilities {
			if capability == required {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("Windows Agent missing %q capability: %v", required, capabilities)
		}
	}
}
