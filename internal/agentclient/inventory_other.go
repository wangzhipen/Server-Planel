//go:build !linux && !windows

package agentclient

import (
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func CollectInventory() ([]protocol.InventoryItem, error) {
	return nil, errors.New("Linux inventory is unavailable on this platform")
}
func InventoryCapabilities() []string { return nil }
