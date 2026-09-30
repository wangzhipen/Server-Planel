package software

import (
	"strings"
	"testing"
)

func TestACLUsesFormalPackageAdapterAndInventory(t *testing.T) {
	adapter, ok := PackageAdapterFor("acl")
	if !ok || !containsString(adapter.Operations, "install") || !containsString(adapter.HealthChecks, "inventory") {
		t.Fatal("ACL lacks formal install verification")
	}
	command, err := packageCommandVersion("install", "acl", "system")
	if err != nil || !strings.Contains(command, "acl") {
		t.Fatalf("install command: %v %s", err, command)
	}
	inventory, err := directInventoryCommand("acl")
	if err != nil || !strings.Contains(inventory, "acl") {
		t.Fatalf("inventory command: %v %s", err, inventory)
	}
	if _, err := packageCommandVersion("install", "acl", "system;bad"); err == nil {
		t.Fatal("unsafe version accepted")
	}
}
