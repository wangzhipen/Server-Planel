//go:build linux

package agentclient

import "testing"

func TestLinuxInventoryMeetsTheContract(t *testing.T) {
	items, err := CollectInventory()
	if err != nil {
		t.Fatal(err)
	}
	if missing := missingInventoryKeys(items); len(missing) > 0 {
		t.Fatalf("Linux inventory misses %v", missing)
	}
}
