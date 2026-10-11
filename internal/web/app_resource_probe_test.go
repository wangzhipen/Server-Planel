package web

import (
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestApplicationCapacityUsesManagedMountAndFreshPhysicalMemory(t *testing.T) {
	now := time.Now()
	s := monitoring.Sample{CapturedAt: now, Memory: monitoring.MemorySample{AvailableBytes: 256 << 20}, Swap: monitoring.SwapSample{TotalBytes: 8 << 30}, Disk: []monitoring.DiskSample{{Mount: "/", FreeBytes: 512 << 20}, {Mount: "/var/lib", FreeBytes: 1024 << 20}, {Mount: "/var/lib/server-panel/vm-data", FreeBytes: 20 << 30}}}
	disk, mem, err := applicationSampleCapacity(s, "/var/lib/server-panel-docker-broker", now)
	if err != nil || disk != 1024<<20 || mem != 256<<20 {
		t.Fatalf("wrong managed filesystem or swap counted: disk=%d mem=%d err=%v", disk, mem, err)
	}
	s.CapturedAt = now.Add(-time.Minute)
	if _, _, err := applicationSampleCapacity(s, "/var/lib/server-panel-docker-broker", now); err == nil {
		t.Fatal("stale sample approved")
	}
	s.CapturedAt = now
	s.Disk = nil
	if _, _, err := applicationSampleCapacity(s, "/var/lib/server-panel-docker-broker", now); err == nil {
		t.Fatal("missing disk capacity approved")
	}
	s.Disk = []monitoring.DiskSample{{Mount: "/", FreeBytes: 0}}
	disk, _, err = applicationSampleCapacity(s, "/var/lib/server-panel-docker-broker", now)
	if err != nil || disk != 0 {
		t.Fatal("real zero capacity was fabricated")
	}
}
