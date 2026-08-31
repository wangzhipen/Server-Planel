//go:build linux

package agentclient

import "testing"

func TestLinuxInventoryCapabilitiesAdvertiseImplementedOperationViews(t *testing.T) {
	values := map[string]bool{}
	for _, value := range InventoryCapabilities() {
		values[value] = true
	}
	for _, required := range []string{"processes", "network", "cron", "website"} {
		if !values[required] {
			t.Fatalf("implemented capability %q was not advertised: %v", required, values)
		}
	}
}
