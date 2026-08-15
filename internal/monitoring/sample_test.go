package monitoring

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeLinuxCollectorOutput(t *testing.T) {
	raw := strings.Join([]string{
		"__V4_HOST__", "vm-01",
		"__V4_UNAME__", "Linux 6.8.0 x86_64",
		"__V4_UPTIME__", "12345.6",
		"__V4_PROCESSES__", "87",
		"__V4_TCP__", "12",
		"__V4_CORES__", "4",
		"__V4_LOAD__", "0.10 0.20 0.30",
		"__V4_CPU__", "12.5 3.5 80.0 4.0",
		"__V4_MEM__", "MemTotal: 1024000 kB\nMemAvailable: 512000 kB\nSwapTotal: 204800 kB\nSwapFree: 102400 kB",
		"__V4_DISK__", "/dev/sda1 102400 51200 51200 50% /",
		"__V4_NET__", "eth0: 1024 10 2 3 0 0 0 0 2048 20 4 5 0 0 0 0",
		"__V4_ADDR__", "2: eth0    inet 192.0.2.10/24 brd 192.0.2.255 scope global eth0",
		"__V4_TOP__", "100 root sshd 2.0 1.0",
	}, "\n")
	sample, err := Normalize(raw, time.Date(2026, 8, 15, 1, 2, 3, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if sample.Hostname != "vm-01" || sample.ProcessCount != 87 || sample.TCPConnections != 12 || sample.CPU.Usage != 20 || sample.Memory.TotalBytes != 1024000*1024 || len(sample.Disk) != 1 || len(sample.Network) != 1 || sample.Network[0].ReceivePackets != 10 || sample.Network[0].TransmitErrors != 4 || len(sample.Network[0].Addresses) != 1 || len(sample.ProcessTop) != 1 {
		t.Fatalf("sample = %#v", sample)
	}
}
