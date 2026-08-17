//go:build windows

// Package agentclient provides the Windows Agent identity and normalized metrics collector.
package agentclient

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"golang.org/x/sys/windows/registry"
)

type LinuxCollector struct{}

func Identity() (protocol.Identity, error) {
	host, err := os.Hostname()
	if err != nil {
		return protocol.Identity{}, err
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return protocol.Identity{}, err
	}
	caption, _, err := key.GetStringValue("ProductName")
	if err != nil {
		key.Close()
		return protocol.Identity{}, err
	}
	version, _, _ := key.GetStringValue("DisplayVersion")
	if version == "" {
		version, _, _ = key.GetStringValue("ReleaseId")
	}
	build, _, _ := key.GetStringValue("CurrentBuildNumber")
	key.Close()
	machineKey, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE)
	if err != nil {
		return protocol.Identity{}, err
	}
	machine, _, err := machineKey.GetStringValue("MachineGuid")
	machineKey.Close()
	if err != nil {
		return protocol.Identity{}, err
	}
	return protocol.Identity{Hostname: host, MachineID: strings.TrimSpace(machine), OS: caption, OSVersion: strings.TrimSpace(version + " (" + build + ")"), Kernel: runtime.GOOS, Architecture: runtime.GOARCH, IPs: windowsAddresses(), RemoteDesktop: remoteDesktopCapability(caption)}, nil
}

func remoteDesktopCapability(edition string) protocol.RemoteDesktop {
	capability := protocol.RemoteDesktop{}
	home := strings.Contains(strings.ToLower(edition), "home")
	listener, err := net.DialTimeout("tcp", "127.0.0.1:3389", time.Second)
	if err == nil {
		capability.Listening = true
		capability.ServiceRunning = true
		_ = listener.Close()
	}
	vnc, vncErr := net.DialTimeout("tcp", "127.0.0.1:5900", time.Second)
	if vncErr == nil {
		capability.AvailableProtocols = append(capability.AvailableProtocols, "vnc")
		_ = vnc.Close()
	}
	if capability.Listening {
		capability.AvailableProtocols = append(capability.AvailableProtocols, "rdp")
	}
	if home && !capability.Listening && len(capability.AvailableProtocols) == 0 {
		capability.Reason = "Windows Home requires a localhost VNC service."
	}
	if !home && capability.Listening {
		capability.PreferredProtocol = "rdp"
	} else if len(capability.AvailableProtocols) > 0 {
		capability.PreferredProtocol = capability.AvailableProtocols[0]
	}
	capability.Supported = len(capability.AvailableProtocols) > 0
	if !capability.Supported && capability.Reason == "" {
		capability.Reason = "No supported local desktop service is listening."
	}
	if home {
		capability.Enabled = len(capability.AvailableProtocols) > 0
		capability.ServiceRunning = capability.Enabled
	}
	if !home {
		terminalKey, openErr := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Terminal Server`, registry.QUERY_VALUE)
		if openErr == nil {
			denied, _, readErr := terminalKey.GetIntegerValue("fDenyTSConnections")
			terminalKey.Close()
			capability.Enabled = readErr == nil && denied == 0
		}
	}
	if !home && (!capability.Enabled || !capability.ServiceRunning || !capability.Listening) {
		capability.Reason = "Remote Desktop is not enabled and listening locally."
		capability.Supported = len(capability.AvailableProtocols) > 0
	}
	return capability
}

func windowsAddresses() []protocol.NetworkAddress {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	result := []protocol.NetworkAddress{}
	for _, item := range interfaces {
		if item.Flags&net.FlagUp == 0 || item.Flags&net.FlagLoopback != 0 {
			continue
		}
		values, _ := item.Addrs()
		for _, value := range values {
			if ip, _, err := net.ParseCIDR(value.String()); err == nil && !ip.IsLoopback() {
				result = append(result, protocol.NetworkAddress{Interface: item.Name, Address: ip.String()})
			}
		}
	}
	return result
}

func (c *LinuxCollector) Collect(now time.Time) (monitoring.Sample, error) {
	identity, err := Identity()
	if err != nil {
		return monitoring.Sample{}, err
	}
	// A single CIM query keeps Windows metrics internally consistent at one sample time.
	script := "$o=Get-CimInstance Win32_OperatingSystem;$c=Get-CimInstance Win32_Processor;$d=Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3';$p=Get-Process | Sort-Object WorkingSet64 -Descending | Select-Object -First 10 Id,ProcessName,WorkingSet64;[pscustomobject]@{Total=$o.TotalVisibleMemorySize;Free=$o.FreePhysicalMemory;Boot=$o.LastBootUpTime;Processes=(Get-Process).Count;Tcp=(Get-NetTCPConnection -ErrorAction SilentlyContinue).Count;Cores=($c | Measure-Object NumberOfLogicalProcessors -Sum).Sum;Cpu=($c | Measure-Object LoadPercentage -Average).Average;Disks=$d;Top=$p}|ConvertTo-Json -Depth 4 -Compress"
	body, err := powershell(script)
	if err != nil {
		return monitoring.Sample{}, err
	}
	var raw struct {
		Total, Free           int64
		Boot                  string
		Processes, Tcp, Cores int
		Cpu                   float64
		Disks                 []struct {
			DeviceID        string
			Size, FreeSpace int64
		}
		Top []struct {
			Id           int
			ProcessName  string
			WorkingSet64 int64
		}
	}
	if err = json.Unmarshal(body, &raw); err != nil {
		return monitoring.Sample{}, err
	}
	total, available := raw.Total*1024, raw.Free*1024
	used := total - available
	sample := monitoring.Sample{Source: "agent", ConnectionStatus: "online", CapturedAt: now.UTC(), Hostname: identity.Hostname, OS: identity.OS, OSVersion: identity.OSVersion, Kernel: identity.Kernel, Architecture: identity.Architecture, ProcessCount: raw.Processes, TCPConnections: raw.Tcp, CPU: monitoring.CPUSample{Usage: raw.Cpu, Cores: raw.Cores}, Memory: monitoring.MemorySample{TotalBytes: total, AvailableBytes: available, UsedBytes: used}, Disk: []monitoring.DiskSample{}, ProcessTop: []monitoring.ProcessSample{}, Network: []monitoring.NetworkSample{}}
	if total > 0 {
		sample.Memory.Usage = float64(used) * 100 / float64(total)
	}
	if boot, parseErr := time.Parse(time.RFC3339, raw.Boot); parseErr == nil {
		sample.BootTime = boot.UTC()
		sample.UptimeSeconds = now.Sub(sample.BootTime).Seconds()
	}
	for _, disk := range raw.Disks {
		used := disk.Size - disk.FreeSpace
		usage := 0.0
		if disk.Size > 0 {
			usage = float64(used) * 100 / float64(disk.Size)
		}
		sample.Disk = append(sample.Disk, monitoring.DiskSample{Filesystem: disk.DeviceID, Mount: disk.DeviceID, TotalBytes: disk.Size, FreeBytes: disk.FreeSpace, UsedBytes: used, Usage: usage})
	}
	for _, item := range raw.Top {
		sample.ProcessTop = append(sample.ProcessTop, monitoring.ProcessSample{PID: item.Id, Name: item.ProcessName, Memory: memoryPercent(item.WorkingSet64, total)})
	}
	for _, address := range identity.IPs {
		sample.Network = append(sample.Network, monitoring.NetworkSample{Interface: address.Interface, Addresses: []string{address.Address}})
	}
	return sample, nil
}

func memoryPercent(used, total int64) float64 {
	if used <= 0 || total <= 0 {
		return 0
	}
	return float64(used) * 100 / float64(total)
}

func powershell(script string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, powershellExecutable(), "-NoProfile", "-NonInteractive", "-Command", script).Output()
}
