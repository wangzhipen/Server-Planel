//go:build linux

package agentclient

import "testing"

func TestSoftwareInventoryUsesFixedReadOnlyCatalog(t *testing.T) {
	items := softwareInventory()
	known := map[string]bool{}
	for _, item := range items {
		if item.Category == "software" {
			known[item.Key] = true
		}
	}
	for _, name := range []string{"docker", "nginx", "mysql", "redis", "java", "node"} {
		if !known[name] {
			t.Fatalf("software catalog is missing %s", name)
		}
	}
}
