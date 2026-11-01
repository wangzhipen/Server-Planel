package agentclient

import (
	"os"
	"strings"
	"syscall"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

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

// wholeDisk keeps real block devices: partitions have no /sys/block entry, and
// counting them too would double every figure.
func wholeDisk(name string) bool {
	if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "sr") {
		return false
	}
	_, err := os.Stat("/sys/block/" + name)
	return err == nil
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
