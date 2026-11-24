package agentclient

import (
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// inventoryContract is what every Agent's inventory reports, whatever the
// OS, so the panel reads one shape: a key ending in ":" stands for any key
// with that prefix. Linux adds its load average (Windows has none).
var inventoryContract = []string{
	"system/hostname", "system/os", "system/distribution", "system/distribution_version", "system/kernel", "system/arch",
	"cpu/model", "cpu/cores",
	"memory/total_bytes", "memory/available_bytes", "memory/used_bytes", "memory/swap_total_bytes", "memory/swap_free_bytes",
	"disk/", "network/interface:", "process/count", "process/pid:",
	"service/unit_count", "software/", "docker/status", "package/manager", "package/database", "agent/collected_at",
}

// missingInventoryKeys lists the contract entries the items do not cover.
func missingInventoryKeys(items []protocol.InventoryItem) []string {
	missing := []string{}
	for _, want := range inventoryContract {
		category, key, _ := strings.Cut(want, "/")
		found := false
		for _, item := range items {
			if item.Category != category {
				continue
			}
			if key == "" || item.Key == key || (strings.HasSuffix(key, ":") && strings.HasPrefix(item.Key, key)) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, want)
		}
	}
	return missing
}
