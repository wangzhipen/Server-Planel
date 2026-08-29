//go:build windows

package agentclient

import (
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func CollectInventory() ([]protocol.InventoryItem, error) {
	return nil, errors.New("Linux inventory is unavailable on Windows Agent")
}
func InventoryCapabilities() []string {
	return []string{"monitoring", "files", "terminal", "processes", "network"}
}
