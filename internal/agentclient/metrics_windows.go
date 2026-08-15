//go:build windows

// Package agentclient provides the Windows Agent identity and normalized metrics collector.
package agentclient

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

type LinuxCollector struct{}

func Identity() (protocol.Identity, error) {
	host, err := os.Hostname()
	if err != nil {
		return protocol.Identity{}, err
	}
	output, err := powershell("(Get-CimInstance Win32_OperatingSystem | Select-Object Caption,Version,BuildNumber | ConvertTo-Json -Compress)")
	if err != nil {
		return protocol.Identity{}, err
	}
	var system struct{ Caption, Version, BuildNumber string }
	if json.Unmarshal(output, &system) != nil {
		return protocol.Identity{}, errors.New("read Windows version")
	}
	machine, err := powershell("(Get-ItemPropertyValue -Path 'HKLM:\\SOFTWARE\\Microsoft\\Cryptography' -Name MachineGuid)")
	if err != nil {
		return protocol.Identity{}, err
	}
	return protocol.Identity{Hostname: host, MachineID: strings.TrimSpace(string(machine)), OS: system.Caption, OSVersion: system.Version + " (" + system.BuildNumber + ")", Kernel: runtime.GOOS, Architecture: runtime.GOARCH, IPs: windowsAddresses(), RemoteDesktop: remoteDesktopCapability(system.Caption)}, nil
}

func remoteDesktopCapability(edition string) protocol.RemoteDesktop {
	capability := protocol.RemoteDesktop{}
	home := strings.Contains(strings.ToLower(edition), "home")
	status, err := powershell("(Get-Service -Name TermService -ErrorAction SilentlyContinue).Status")
	capability.ServiceRunning = err == nil && strings.EqualFold(strings.TrimSpace(string(status)), "Running")
	listener, err := net.DialTimeout("tcp", "127.0.0.1:3389", time.Second)
	if err == nil {
		capability.Listening = true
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
	enabled, err := powershell("(Get-ItemPropertyValue -Path 'HKLM:\\System\\CurrentControlSet\\Control\\Terminal Server' -Name fDenyTSConnections)")
	capability.Enabled = err == nil && strings.TrimSpace(string(enabled)) == "0"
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
	script := "$o=Get-CimInstance Win32_OperatingSystem;$c=Get-CimInstance Win32_Processor;$d=Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3';$p=Get-Process | Sort-Object WorkingSet64 -Descending | Select-Object -First 10 Id,ProcessName,WorkingSet64;[pscustomobject]@{Total=$o.TotalVisibleMemorySize;Free=$o.FreePhysicalMemory;Boot=$o.LastBootUpTime;Processes=(Get-Process).Count;Tcp=(Get-NetTCPConnection -ErrorAction SilentlyContinue).Count;Cores=($c | Measure-Object NumberOfLogicalProcessors -Sum).Sum;Cpu=(Get-Counter '\\Processor(_Total)\\% Processor Time').CounterSamples[0].CookedValue;Disks=$d;Top=$p}|ConvertTo-Json -Depth 4 -Compress"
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
		sample.ProcessTop = append(sample.ProcessTop, monitoring.ProcessSample{PID: item.Id, Name: item.ProcessName, Memory: float64(item.WorkingSet64)})
	}
	for _, address := range identity.IPs {
		sample.Network = append(sample.Network, monitoring.NetworkSample{Interface: address.Interface, Addresses: []string{address.Address}})
	}
	return sample, nil
}

func powershell(script string) ([]byte, error) {
	return exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).Output()
}
