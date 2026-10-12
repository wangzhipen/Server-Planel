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
	return protocol.Identity{Hostname: host, MachineID: strings.TrimSpace(machine), OS: caption, OSVersion: strings.TrimSpace(version + " (" + build + ")"), Kernel: runtime.GOOS, Architecture: runtime.GOARCH, IPs: windowsAddresses(), RemoteDesktop: remoteDesktopCapability(caption), Capabilities: InventoryCapabilities()}, nil
}

func remoteDesktopCapability(edition string) protocol.RemoteDesktop {
	home := strings.Contains(strings.ToLower(edition), "home")
	rdpListening := false
	if !home {
		listener, err := net.DialTimeout("tcp", "127.0.0.1:3389", time.Second)
		if err == nil {
			rdpListening = true
			_ = listener.Close()
		}
	}
	vncPort, vncListening, _ := probeVNC([]int{5900, 5901})
	rdpEnabled := false
	if !home {
		terminalKey, openErr := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Terminal Server`, registry.QUERY_VALUE)
		if openErr == nil {
			denied, _, readErr := terminalKey.GetIntegerValue("fDenyTSConnections")
			terminalKey.Close()
			rdpEnabled = readErr == nil && denied == 0
		}
	}
	capability := desktopCapabilityFromLocalServicesDetailed(home, rdpEnabled, rdpListening, vncListening, vncPort)
	if available, _ := builtinDesktopAvailable(); available {
		withBuiltinDesktop(&capability, rdpEnabled && rdpListening && !home)
	}
	return capability
}

// withBuiltinDesktop advertises the Agent's own screen server as the VNC
// provider. It needs no third-party server or password, so it is preferred
// over a local VNC service; a working RDP server stays preferred on Pro.
func withBuiltinDesktop(capability *protocol.RemoteDesktop, rdpPreferred bool) {
	capability.VNC = &protocol.DesktopProtocolCapability{Supported: true, Enabled: true, ServiceRunning: true, Listener: true, Installed: true, Running: true, Port: builtinDesktopPort, Provider: "agent-screen"}
	hasVNC := false
	for _, item := range capability.AvailableProtocols {
		hasVNC = hasVNC || item == "vnc"
	}
	if !hasVNC {
		capability.AvailableProtocols = append([]string{"vnc"}, capability.AvailableProtocols...)
	}
	capability.Supported, capability.Enabled, capability.Listening, capability.ServiceRunning = true, true, true, true
	capability.Reason = ""
	if !rdpPreferred {
		capability.PreferredProtocol = "vnc"
	}
}

// desktopCapabilityFromLocalServices keeps the protocol policy independent of
// the operating-system probes so it cannot mistake a healthy VNC fallback for
// an unavailable desktop service. Listening and ServiceRunning describe the
// selected local desktop surface, not just the Windows RDP listener.
func desktopCapabilityFromLocalServices(home, rdpEnabled, rdpListening, vncListening bool) protocol.RemoteDesktop {
	return desktopCapabilityFromLocalServicesDetailed(home, rdpEnabled, rdpListening, vncListening, 5900)
}

func desktopCapabilityFromLocalServicesDetailed(home, rdpEnabled, rdpListening, vncListening bool, vncPort int) protocol.RemoteDesktop {
	capability := protocol.RemoteDesktop{Listening: rdpListening || vncListening}
	rdpCap := &protocol.DesktopProtocolCapability{Supported: rdpListening && !home, Enabled: rdpEnabled, ServiceRunning: rdpListening, Listener: rdpListening, Port: 3389, Provider: "windows-rdp"}
	vncCap := &protocol.DesktopProtocolCapability{Supported: vncListening, Enabled: vncListening, ServiceRunning: vncListening, Listener: vncListening, Installed: vncListening, Running: vncListening, Port: vncPort, Provider: "vnc"}
	if home {
		rdpCap.Reason = "Windows Home does not provide a supported RDP server."
	}
	if !vncListening {
		vncCap.Reason = "No localhost VNC service returned an RFB greeting."
	}
	capability.RDP, capability.VNC = rdpCap, vncCap
	if vncListening {
		capability.AvailableProtocols = append(capability.AvailableProtocols, "vnc")
	}
	if rdpListening && !home {
		capability.AvailableProtocols = append(capability.AvailableProtocols, "rdp")
	}
	capability.Supported = len(capability.AvailableProtocols) > 0
	capability.ServiceRunning = capability.Listening
	if home {
		capability.Enabled = vncListening
		if vncListening {
			capability.PreferredProtocol = "vnc"
		} else {
			capability.Reason = "Windows Home requires a localhost VNC service."
		}
		return capability
	}
	capability.Enabled = rdpEnabled || vncListening
	if rdpEnabled && rdpListening {
		capability.PreferredProtocol = "rdp"
	} else if vncListening {
		capability.PreferredProtocol = "vnc"
	} else if rdpListening {
		capability.PreferredProtocol = "rdp"
	}
	if !capability.Supported {
		capability.Reason = "No supported local desktop service is listening."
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
