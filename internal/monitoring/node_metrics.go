package monitoring

import (
	"math"
	"strings"
)

// nodeMetricHelp declares the node_* series. They carry node_exporter's names
// and meanings, so any dashboard written for node_exporter reads them.
var nodeMetricHelp = map[string]struct {
	help string
	typ  string
}{
	"node_cpu_seconds_total":              {"Seconds the CPUs spent in each mode", "counter"},
	"node_load1":                          {"1m load average", "gauge"},
	"node_load5":                          {"5m load average", "gauge"},
	"node_load15":                         {"15m load average", "gauge"},
	"node_boot_time_seconds":              {"Node boot time, in unixtime", "gauge"},
	"node_memory_MemTotal_bytes":          {"Memory information field MemTotal_bytes", "gauge"},
	"node_memory_MemAvailable_bytes":      {"Memory information field MemAvailable_bytes", "gauge"},
	"node_memory_MemFree_bytes":           {"Memory information field MemFree_bytes", "gauge"},
	"node_memory_Cached_bytes":            {"Memory information field Cached_bytes", "gauge"},
	"node_memory_Buffers_bytes":           {"Memory information field Buffers_bytes", "gauge"},
	"node_memory_SwapTotal_bytes":         {"Memory information field SwapTotal_bytes", "gauge"},
	"node_memory_SwapFree_bytes":          {"Memory information field SwapFree_bytes", "gauge"},
	"node_procs_running":                  {"Number of processes in runnable state", "gauge"},
	"node_procs_blocked":                  {"Number of processes blocked waiting for I/O", "gauge"},
	"node_forks_total":                    {"Total number of forks", "counter"},
	"node_context_switches_total":         {"Total number of context switches", "counter"},
	"node_intr_total":                     {"Total number of interrupts serviced", "counter"},
	"node_filefd_allocated":               {"File descriptor statistics: allocated", "gauge"},
	"node_filefd_maximum":                 {"File descriptor statistics: maximum", "gauge"},
	"node_netstat_Tcp_CurrEstab":          {"TCP connections currently established", "gauge"},
	"node_netstat_Tcp_RetransSegs":        {"TCP segments retransmitted", "counter"},
	"node_netstat_Tcp_OutSegs":            {"TCP segments sent", "counter"},
	"node_sockstat_TCP_inuse":             {"TCP sockets in use", "gauge"},
	"node_sockstat_TCP_tw":                {"TCP sockets in TIME_WAIT", "gauge"},
	"node_nf_conntrack_entries":           {"Number of currently allocated flow entries", "gauge"},
	"node_nf_conntrack_entries_limit":     {"Maximum size of the connection tracking table", "gauge"},
	"node_disk_read_bytes_total":          {"Total bytes read", "counter"},
	"node_disk_written_bytes_total":       {"Total bytes written", "counter"},
	"node_disk_reads_completed_total":     {"Total reads completed", "counter"},
	"node_disk_writes_completed_total":    {"Total writes completed", "counter"},
	"node_disk_io_time_seconds_total":     {"Total seconds spent doing I/Os", "counter"},
	"node_disk_read_time_seconds_total":   {"Total seconds spent by all reads", "counter"},
	"node_disk_write_time_seconds_total":  {"Total seconds spent by all writes", "counter"},
	"node_filesystem_size_bytes":          {"Filesystem size in bytes", "gauge"},
	"node_filesystem_avail_bytes":         {"Filesystem space available to non-root users", "gauge"},
	"node_filesystem_free_bytes":          {"Filesystem free space in bytes", "gauge"},
	"node_filesystem_files":               {"Filesystem total file nodes", "gauge"},
	"node_filesystem_files_free":          {"Filesystem total free file nodes", "gauge"},
	"node_network_receive_bytes_total":    {"Network device statistic receive_bytes", "counter"},
	"node_network_transmit_bytes_total":   {"Network device statistic transmit_bytes", "counter"},
	"node_network_receive_packets_total":  {"Network device statistic receive_packets", "counter"},
	"node_network_transmit_packets_total": {"Network device statistic transmit_packets", "counter"},
	"node_network_receive_errs_total":     {"Network device statistic receive_errs", "counter"},
	"node_network_transmit_errs_total":    {"Network device statistic transmit_errs", "counter"},
	"node_network_receive_drop_total":     {"Network device statistic receive_drop", "counter"},
	"node_network_transmit_drop_total":    {"Network device statistic transmit_drop", "counter"},
}

func init() {
	for name, descriptor := range nodeMetricHelp {
		metricHelp[name] = descriptor
	}
	for _, label := range []string{"mode", "mountpoint", "fstype"} {
		allowedMetricLabels[label] = struct{}{}
	}
}

// recordNode publishes a sample's node_* series. These are detail: anything it
// cannot publish (a device name the labels refuse, the series limit) is skipped
// and never costs the host its main metrics.
func (r *MetricRegistry) recordNode(identity map[string]string, sample Sample) {
	node := sample.Node
	if node == nil {
		return
	}
	set := func(name string, value float64, extra ...string) {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return
		}
		labels := make(map[string]string, len(identity)+len(extra)/2)
		for key, item := range identity {
			labels[key] = item
		}
		for index := 0; index+1 < len(extra); index += 2 {
			labels[extra[index]] = extra[index+1]
		}
		_ = r.Set(name, value, labels)
	}
	for mode, seconds := range node.CPUSeconds {
		set("node_cpu_seconds_total", seconds, "mode", mode)
	}
	for name, value := range map[string]float64{
		"node_load1": sample.Load.One, "node_load5": sample.Load.Five, "node_load15": sample.Load.Fifteen,
		"node_memory_MemTotal_bytes": float64(sample.Memory.TotalBytes), "node_memory_MemAvailable_bytes": float64(sample.Memory.AvailableBytes),
		"node_memory_MemFree_bytes": float64(node.MemFreeBytes), "node_memory_Cached_bytes": float64(node.MemCachedBytes), "node_memory_Buffers_bytes": float64(node.MemBufferBytes),
		"node_memory_SwapTotal_bytes": float64(sample.Swap.TotalBytes), "node_memory_SwapFree_bytes": float64(sample.Swap.TotalBytes - sample.Swap.UsedBytes),
		"node_procs_running": float64(node.ProcsRunning), "node_procs_blocked": float64(node.ProcsBlocked), "node_forks_total": float64(node.Forks),
		"node_context_switches_total": float64(node.ContextSwitches), "node_intr_total": float64(node.Interrupts),
		"node_filefd_allocated": float64(node.FDAllocated), "node_filefd_maximum": float64(node.FDMaximum),
		"node_netstat_Tcp_CurrEstab": float64(node.TCPEstablished), "node_netstat_Tcp_RetransSegs": float64(node.TCPRetransmits), "node_netstat_Tcp_OutSegs": float64(node.TCPOutSegments),
		"node_sockstat_TCP_inuse": float64(node.TCPInUse), "node_sockstat_TCP_tw": float64(node.TCPTimeWait),
	} {
		set(name, value)
	}
	if !sample.BootTime.IsZero() {
		set("node_boot_time_seconds", float64(sample.BootTime.Unix()))
	}
	// Hosts without connection tracking have no table to report on.
	if node.ConntrackLimit > 0 {
		set("node_nf_conntrack_entries", float64(node.ConntrackUsed))
		set("node_nf_conntrack_entries_limit", float64(node.ConntrackLimit))
	}
	for index, disk := range node.Disks {
		if index >= nodeSeriesItems || strings.TrimSpace(disk.Device) == "" {
			continue
		}
		for name, value := range map[string]float64{
			"node_disk_read_bytes_total": float64(disk.ReadBytes), "node_disk_written_bytes_total": float64(disk.WrittenBytes),
			"node_disk_reads_completed_total": float64(disk.Reads), "node_disk_writes_completed_total": float64(disk.Writes),
			"node_disk_io_time_seconds_total": disk.IOSeconds, "node_disk_read_time_seconds_total": disk.ReadTimeSeconds, "node_disk_write_time_seconds_total": disk.WriteTimeSeconds,
		} {
			set(name, value, "device", disk.Device)
		}
	}
	for index, item := range node.Filesystems {
		if index >= nodeSeriesItems || strings.TrimSpace(item.Mount) == "" {
			continue
		}
		extra := []string{"mountpoint", item.Mount}
		if fstype := strings.TrimSpace(item.Type); fstype != "" {
			extra = append(extra, "fstype", fstype)
		}
		if device := strings.TrimSpace(item.Device); device != "" {
			extra = append(extra, "device", device)
		}
		for name, value := range map[string]float64{
			"node_filesystem_size_bytes": float64(item.SizeBytes), "node_filesystem_avail_bytes": float64(item.AvailBytes), "node_filesystem_free_bytes": float64(item.FreeBytes),
			"node_filesystem_files": float64(item.Files), "node_filesystem_files_free": float64(item.FilesFree),
		} {
			set(name, value, extra...)
		}
	}
	for index, item := range node.Network {
		if index >= nodeSeriesItems || strings.TrimSpace(item.Interface) == "" {
			continue
		}
		for name, value := range map[string]float64{
			"node_network_receive_bytes_total": float64(item.RXBytes), "node_network_transmit_bytes_total": float64(item.TXBytes),
			"node_network_receive_packets_total": float64(item.RXPackets), "node_network_transmit_packets_total": float64(item.TXPackets),
			"node_network_receive_errs_total": float64(item.RXErrors), "node_network_transmit_errs_total": float64(item.TXErrors),
			"node_network_receive_drop_total": float64(item.RXDrops), "node_network_transmit_drop_total": float64(item.TXDrops),
		} {
			set(name, value, "device", item.Interface)
		}
	}
	r.forgetGoneDevices(identity["host_id"], node)
}

// forgetGoneDevices drops the series of what the latest sample no longer lists,
// so an unmounted disk does not stay on the dashboards at its last value.
func (r *MetricRegistry) forgetGoneDevices(hostID string, node *NodeSample) {
	disks, mounts, links := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, item := range node.Disks {
		disks[item.Device] = true
	}
	for _, item := range node.Filesystems {
		mounts[item.Mount] = true
	}
	for _, item := range node.Network {
		links[item.Interface] = true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, item := range r.series {
		if item.Labels["host_id"] != hostID {
			continue
		}
		gone := false
		switch {
		case strings.HasPrefix(item.Name, "node_disk_"):
			gone = !disks[item.Labels["device"]]
		case strings.HasPrefix(item.Name, "node_filesystem_"):
			gone = !mounts[item.Labels["mountpoint"]]
		case strings.HasPrefix(item.Name, "node_network_"):
			gone = !links[item.Labels["device"]]
		}
		if gone {
			delete(r.series, key)
		}
	}
}

// nodeSeriesItems bounds how many devices of a kind one host can publish.
const nodeSeriesItems = 32
