//go:build windows && integration

package agentclient

import (
	"strings"
	"testing"
	"time"
)

// TestWindowsCollectorIntegration exercises the real local Windows CIM and
// performance-counter path. It is deliberately opt-in because it needs a host.
func TestWindowsCollectorIntegration(t *testing.T) {
	sample, err := (&LinuxCollector{}).Collect(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if sample.Hostname == "" || sample.OS == "" || sample.Memory.TotalBytes <= 0 || sample.CPU.Cores <= 0 || len(sample.Disk) == 0 {
		t.Fatalf("incomplete Windows sample: %#v", sample)
	}
	identity, err := Identity()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(identity.OS), "home") {
		for _, protocol := range identity.RemoteDesktop.AvailableProtocols {
			if protocol == "rdp" {
				t.Fatalf("Windows Home exposed RDP capability: %#v", identity.RemoteDesktop)
			}
		}
	}
}
