package agentclient

import "testing"

func TestInventoryCapabilitiesAreExplicit(t *testing.T) {
	capabilities := InventoryCapabilities()
	for _, value := range capabilities {
		if value == "shell" || value == "exec" {
			t.Fatalf("inventory must not advertise arbitrary execution: %v", capabilities)
		}
	}
}

func TestInventoryCapabilitiesUseClosedCapabilityNames(t *testing.T) {
	for _, value := range InventoryCapabilities() {
		if value == "shell" || value == "exec" || value == "command" {
			t.Fatalf("inventory advertised arbitrary execution: %q", value)
		}
	}
}
