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
		"__V4_TOP__", "  PID USER     COMMAND         %CPU %MEM\n100 root sshd 2.0 1.0",
	}, "\n")
	sample, err := Normalize(raw, time.Date(2026, 8, 15, 1, 2, 3, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if sample.Hostname != "vm-01" || sample.ProcessCount != 87 || sample.TCPConnections != 12 || sample.CPU.Usage != 20 || sample.Memory.TotalBytes != 1024000*1024 || len(sample.Disk) != 1 || len(sample.Network) != 1 || sample.Network[0].ReceivePackets != 10 || sample.Network[0].TransmitErrors != 4 || len(sample.Network[0].Addresses) != 1 || len(sample.ProcessTop) != 1 {
		t.Fatalf("sample = %#v", sample)
	}
}

// vmstat columns are r b swpd free buff cache si so bi bo in cs us sy id wa st;
// the collector must print us/sy/id/wa ($13-$16). Shifting by one column read
// iowait as idle and reported an idle host as 100% busy.
func TestCollectorReadsVmstatUserSystemIdleIOWaitColumns(t *testing.T) {
	if !strings.Contains(collectorCommand, "vmstat 1 2 2>/dev/null | tail -1 | awk '{print $13, $14, $15, $16}'") {
		t.Fatal("collector must sample a live vmstat interval and print us, sy, id, wa")
	}
	raw := "__V4_HOST__\nweb01\n__V4_CPU__\n\n"
	sample, err := Normalize(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if sample.CPU.Usage != 0 {
		t.Fatalf("missing CPU columns must not be reported as busy, got %v", sample.CPU.Usage)
	}
}

func TestNormalizeReadsDistributionAndCPUModel(t *testing.T) {
	raw := "__V4_HOST__\nweb02\n__V4_UNAME__\nLinux 6.6.102 x86_64\n__V4_OSREL__\nAlibaba Cloud Linux\n4\n__V4_CPUMODEL__\nIntel(R) Xeon(R) Platinum\n"
	sample, err := Normalize(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if sample.OS != "Alibaba Cloud Linux" || sample.OSVersion != "4" || sample.CPUModel != "Intel(R) Xeon(R) Platinum" {
		t.Fatalf("os=%q version=%q cpu=%q", sample.OS, sample.OSVersion, sample.CPUModel)
	}
	fallback, err := Normalize("__V4_HOST__\nold\n__V4_UNAME__\nLinux 3.10 x86_64\n__V4_OSREL__\n\n\n", time.Now())
	if err != nil || fallback.OS != "Linux" {
		t.Fatalf("without os-release the uname name stays: %q %v", fallback.OS, err)
	}
}

func TestNormalizeComputesCPUFromProcStatSnapshots(t *testing.T) {
	raw := "__V4_HOST__\nh\n__V4_CPU__\ncpu  100 0 50 800 50 0 0 0 0 0\ncpu  130 0 60 850 60 0 0 0 0 0\n"
	sample, err := Normalize(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// deltas: user 30, system 10, idle 50, iowait 10 of 100 ticks.
	if sample.CPU.User != 30 || sample.CPU.System != 10 || sample.CPU.Idle != 50 || sample.CPU.IOWait != 10 || sample.CPU.Usage != 50 {
		t.Fatalf("cpu = %+v", sample.CPU)
	}
	vmstat, err := Normalize("__V4_HOST__\nh\n__V4_CPU__\n3 2 95 0\n", time.Now())
	if err != nil || vmstat.CPU.Idle != 95 || vmstat.CPU.Usage != 5 {
		t.Fatalf("vmstat fallback cpu = %+v %v", vmstat.CPU, err)
	}
}
