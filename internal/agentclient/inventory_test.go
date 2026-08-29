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

func TestInventoryCapabilitiesAdvertiseImplementedReadOnlyViews(t *testing.T) {
	values := map[string]bool{}
	for _, value := range InventoryCapabilities() {
		values[value] = true
	}
	for _, required := range []string{"processes", "network"} {
		if !values[required] {
			t.Fatalf("implemented capability %q was not advertised: %v", required, values)
		}
	}
}
