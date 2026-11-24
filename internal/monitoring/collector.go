package monitoring

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

type DirectCollector struct {
	Resolver *remote.DirectResolver
	SSH      remote.Connector
	HostKey  ssh.HostKeyCallback
	Now      func() time.Time
	rates    rateTracker
}

type networkSnapshot struct {
	capturedAt time.Time
	interfaces map[string]NetworkSample
	disks      map[string]DiskIOSample
}

func NewDirectCollector(resolver *remote.DirectResolver, client remote.Connector, hostKey ssh.HostKeyCallback) *DirectCollector {
	return &DirectCollector{Resolver: resolver, SSH: client, HostKey: hostKey, Now: time.Now}
}

func (c *DirectCollector) Collect(ctx context.Context, user hosts.User, hostID string) (Sample, error) {
	if c == nil || c.Resolver == nil || c.SSH == nil || c.HostKey == nil {
		return Sample{}, fmt.Errorf("direct monitoring collector is not configured")
	}
	connection, err := c.Resolver.Resolve(ctx, user, hostID)
	if err != nil {
		return Sample{}, err
	}
	sshConnection, err := c.SSH.Connect(ctx, connection, c.HostKey)
	if err != nil {
		return Sample{}, err
	}
	defer sshConnection.Close()
	output, err := sshConnection.Run(ctx, collectorCommand)
	if err != nil {
		return Sample{}, err
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	sample, err := Normalize(output, now())
	if err != nil {
		return Sample{}, err
	}
	c.applyRates(hostID, &sample)
	return sample, nil
}

func (c *DirectCollector) applyRates(hostID string, sample *Sample) { c.rates.apply(hostID, sample) }

// rateTracker turns cumulative network/disk counters into per-second rates
// using the previous sample of the same host.
type rateTracker struct {
	mu       sync.Mutex
	previous map[string]networkSnapshot
}

func (c *rateTracker) apply(hostID string, sample *Sample) {
	if sample == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.previous == nil {
		c.previous = map[string]networkSnapshot{}
	}
	if previous, found := c.previous[hostID]; found {
		seconds := sample.CapturedAt.Sub(previous.capturedAt).Seconds()
		if seconds > 0 {
			for index := range sample.Network {
				if earlier, exists := previous.interfaces[sample.Network[index].Interface]; exists {
					sample.Network[index].ReceiveRateBytes = nonNegativeRate(sample.Network[index].ReceiveBytes-earlier.ReceiveBytes, seconds)
					sample.Network[index].TransmitRateBytes = nonNegativeRate(sample.Network[index].TransmitBytes-earlier.TransmitBytes, seconds)
				}
			}
			for index := range sample.DiskIO {
				if earlier, exists := previous.disks[sample.DiskIO[index].Device]; exists {
					sample.DiskIO[index].ReadRateBytes = nonNegativeRate(sample.DiskIO[index].ReadBytes-earlier.ReadBytes, seconds)
					sample.DiskIO[index].WriteRateBytes = nonNegativeRate(sample.DiskIO[index].WriteBytes-earlier.WriteBytes, seconds)
				}
			}
		}
	}
	interfaces := make(map[string]NetworkSample, len(sample.Network))
	for _, item := range sample.Network {
		interfaces[item.Interface] = item
	}
	disks := make(map[string]DiskIOSample, len(sample.DiskIO))
	for _, item := range sample.DiskIO {
		disks[item.Device] = item
	}
	c.previous[hostID] = networkSnapshot{capturedAt: sample.CapturedAt, interfaces: interfaces, disks: disks}
}

func nonNegativeRate(delta int64, seconds float64) float64 {
	if delta <= 0 || seconds <= 0 {
		return 0
	}
	return float64(delta) / seconds
}

// collectorCommand is fixed server-owned code; no user input is interpolated.
const collectorCommand = `LC_ALL=C; printf '__V4_HOST__\n'; hostname; printf '__V4_UNAME__\n'; uname -srm; printf '__V4_UPTIME__\n'; awk '{print $1}' /proc/uptime; printf '__V4_PROCESSES__\n'; ps -e --no-headers 2>/dev/null | wc -l; printf '__V4_TCP__\n'; ss -tan 2>/dev/null | tail -n +2 | wc -l; printf '__V4_CORES__\n'; nproc 2>/dev/null || getconf _NPROCESSORS_ONLN; printf '__V4_LOAD__\n'; awk '{print $1, $2, $3}' /proc/loadavg; printf '__V4_CPU__\n'; if [ -r /proc/stat ]; then head -n1 /proc/stat; sleep 0.3 2>/dev/null || sleep 1; head -n1 /proc/stat; else vmstat 1 2 2>/dev/null | tail -1 | awk '{print $13, $14, $15, $16}'; fi; printf '__V4_MEM__\n'; awk '/^(MemTotal|MemAvailable|SwapTotal|SwapFree):/ {print}' /proc/meminfo; printf '__V4_DISK__\n'; df -P -k -x tmpfs -x devtmpfs 2>/dev/null; printf '__V4_DISK_IO__\n'; cat /proc/diskstats 2>/dev/null; printf '__V4_NET__\n'; cat /proc/net/dev; printf '__V4_ADDR__\n'; ip -o addr show 2>/dev/null; printf '__V4_OSREL__\n'; (. /etc/os-release 2>/dev/null; printf '%s\n%s\n' "$NAME" "$VERSION_ID"); printf '__V4_CPUMODEL__\n'; awk -F': *' '/^model name/ {print $2; exit}' /proc/cpuinfo 2>/dev/null; printf '__V4_PRIV__\n'; if [ "$(id -u)" = 0 ]; then echo root; elif sudo -n true 2>/dev/null; then echo sudo; else echo none; fi; printf '__V4_TOP__\n'; ps -eo pid,user:32,comm,%cpu,%mem --sort=-%cpu 2>/dev/null | head -n 11`

// FillMissingRates gives a sample that carries counters but no rates (a
// Windows Agent up to r426) per-second network and disk I/O rates from the
// host's previous sample. Rates the Agent reported itself are kept.
func FillMissingRates(previous, current *Sample) {
	if previous == nil || current == nil {
		return
	}
	seconds := current.CapturedAt.Sub(previous.CapturedAt).Seconds()
	// Older than a few heartbeats: the delta no longer says what is happening now.
	if seconds <= 0 || seconds > 300 {
		return
	}
	networkRated := false
	for _, item := range current.Network {
		if item.ReceiveRateBytes > 0 || item.TransmitRateBytes > 0 {
			networkRated = true
			break
		}
	}
	if !networkRated {
		earlier := make(map[string]NetworkSample, len(previous.Network))
		for _, item := range previous.Network {
			earlier[item.Interface] = item
		}
		for index := range current.Network {
			if before, ok := earlier[current.Network[index].Interface]; ok {
				current.Network[index].ReceiveRateBytes = nonNegativeRate(current.Network[index].ReceiveBytes-before.ReceiveBytes, seconds)
				current.Network[index].TransmitRateBytes = nonNegativeRate(current.Network[index].TransmitBytes-before.TransmitBytes, seconds)
			}
		}
	}
	diskRated := false
	for _, item := range current.DiskIO {
		if item.ReadRateBytes > 0 || item.WriteRateBytes > 0 {
			diskRated = true
			break
		}
	}
	if !diskRated {
		earlier := make(map[string]DiskIOSample, len(previous.DiskIO))
		for _, item := range previous.DiskIO {
			earlier[item.Device] = item
		}
		for index := range current.DiskIO {
			if before, ok := earlier[current.DiskIO[index].Device]; ok {
				current.DiskIO[index].ReadRateBytes = nonNegativeRate(current.DiskIO[index].ReadBytes-before.ReadBytes, seconds)
				current.DiskIO[index].WriteRateBytes = nonNegativeRate(current.DiskIO[index].WriteBytes-before.WriteBytes, seconds)
			}
		}
	}
}
