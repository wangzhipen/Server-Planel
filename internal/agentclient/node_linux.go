package agentclient

import (
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// userHz is the kernel's fixed unit for /proc/stat CPU times.
const userHz = 100

// nodeItemLimit bounds what one sample reports per kind of device.
const nodeItemLimit = 32

// nodeCounters reads the kernel counters behind the detailed dashboards. Every
// source is optional: a file a kernel or container doesn't have leaves zeros.
func nodeCounters(mem map[string]string, disks []monitoring.DiskSample) *monitoring.NodeSample {
	node := &monitoring.NodeSample{
		MemFreeBytes:   kilobytes(mem["MemFree"]),
		MemCachedBytes: kilobytes(mem["Cached"]) + kilobytes(mem["SReclaimable"]),
		MemBufferBytes: kilobytes(mem["Buffers"]),
	}
	parseProcStat(readFile("/proc/stat"), node)
	if fields := strings.Fields(readFile("/proc/sys/fs/file-nr")); len(fields) == 3 {
		node.FDAllocated, node.FDMaximum = parseInt64(fields[0]), parseInt64(fields[2])
	}
	parseSNMP(readFile("/proc/net/snmp"), node)
	parseSockstat(readFile("/proc/net/sockstat"), node)
	node.ConntrackUsed = parseInt64(strings.TrimSpace(readFile("/proc/sys/net/netfilter/nf_conntrack_count")))
	node.ConntrackLimit = parseInt64(strings.TrimSpace(readFile("/proc/sys/net/netfilter/nf_conntrack_max")))
	node.Disks = parseDiskstats(readFile("/proc/diskstats"), wholeDisk)
	node.Network = parseNetDev(readFile("/proc/net/dev"))
	node.Filesystems = nodeFilesystems(disks, readFile("/proc/mounts"))
	return node
}

func parseProcStat(raw string, node *monitoring.NodeSample) {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "cpu":
			if len(fields) < 9 {
				continue
			}
			node.CPUSeconds = map[string]float64{}
			for index, mode := range []string{"user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal"} {
				ticks, _ := strconv.ParseFloat(fields[index+1], 64)
				node.CPUSeconds[mode] = ticks / userHz
			}
		case "ctxt":
			node.ContextSwitches = parseInt64(fields[1])
		case "intr":
			node.Interrupts = parseInt64(fields[1])
		case "processes":
			node.Forks = parseInt64(fields[1])
		case "procs_running":
			node.ProcsRunning = parseInt64(fields[1])
		case "procs_blocked":
			node.ProcsBlocked = parseInt64(fields[1])
		}
	}
}

// parseSNMP reads the "Tcp:" header and value lines of /proc/net/snmp.
func parseSNMP(raw string, node *monitoring.NodeSample) {
	var header []string
	for _, line := range strings.Split(raw, "\n") {
		if !strings.HasPrefix(line, "Tcp:") {
			continue
		}
		fields := strings.Fields(line)
		if header == nil {
			header = fields
			continue
		}
		for index, name := range header {
			if index >= len(fields) {
				break
			}
			switch name {
			case "CurrEstab":
				node.TCPEstablished = parseInt64(fields[index])
			case "RetransSegs":
				node.TCPRetransmits = parseInt64(fields[index])
			case "OutSegs":
				node.TCPOutSegments = parseInt64(fields[index])
			}
		}
		return
	}
}

// parseSockstat reads "TCP: inuse 5 orphan 0 tw 2 alloc 7 mem 1".
func parseSockstat(raw string, node *monitoring.NodeSample) {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "TCP:" {
			continue
		}
		for index := 1; index+1 < len(fields); index += 2 {
			switch fields[index] {
			case "inuse":
				node.TCPInUse = parseInt64(fields[index+1])
			case "tw":
				node.TCPTimeWait = parseInt64(fields[index+1])
			}
		}
		return
	}
}

// wholeDisk keeps real block devices: partitions have no /sys/block entry, and
// counting them too would double every figure.
func wholeDisk(name string) bool {
	if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "sr") {
		return false
	}
	_, err := os.Stat("/sys/block/" + name)
	return err == nil
}

func parseDiskstats(raw string, keep func(string) bool) []monitoring.NodeDisk {
	out := []monitoring.NodeDisk{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 13 || !keep(f[2]) || len(out) >= nodeItemLimit {
			continue
		}
		millis := func(index int) float64 { return float64(parseInt64(f[index])) / 1000 }
		out = append(out, monitoring.NodeDisk{
			Device: f[2], Reads: parseInt64(f[3]), ReadBytes: parseInt64(f[5]) * 512, ReadTimeSeconds: millis(6),
			Writes: parseInt64(f[7]), WrittenBytes: parseInt64(f[9]) * 512, WriteTimeSeconds: millis(10), IOSeconds: millis(12),
		})
	}
	return out
}

func parseNetDev(raw string) []monitoring.NodeNetwork {
	out := []monitoring.NodeNetwork{}
	for _, line := range strings.Split(raw, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 || len(out) >= nodeItemLimit {
			continue
		}
		f := strings.Fields(parts[1])
		name := strings.TrimSpace(parts[0])
		if len(f) < 16 || monitoring.VirtualInterface(name) {
			continue
		}
		out = append(out, monitoring.NodeNetwork{
			Interface: name, RXBytes: parseInt64(f[0]), RXPackets: parseInt64(f[1]), RXErrors: parseInt64(f[2]), RXDrops: parseInt64(f[3]),
			TXBytes: parseInt64(f[8]), TXPackets: parseInt64(f[9]), TXErrors: parseInt64(f[10]), TXDrops: parseInt64(f[11]),
		})
	}
	return out
}

func nodeFilesystems(disks []monitoring.DiskSample, mounts string) []monitoring.NodeFilesystem {
	types := map[string]string{}
	for _, line := range strings.Split(mounts, "\n") {
		if f := strings.Fields(line); len(f) >= 3 {
			types[f[1]] = f[2]
		}
	}
	out := []monitoring.NodeFilesystem{}
	for _, disk := range monitoring.HostDisks(disks) {
		if len(out) >= nodeItemLimit {
			break
		}
		item := monitoring.NodeFilesystem{Mount: disk.Mount, Device: disk.Filesystem, Type: types[disk.Mount], SizeBytes: disk.TotalBytes, AvailBytes: disk.FreeBytes, FreeBytes: disk.FreeBytes}
		var stat syscall.Statfs_t
		if syscall.Statfs(disk.Mount, &stat) == nil {
			item.Files, item.FilesFree = int64(stat.Files), int64(stat.Ffree)
			item.FreeBytes = int64(stat.Bfree) * int64(stat.Bsize)
		}
		out = append(out, item)
	}
	return out
}
