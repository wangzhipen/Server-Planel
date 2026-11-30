// Package monitoring normalizes collector output into one server-owned sample model.
package monitoring

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

type Sample struct {
	Source           string    `json:"source"`
	ConnectionStatus string    `json:"connectionStatus,omitempty"`
	CapturedAt       time.Time `json:"capturedAt"`
	Hostname         string    `json:"hostname"`
	OS               string    `json:"os"`
	OSVersion        string    `json:"osVersion,omitempty"`
	Kernel           string    `json:"kernel"`
	Architecture     string    `json:"architecture"`
	UptimeSeconds    float64   `json:"uptimeSeconds"`
	BootTime         time.Time `json:"bootTime,omitempty"`
	ProcessCount     int       `json:"processCount"`
	TCPConnections   int       `json:"tcpConnections"`
	// ProcessStatus and ServiceStatus are collector-owned health signals. They
	// are optional for older Agents; collectors derive them from process count
	// and connection/service state when omitted.
	ProcessStatus string          `json:"processStatus,omitempty"`
	ServiceStatus string          `json:"serviceStatus,omitempty"`
	CPU           CPUSample       `json:"cpu"`
	Memory        MemorySample    `json:"memory"`
	Swap          SwapSample      `json:"swap"`
	Load          LoadSample      `json:"load"`
	Disk          []DiskSample    `json:"disk"`
	DiskIO        []DiskIOSample  `json:"diskIO"`
	Network       []NetworkSample `json:"network"`
	ProcessTop    []ProcessSample `json:"processTop"`
	// CPUModel comes from /proc/cpuinfo; empty when the collector cannot read it.
	CPUModel string `json:"cpuModel,omitempty"`
	// Privilege is what the collecting account may do: "root", "sudo"
	// (passwordless) or "none". Meaningful for Direct SSH hosts.
	Privilege string `json:"privilege,omitempty"`
	// FailedServices names the systemd services that have failed or keep
	// restarting (Linux Agents; empty when none or not reported).
	FailedServices []string `json:"failedServices,omitempty"`
	// ClockSynced is whether the kernel considers the clock synchronised
	// (Linux Agents since r471; nil when it cannot be read).
	ClockSynced *bool `json:"clockSynced,omitempty"`
	// DiskHealth is the SMART report of each physical disk (Linux Agents with
	// smartmontools; empty for virtual disks).
	DiskHealth []DiskHealth `json:"diskHealth,omitempty"`
	// GPUs are the NVIDIA cards (Agents on hosts with nvidia-smi).
	GPUs []GPUSample `json:"gpus,omitempty"`
	// RAIDs are the software RAID arrays and ZFS pools (Linux Agents).
	RAIDs []RAIDArray `json:"raids,omitempty"`
	// AgentVersion is filled in by the panel from the Agent's registration.
	AgentVersion string `json:"agentVersion,omitempty"`
	// Node is the raw counters behind the detailed dashboards. Only Linux Agents
	// report it, and only since this field exists.
	Node *NodeSample `json:"node,omitempty"`
}

// NodeSample carries a host's kernel counters as totals; Prometheus turns them
// into rates. They become the node_* series node_exporter would publish.
type NodeSample struct {
	CPUSeconds      map[string]float64 `json:"cpuSeconds,omitempty"`
	MemFreeBytes    int64              `json:"memFreeBytes"`
	MemCachedBytes  int64              `json:"memCachedBytes"`
	MemBufferBytes  int64              `json:"memBufferBytes"`
	ProcsRunning    int64              `json:"procsRunning"`
	ProcsBlocked    int64              `json:"procsBlocked"`
	Forks           int64              `json:"forks"`
	ContextSwitches int64              `json:"contextSwitches"`
	Interrupts      int64              `json:"interrupts"`
	FDAllocated     int64              `json:"fdAllocated"`
	FDMaximum       int64              `json:"fdMaximum"`
	TCPEstablished  int64              `json:"tcpEstablished"`
	TCPInUse        int64              `json:"tcpInUse"`
	TCPTimeWait     int64              `json:"tcpTimeWait"`
	TCPRetransmits  int64              `json:"tcpRetransmits"`
	TCPOutSegments  int64              `json:"tcpOutSegments"`
	ConntrackUsed   int64              `json:"conntrackUsed"`
	ConntrackLimit  int64              `json:"conntrackLimit"`
	Disks           []NodeDisk         `json:"disks,omitempty"`
	Filesystems     []NodeFilesystem   `json:"filesystems,omitempty"`
	Network         []NodeNetwork      `json:"network,omitempty"`
}

type NodeDisk struct {
	Device           string  `json:"device"`
	ReadBytes        int64   `json:"readBytes"`
	WrittenBytes     int64   `json:"writtenBytes"`
	Reads            int64   `json:"reads"`
	Writes           int64   `json:"writes"`
	IOSeconds        float64 `json:"ioSeconds"`
	ReadTimeSeconds  float64 `json:"readTimeSeconds"`
	WriteTimeSeconds float64 `json:"writeTimeSeconds"`
}

type NodeFilesystem struct {
	Mount      string `json:"mount"`
	Device     string `json:"device"`
	Type       string `json:"type"`
	SizeBytes  int64  `json:"sizeBytes"`
	AvailBytes int64  `json:"availBytes"`
	FreeBytes  int64  `json:"freeBytes"`
	Files      int64  `json:"files"`
	FilesFree  int64  `json:"filesFree"`
}

type NodeNetwork struct {
	Interface string `json:"interface"`
	RXBytes   int64  `json:"rxBytes"`
	TXBytes   int64  `json:"txBytes"`
	RXPackets int64  `json:"rxPackets"`
	TXPackets int64  `json:"txPackets"`
	RXErrors  int64  `json:"rxErrors"`
	TXErrors  int64  `json:"txErrors"`
	RXDrops   int64  `json:"rxDrops"`
	TXDrops   int64  `json:"txDrops"`
}

type CPUSample struct {
	Usage  float64 `json:"usage"`
	User   float64 `json:"user"`
	System float64 `json:"system"`
	Idle   float64 `json:"idle"`
	IOWait float64 `json:"iowait"`
	Cores  int     `json:"cores"`
}
type MemorySample struct {
	TotalBytes     int64   `json:"totalBytes"`
	UsedBytes      int64   `json:"usedBytes"`
	AvailableBytes int64   `json:"availableBytes"`
	CacheBytes     int64   `json:"cacheBytes"`
	Usage          float64 `json:"usage"`
}
type SwapSample struct {
	TotalBytes int64 `json:"totalBytes"`
	UsedBytes  int64 `json:"usedBytes"`
}
type LoadSample struct {
	One     float64 `json:"one"`
	Five    float64 `json:"five"`
	Fifteen float64 `json:"fifteen"`
}

// HostDisks drops container and package mounts (Docker and containerd
// overlays, Kubernetes pod volumes, snaps, overlay or squashfs file systems):
// they show the backing disk again or are read-only images, and a container
// that stops takes its mount away. Disk usage, forecasts and disk alerts are
// about the host's own file systems.
func HostDisks(disks []DiskSample) []DiskSample {
	out := disks[:0:0]
	for _, disk := range disks {
		if containerMount(disk.Mount) || disk.Filesystem == "overlay" || disk.Filesystem == "squashfs" || strings.HasPrefix(disk.Filesystem, "/dev/loop") {
			continue
		}
		out = append(out, disk)
	}
	return distinctFilesystems(out)
}

// distinctFilesystems keeps one mount per block device, the shortest: a bind
// mount such as /etc is the same filesystem counted twice.
func distinctFilesystems(disks []DiskSample) []DiskSample {
	first := map[string]int{}
	out := disks[:0:0]
	for _, disk := range disks {
		if !strings.HasPrefix(disk.Filesystem, "/dev/") {
			out = append(out, disk)
			continue
		}
		if at, seen := first[disk.Filesystem]; seen {
			if len(disk.Mount) < len(out[at].Mount) {
				out[at] = disk
			}
			continue
		}
		first[disk.Filesystem] = len(out)
		out = append(out, disk)
	}
	return out
}

// harmlessFailures are services that fail on most hosts without anything
// being wrong: the IPMI driver and crash-kernel arming on cloud VMs, and
// mcelog on AMD processors it does not support.
var harmlessFailures = map[string]bool{"ipmi": true, "kdump": true, "mcelog": true}

// HarmlessFailures lists the failures ignored on every host.
func HarmlessFailures() []string { return []string{"ipmi", "kdump", "mcelog"} }

// HostFailedServices drops the harmless failures and the ones the operator
// ignores on this host.
func HostFailedServices(failed, ignored []string) []string {
	skip := map[string]bool{}
	for _, name := range ignored {
		skip[strings.TrimSuffix(name, ".service")] = true
	}
	out := failed[:0:0]
	for _, name := range failed {
		name = strings.TrimSuffix(name, ".service")
		if harmlessFailures[name] || skip[name] {
			continue
		}
		out = append(out, name)
	}
	return out
}

func containerMount(mount string) bool {
	for _, prefix := range []string{"/var/lib/docker/", "/var/lib/containers/", "/var/lib/containerd/", "/run/containerd/", "/run/k3s/", "/var/lib/kubelet/", "/var/lib/rancher/k3s/agent/containerd/", "/snap/", "/var/snap/"} {
		if strings.HasPrefix(mount, prefix) {
			return true
		}
	}
	return false
}

type DiskSample struct {
	Filesystem string  `json:"filesystem"`
	Mount      string  `json:"mount"`
	TotalBytes int64   `json:"totalBytes"`
	UsedBytes  int64   `json:"usedBytes"`
	FreeBytes  int64   `json:"freeBytes"`
	Usage      float64 `json:"usage"`
}
type NetworkSample struct {
	Interface         string   `json:"interface"`
	Addresses         []string `json:"addresses,omitempty"`
	ReceiveBytes      int64    `json:"receiveBytes"`
	TransmitBytes     int64    `json:"transmitBytes"`
	ReceivePackets    int64    `json:"receivePackets"`
	TransmitPackets   int64    `json:"transmitPackets"`
	ReceiveErrors     int64    `json:"receiveErrors"`
	TransmitErrors    int64    `json:"transmitErrors"`
	ReceiveDrops      int64    `json:"receiveDrops"`
	TransmitDrops     int64    `json:"transmitDrops"`
	ReceiveRateBytes  float64  `json:"receiveRateBytes"`
	TransmitRateBytes float64  `json:"transmitRateBytes"`
}
type DiskIOSample struct {
	Device         string  `json:"device"`
	ReadBytes      int64   `json:"readBytes"`
	WriteBytes     int64   `json:"writeBytes"`
	ReadRateBytes  float64 `json:"readRateBytes"`
	WriteRateBytes float64 `json:"writeRateBytes"`
}
type ProcessSample struct {
	PID    int     `json:"pid"`
	User   string  `json:"user"`
	Name   string  `json:"name"`
	CPU    float64 `json:"cpu"`
	Memory float64 `json:"memory"`
}

func Normalize(raw string, capturedAt time.Time) (Sample, error) {
	sections := splitSections(raw)
	if strings.TrimSpace(sections["__V4_HOST__"]) == "" {
		return Sample{}, errors.New("collector output has no hostname")
	}
	sample := Sample{CapturedAt: capturedAt.UTC(), Hostname: firstLine(sections["__V4_HOST__"]), Disk: []DiskSample{}, DiskIO: []DiskIOSample{}, Network: []NetworkSample{}, ProcessTop: []ProcessSample{}}
	unam := strings.Fields(firstLine(sections["__V4_UNAME__"]))
	if len(unam) > 0 {
		sample.OS = unam[0]
	}
	if len(unam) > 1 {
		sample.Kernel = unam[1]
	}
	if len(unam) > 2 {
		sample.Architecture = strings.Join(unam[2:], " ")
	}
	// /etc/os-release names the distribution; uname only says "Linux".
	if release := strings.Split(strings.TrimSpace(sections["__V4_OSREL__"]), "\n"); strings.TrimSpace(release[0]) != "" {
		sample.OS = strings.TrimSpace(release[0])
		if len(release) > 1 {
			sample.OSVersion = strings.TrimSpace(release[1])
		}
	}
	sample.CPUModel = strings.TrimSpace(firstLine(sections["__V4_CPUMODEL__"]))
	sample.Privilege = strings.TrimSpace(firstLine(sections["__V4_PRIV__"]))
	sample.UptimeSeconds = parseFloat(firstLine(sections["__V4_UPTIME__"]))
	if sample.UptimeSeconds > 0 {
		sample.BootTime = capturedAt.UTC().Add(-time.Duration(sample.UptimeSeconds * float64(time.Second)))
	}
	sample.ProcessCount = parseInt(firstLine(sections["__V4_PROCESSES__"]))
	sample.TCPConnections = parseInt(firstLine(sections["__V4_TCP__"]))
	sample.CPU.Cores = parseInt(firstLine(sections["__V4_CORES__"]))
	load := strings.Fields(firstLine(sections["__V4_LOAD__"]))
	if len(load) > 0 {
		sample.Load.One = parseFloat(load[0])
	}
	if len(load) > 1 {
		sample.Load.Five = parseFloat(load[1])
	}
	if len(load) > 2 {
		sample.Load.Fifteen = parseFloat(load[2])
	}
	cpu := strings.Fields(firstLine(sections["__V4_CPU__"]))
	if stat, ok := cpuFromProcStat(sections["__V4_CPU__"]); ok {
		cpu = stat
	}
	if len(cpu) > 0 {
		sample.CPU.User = parseFloat(cpu[0])
	}
	if len(cpu) > 1 {
		sample.CPU.System = parseFloat(cpu[1])
	}
	if len(cpu) > 2 {
		sample.CPU.Idle = parseFloat(cpu[2])
	}
	if len(cpu) > 3 {
		sample.CPU.IOWait = parseFloat(cpu[3])
	}
	// Without an idle column the usage is unknown; never report a silent 100%.
	if len(cpu) > 2 {
		sample.CPU.Usage = clamp(100 - sample.CPU.Idle)
	}
	parseMemory(&sample, sections["__V4_MEM__"])
	parseDisk(&sample, sections["__V4_DISK__"])
	parseDiskIO(&sample, sections["__V4_DISK_IO__"])
	parseNetwork(&sample, sections["__V4_NET__"])
	parseAddresses(&sample, sections["__V4_ADDR__"])
	parseProcessTop(&sample, sections["__V4_TOP__"])
	return sample, nil
}

func splitSections(raw string) map[string]string {
	sections := map[string]string{}
	current := ""
	var body strings.Builder
	flush := func() {
		if current != "" {
			sections[current] = strings.TrimSpace(body.String())
		}
		body.Reset()
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "__V4_") && strings.HasSuffix(trimmed, "__") {
			flush()
			current = trimmed
			continue
		}
		if current != "" {
			body.WriteString(line)
			body.WriteByte('\n')
		}
	}
	flush()
	return sections
}
func firstLine(value string) string {
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		return strings.TrimSpace(value[:index])
	}
	return strings.TrimSpace(value)
}
func parseFloat(value string) float64 {
	parsed, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return parsed
}
func parseInt(value string) int { parsed, _ := strconv.Atoi(strings.TrimSpace(value)); return parsed }
func parseBytes(value, unit string) int64 {
	parsed, _ := strconv.ParseInt(value, 10, 64)
	if unit == "kB" {
		return parsed * 1024
	}
	return parsed
}
func clamp(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func parseMemory(sample *Sample, raw string) {
	values := map[string]int64{}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		values[strings.TrimSuffix(fields[0], ":")] = parseBytes(fields[1], fieldOr(fields, 2, ""))
	}
	sample.Memory.TotalBytes = values["MemTotal"]
	sample.Memory.AvailableBytes = values["MemAvailable"]
	sample.Memory.CacheBytes = values["Cached"]
	sample.Memory.UsedBytes = sample.Memory.TotalBytes - sample.Memory.AvailableBytes
	if sample.Memory.TotalBytes > 0 {
		sample.Memory.Usage = clamp(float64(sample.Memory.UsedBytes) * 100 / float64(sample.Memory.TotalBytes))
	}
	sample.Swap.TotalBytes = values["SwapTotal"]
	sample.Swap.UsedBytes = sample.Swap.TotalBytes - values["SwapFree"]
}
func fieldOr(fields []string, index int, fallback string) string {
	if len(fields) > index {
		return fields[index]
	}
	return fallback
}
func parseDisk(sample *Sample, raw string) {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[0] == "Filesystem" {
			continue
		}
		usage := strings.TrimSuffix(fields[4], "%")
		sample.Disk = append(sample.Disk, DiskSample{Filesystem: fields[0], TotalBytes: parseBytes(fields[1], "kB"), UsedBytes: parseBytes(fields[2], "kB"), FreeBytes: parseBytes(fields[3], "kB"), Usage: parseFloat(usage), Mount: strings.Join(fields[5:], " ")})
	}
}
func parseDiskIO(sample *Sample, raw string) {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 11 || strings.HasPrefix(fields[2], "loop") || strings.HasPrefix(fields[2], "ram") {
			continue
		}
		sample.DiskIO = append(sample.DiskIO, DiskIOSample{Device: fields[2], ReadBytes: parseInt64(fields[5]) * 512, WriteBytes: parseInt64(fields[9]) * 512})
	}
}
func parseNetwork(sample *Sample, raw string) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Inter-") || strings.HasPrefix(line, "face") || !strings.Contains(line, ":") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		fields := strings.Fields(parts[1])
		if len(fields) < 16 {
			continue
		}
		sample.Network = append(sample.Network, NetworkSample{Interface: strings.TrimSpace(parts[0]), ReceiveBytes: parseInt64(fields[0]), TransmitBytes: parseInt64(fields[8]), ReceivePackets: parseInt64(fields[1]), ReceiveErrors: parseInt64(fields[2]), ReceiveDrops: parseInt64(fields[3]), TransmitPackets: parseInt64(fields[9]), TransmitErrors: parseInt64(fields[10]), TransmitDrops: parseInt64(fields[11])})
	}
}
func parseAddresses(sample *Sample, raw string) {
	byInterface := map[string]*NetworkSample{}
	for index := range sample.Network {
		byInterface[sample.Network[index].Interface] = &sample.Network[index]
	}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || (fields[2] != "inet" && fields[2] != "inet6") {
			continue
		}
		if network := byInterface[fields[1]]; network != nil {
			network.Addresses = append(network.Addresses, fields[3])
		}
	}
}
func parseInt64(value string) int64 { parsed, _ := strconv.ParseInt(value, 10, 64); return parsed }
func parseProcessTop(sample *Sample, raw string) {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		// Skip the ps header and anything that is not a process row.
		if len(fields) < 5 || fields[0] == "PID" || parseInt(fields[0]) <= 0 {
			continue
		}
		sample.ProcessTop = append(sample.ProcessTop, ProcessSample{PID: parseInt(fields[0]), User: fields[1], Name: fields[2], CPU: parseFloat(fields[3]), Memory: parseFloat(fields[4])})
	}
}

// cpuFromProcStat turns two /proc/stat "cpu" lines taken a moment apart into
// vmstat-style "user system idle iowait" percentages. It replaces a fixed
// one-second `vmstat 1 2` wait in every collection.
func cpuFromProcStat(section string) ([]string, bool) {
	var samples [][]float64
	for _, line := range strings.Split(section, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[0] != "cpu" {
			continue
		}
		values := make([]float64, 0, len(fields)-1)
		for _, field := range fields[1:] {
			values = append(values, parseFloat(field))
		}
		for len(values) < 8 {
			values = append(values, 0)
		}
		samples = append(samples, values)
	}
	if len(samples) < 2 {
		return nil, false
	}
	first, second := samples[0], samples[len(samples)-1]
	delta := func(index int) float64 { return second[index] - first[index] }
	// user nice system idle iowait irq softirq steal
	user, system := delta(0)+delta(1), delta(2)+delta(5)+delta(6)
	idle, iowait, steal := delta(3), delta(4), delta(7)
	total := user + system + idle + iowait + steal
	if total <= 0 {
		return nil, false
	}
	percent := func(value float64) string { return strconv.FormatFloat(value*100/total, 'f', 1, 64) }
	return []string{percent(user), percent(system), percent(idle), percent(iowait)}, true
}
