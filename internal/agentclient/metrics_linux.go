// Package agentclient provides Linux-only collection for the common monitoring.Sample payload.
package agentclient

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

type LinuxCollector struct {
	previousCPU     cpuTimes
	previousNetwork map[string]netCounters
	previousDisk    map[string]diskCounters
	at              time.Time
	// failedServices is refreshed once a minute; systemctl is cheap but the
	// sample is sent far more often.
	failedServices   []string
	failedServicesAt time.Time
	diskHealth       diskHealthProbe
}
type cpuTimes struct{ user, system, idle, iowait, total uint64 }
type netCounters struct{ rx, tx int64 }
type diskCounters struct{ read, write int64 }

func Identity() (protocol.Identity, error) {
	if runtime.GOOS != "linux" {
		return protocol.Identity{}, errors.New("Linux Agent can only run on Linux")
	}
	host, err := os.Hostname()
	if err != nil {
		return protocol.Identity{}, err
	}
	release := readKeyValues("/etc/os-release")
	kernel := strings.TrimSpace(readFile("/proc/version"))
	if fields := strings.Fields(kernel); len(fields) > 2 {
		kernel = fields[2]
	}
	machineID, err := readMachineID()
	if err != nil {
		return protocol.Identity{}, err
	}
	return protocol.Identity{Hostname: host, MachineID: machineID, OS: release["NAME"], OSVersion: release["VERSION_ID"], Kernel: kernel, Architecture: runtime.GOARCH, IPs: networkAddresses(), RemoteDesktop: linuxDesktopCapability(), Capabilities: InventoryCapabilities()}, nil
}

func linuxDesktopCapability() protocol.RemoteDesktop {
	cap := protocol.RemoteDesktop{}
	// An RDP server such as xrdp creates its own X sessions, so it is usable
	// even when the Agent runs without a display.
	rdpReady := probeRDP(3389)
	if rdpReady {
		cap.RDP = &protocol.DesktopProtocolCapability{Supported: true, Enabled: true, ServiceRunning: true, Listener: true, Installed: true, Running: true, Port: 3389, Provider: "xrdp"}
	}
	markReady := func(preferred string, protocols ...string) protocol.RemoteDesktop {
		cap.Supported, cap.Enabled, cap.ServiceRunning, cap.Listening = true, true, true, true
		cap.PreferredProtocol = preferred
		cap.AvailableProtocols = protocols
		return cap
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		if rdpReady {
			return markReady("rdp", "rdp")
		}
		cap.Reason = "Linux GUI session is unavailable"
		return cap
	}
	vncPort, ready, _ := probeVNC([]int{5900, 5901})
	cap.VNC = &protocol.DesktopProtocolCapability{Supported: ready, Enabled: ready, ServiceRunning: ready, Listener: ready, Installed: ready, Running: ready, Port: vncPort, Provider: "vnc"}
	if ready {
		if rdpReady {
			return markReady("vnc", "vnc", "rdp")
		}
		return markReady("vnc", "vnc")
	}
	if rdpReady {
		return markReady("rdp", "rdp")
	}
	cap.Reason = "No localhost VNC service returned an RFB greeting"
	cap.VNC.Reason = cap.Reason
	return cap
}

func networkAddresses() []protocol.NetworkAddress {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	addresses := []protocol.NetworkAddress{}
	for _, item := range interfaces {
		if item.Flags&net.FlagLoopback != 0 || item.Flags&net.FlagUp == 0 {
			continue
		}
		values, err := item.Addrs()
		if err != nil {
			continue
		}
		for _, value := range values {
			if ip, _, err := net.ParseCIDR(value.String()); err == nil && !ip.IsLoopback() {
				addresses = append(addresses, protocol.NetworkAddress{Interface: item.Name, Address: ip.String()})
			}
		}
	}
	return addresses
}

func readMachineID() (string, error) {
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		body, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(body)) != "" {
			return strings.TrimSpace(string(body)), nil
		}
	}
	return "", errors.New("machine identity is unavailable")
}
func (c *LinuxCollector) Collect(now time.Time) (monitoring.Sample, error) {
	if runtime.GOOS != "linux" {
		return monitoring.Sample{}, errors.New("Linux metrics are unavailable on this operating system")
	}
	identity, err := Identity()
	if err != nil {
		return monitoring.Sample{}, err
	}
	s := monitoring.Sample{Source: "agent", ConnectionStatus: "online", CapturedAt: now.UTC(), Hostname: identity.Hostname, OS: identity.OS, OSVersion: identity.OSVersion, Kernel: identity.Kernel, Architecture: identity.Architecture, Disk: []monitoring.DiskSample{}, DiskIO: []monitoring.DiskIOSample{}, Network: []monitoring.NetworkSample{}, ProcessTop: []monitoring.ProcessSample{}}
	cpu := parseCPU(readFile("/proc/stat"))
	s.CPU.Cores = runtime.NumCPU()
	if c.previousCPU.total > 0 && cpu.total > c.previousCPU.total {
		total := float64(cpu.total - c.previousCPU.total)
		s.CPU.User = 100 * float64(cpu.user-c.previousCPU.user) / total
		s.CPU.System = 100 * float64(cpu.system-c.previousCPU.system) / total
		s.CPU.Idle = 100 * float64(cpu.idle-c.previousCPU.idle) / total
		s.CPU.IOWait = 100 * float64(cpu.iowait-c.previousCPU.iowait) / total
		s.CPU.Usage = 100 - s.CPU.Idle
	}
	c.previousCPU = cpu
	mem := readKeyValues("/proc/meminfo")
	s.Memory.TotalBytes = kilobytes(mem["MemTotal"])
	s.Memory.AvailableBytes = kilobytes(mem["MemAvailable"])
	s.Memory.UsedBytes = s.Memory.TotalBytes - s.Memory.AvailableBytes
	if s.Memory.TotalBytes > 0 {
		s.Memory.Usage = 100 * float64(s.Memory.UsedBytes) / float64(s.Memory.TotalBytes)
	}
	s.Swap.TotalBytes = kilobytes(mem["SwapTotal"])
	s.Swap.UsedBytes = s.Swap.TotalBytes - kilobytes(mem["SwapFree"])
	up := strings.Fields(readFile("/proc/uptime"))
	if len(up) > 0 {
		s.UptimeSeconds, _ = strconv.ParseFloat(up[0], 64)
		s.BootTime = now.Add(-time.Duration(s.UptimeSeconds * float64(time.Second))).UTC()
	}
	load := strings.Fields(readFile("/proc/loadavg"))
	if len(load) > 2 {
		s.Load.One, _ = strconv.ParseFloat(load[0], 64)
		s.Load.Five, _ = strconv.ParseFloat(load[1], 64)
		s.Load.Fifteen, _ = strconv.ParseFloat(load[2], 64)
	}
	s.Network = c.network(now)
	s.DiskIO = c.disk(now)
	s.Disk = c.disks()
	s.ProcessCount = countProcesses()
	s.TCPConnections = countTCPConnections()
	s.ProcessTop = topProcesses()
	s.FailedServices = c.failedSystemdServices(now)
	s.ClockSynced = clockSynced()
	s.DiskHealth = c.diskHealth.get(now)
	s.GPUs = hostGPUs.get(now)
	s.RAIDs = hostRAIDs.get(now)
	s.Node = nodeCounters(mem, s.Disk)
	c.at = now
	return s, nil
}
func parseCPU(raw string) cpuTimes {
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) >= 6 && f[0] == "cpu" {
			n := func(i int) uint64 {
				if i >= len(f) {
					return 0
				}
				v, _ := strconv.ParseUint(f[i], 10, 64)
				return v
			}
			return cpuTimes{n(1), n(3), n(4), n(5), n(1) + n(2) + n(3) + n(4) + n(5) + n(6) + n(7) + n(8)}
		}
	}
	return cpuTimes{}
}
func (c *LinuxCollector) network(now time.Time) []monitoring.NetworkSample {
	out := []monitoring.NetworkSample{}
	if c.previousNetwork == nil {
		c.previousNetwork = map[string]netCounters{}
	}
	addresses := interfaceAddresses()
	seconds := now.Sub(c.at).Seconds()
	for _, line := range strings.Split(readFile("/proc/net/dev"), "\n") {
		p := strings.SplitN(line, ":", 2)
		if len(p) != 2 {
			continue
		}
		f := strings.Fields(p[1])
		if len(f) < 16 {
			continue
		}
		rx, _ := strconv.ParseInt(f[0], 10, 64)
		tx, _ := strconv.ParseInt(f[8], 10, 64)
		name := strings.TrimSpace(p[0])
		item := monitoring.NetworkSample{Interface: name, Addresses: addresses[name], ReceiveBytes: rx, TransmitBytes: tx, ReceivePackets: parseInt64(f[1]), ReceiveErrors: parseInt64(f[2]), ReceiveDrops: parseInt64(f[3]), TransmitPackets: parseInt64(f[9]), TransmitErrors: parseInt64(f[10]), TransmitDrops: parseInt64(f[11])}
		if old, ok := c.previousNetwork[name]; ok && seconds > 0 {
			item.ReceiveRateBytes = float64(max64(rx-old.rx, 0)) / seconds
			item.TransmitRateBytes = float64(max64(tx-old.tx, 0)) / seconds
		}
		c.previousNetwork[name] = netCounters{rx, tx}
		out = append(out, item)
	}
	return out
}
func (c *LinuxCollector) disk(now time.Time) []monitoring.DiskIOSample {
	out := []monitoring.DiskIOSample{}
	if c.previousDisk == nil {
		c.previousDisk = map[string]diskCounters{}
	}
	seconds := now.Sub(c.at).Seconds()
	for _, line := range strings.Split(readFile("/proc/diskstats"), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || !wholeDisk(f[2]) {
			continue
		}
		read, _ := strconv.ParseInt(f[5], 10, 64)
		write, _ := strconv.ParseInt(f[9], 10, 64)
		read *= 512
		write *= 512
		item := monitoring.DiskIOSample{Device: f[2], ReadBytes: read, WriteBytes: write}
		if old, ok := c.previousDisk[f[2]]; ok && seconds > 0 {
			item.ReadRateBytes = float64(max64(read-old.read, 0)) / seconds
			item.WriteRateBytes = float64(max64(write-old.write, 0)) / seconds
		}
		c.previousDisk[f[2]] = diskCounters{read, write}
		out = append(out, item)
	}
	return out
}
func (c *LinuxCollector) disks() []monitoring.DiskSample {
	out := []monitoring.DiskSample{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, _ := exec.CommandContext(ctx, "df", "-P", "-B1", "-x", "tmpfs", "-x", "devtmpfs").Output()
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[0] == "Filesystem" {
			continue
		}
		total, _ := strconv.ParseInt(f[1], 10, 64)
		used, _ := strconv.ParseInt(f[2], 10, 64)
		free, _ := strconv.ParseInt(f[3], 10, 64)
		usage, _ := strconv.ParseFloat(strings.TrimSuffix(f[4], "%"), 64)
		out = append(out, monitoring.DiskSample{Filesystem: f[0], TotalBytes: total, UsedBytes: used, FreeBytes: free, Usage: usage, Mount: strings.Join(f[5:], " ")})
	}
	return out
}
func countProcesses() int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err == nil {
			count++
		}
	}
	return count
}
func countTCPConnections() int {
	count := 0
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		lines := strings.Split(strings.TrimSpace(readFile(path)), "\n")
		if len(lines) > 1 {
			count += len(lines) - 1
		}
	}
	return count
}
func interfaceAddresses() map[string][]string {
	result := map[string][]string{}
	interfaces, _ := net.Interfaces()
	for _, item := range interfaces {
		addresses, _ := item.Addrs()
		for _, address := range addresses {
			result[item.Name] = append(result[item.Name], address.String())
		}
	}
	return result
}
func topProcesses() []monitoring.ProcessSample {
	b, err := exec.Command("ps", "-eo", "pid,user:32,comm,%cpu,%mem", "--sort=-%cpu").Output()
	if err != nil {
		return []monitoring.ProcessSample{}
	}
	out := []monitoring.ProcessSample{}
	for i, line := range strings.Split(string(b), "\n") {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		cpu, _ := strconv.ParseFloat(f[3], 64)
		mem, _ := strconv.ParseFloat(f[4], 64)
		out = append(out, monitoring.ProcessSample{PID: pid, User: f[1], Name: f[2], CPU: cpu, Memory: mem})
		if len(out) == 10 {
			break
		}
	}
	return out
}
func readFile(path string) string { b, _ := os.ReadFile(path); return string(b) }
func readKeyValues(path string) map[string]string {
	out := map[string]string{}
	file, err := os.Open(path)
	if err != nil {
		return out
	}
	defer file.Close()
	scan := bufio.NewScanner(file)
	for scan.Scan() {
		line := scan.Text()
		p := strings.SplitN(line, ":", 2)
		if len(p) != 2 {
			p = strings.SplitN(line, "=", 2)
		}
		if len(p) == 2 {
			out[p[0]] = strings.Trim(strings.TrimSpace(p[1]), "\"")
		}
	}
	return out
}
func kilobytes(v string) int64 {
	f := strings.Fields(v)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseInt(f[0], 10, 64)
	return n * 1024
}
func max64(v, min int64) int64 {
	if v < min {
		return min
	}
	return v
}

func (c *LinuxCollector) failedSystemdServices(now time.Time) []string {
	if !c.failedServicesAt.IsZero() && now.Sub(c.failedServicesAt) < time.Minute {
		return c.failedServices
	}
	c.failedServicesAt = now
	c.failedServices = nil
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return nil
	}
	output, err := exec.Command("systemctl", "list-units", "--type=service", "--all", "--plain", "--no-legend", "--no-pager").Output()
	if err == nil {
		c.failedServices = parseFailedServices(string(output))
	}
	return c.failedServices
}
