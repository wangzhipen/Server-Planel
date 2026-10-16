//go:build windows

package agentclient

import (
	"testing"
	"time"
)

func TestCollectNativeWindows(t *testing.T) {
	collector := &LinuxCollector{}
	if _, err := collector.Collect(time.Now()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	sample, err := collector.Collect(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if sample.UptimeSeconds <= 0 || sample.BootTime.IsZero() || sample.Memory.TotalBytes <= 0 || len(sample.Disk) == 0 || sample.ProcessCount == 0 || sample.CPU.Cores == 0 {
		t.Fatalf("incomplete sample: %+v", sample)
	}
	t.Logf("cpu %+v", sample.CPU)
	t.Logf("memory %+v swap %+v uptime %.0fs boot %s", sample.Memory, sample.Swap, sample.UptimeSeconds, sample.BootTime)
	t.Logf("disks %+v", sample.Disk)
	t.Logf("disk io %+v", sample.DiskIO)
	for _, n := range sample.Network {
		t.Logf("net %s rx=%d tx=%d", n.Interface, n.ReceiveBytes, n.TransmitBytes)
	}
	t.Logf("processes %d tcp %d", sample.ProcessCount, sample.TCPConnections)
	for _, p := range sample.ProcessTop[:3] {
		t.Logf("top %+v", p)
	}
}
