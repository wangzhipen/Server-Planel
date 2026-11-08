package security

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Resource monitor: a one-second sample of CPU (overall and per core),
// memory, disk IO, network, the busiest processes, connections and file
// systems. Read-only; each call takes a fresh sample.

const resourcesScript = `snap() {
  echo "@CPU"; grep '^cpu' /proc/stat
  echo "@DISK"; cat /proc/diskstats
  echo "@NET"; tail -n +3 /proc/net/dev
}
procs() { for f in /proc/[0-9]*/stat; do cat "$f" 2>/dev/null; done | sed 's/^\([0-9]*\) (.*) /\1 /' | awk '{print $1, $13+$14}'; }
A=$(snap); P1=$(procs); sleep 1; B=$(snap); P2=$(procs)
echo "@S1"; printf '%s\n' "$A"; echo "@S2"; printf '%s\n' "$B"
echo "@TOP"
printf '%s\n@\n%s\n' "$P1" "$P2" | awk '$0=="@"{s=1; next} !s{a[$1]=$2; next} ($1 in a){d=$2-a[$1]; if(d>0) print d, $1}' | sort -rn | head -n 15 | while read -r d p; do
  [ -r /proc/$p/status ] || continue
  printf 'P\t%s\t%s\t%s\t%s\t%s\t%s\n' "$p" "$d" "$(awk '/^VmRSS/{print $2}' /proc/$p/status)" "$(stat -c %U /proc/$p 2>/dev/null)" "$(cat /proc/$p/comm 2>/dev/null)" "$(tr '\0' ' ' < /proc/$p/cmdline 2>/dev/null | cut -c1-160)"
done
ps -e -o pid= -o user:32= -o rss= -o comm= --sort=-rss 2>/dev/null | head -n 10 | awk '{printf "R\t%s\t%s\t%s\t%s\n", $1, $2, $3, $4}'
printf 'HZ\t%s\n' "$(getconf CLK_TCK 2>/dev/null || echo 100)"
printf 'NPROC\t%s\n' "$(ls -d /proc/[0-9]* 2>/dev/null | wc -l)"
printf 'LOAD\t%s\n' "$(cat /proc/loadavg)"
printf 'UP\t%s\n' "$(cut -d' ' -f1 /proc/uptime)"
grep -E '^(MemTotal|MemAvailable|Buffers|Cached|SwapTotal|SwapFree):' /proc/meminfo | awk '{print "M\t"$1"\t"$2}'
ss -tan 2>/dev/null | awk 'NR>1{s[$1]++} END{for(k in s) print "CS\t"k"\t"s[k]}'
ss -tn state established 2>/dev/null | awk 'NR>1{ip=$4; sub(/:[0-9]+$/,"",ip); gsub(/^\[|\]$/,"",ip); sub(/^::ffff:/,"",ip); c[ip]++} END{for(k in c) print "CI\t"k"\t"c[k]}' | sort -t "$(printf '\t')" -k3 -nr | head -n 10
df -PTk -x tmpfs -x devtmpfs -x overlay -x squashfs 2>/dev/null | awk 'NR>1{print "FS\t"$7"\t"$2"\t"$3"\t"$4}'
df -Pi -x tmpfs -x devtmpfs -x overlay -x squashfs 2>/dev/null | awk 'NR>1 && $2>0{print "FI\t"$6"\t"$2"\t"$3}'
echo __END__
`

type CoreUsage struct {
	Name    string  `json:"name"`
	Percent float64 `json:"percent"`
}

type DiskIO struct {
	Device      string  `json:"device"`
	ReadKBps    float64 `json:"readKBps"`
	WriteKBps   float64 `json:"writeKBps"`
	ReadIOPS    float64 `json:"readIops"`
	WriteIOPS   float64 `json:"writeIops"`
	UtilPercent float64 `json:"utilPercent"`
}

type NetIO struct {
	Interface string  `json:"interface"`
	RxKBps    float64 `json:"rxKBps"`
	TxKBps    float64 `json:"txKBps"`
	RxTotalMB float64 `json:"rxTotalMB"`
	TxTotalMB float64 `json:"txTotalMB"`
}

type ProcessUsage struct {
	PID     string  `json:"pid"`
	User    string  `json:"user"`
	Name    string  `json:"name"`
	Command string  `json:"command,omitempty"`
	CPU     float64 `json:"cpu"` // percent of one core
	RSSKB   int64   `json:"rssKb"`
}

type FileSystem struct {
	Mount       string  `json:"mount"`
	Type        string  `json:"type"`
	SizeKB      int64   `json:"sizeKb"`
	UsedKB      int64   `json:"usedKb"`
	UsedPercent float64 `json:"usedPercent"`
	InodePct    float64 `json:"inodePercent"`
}

type Resources struct {
	SampledAt   string           `json:"sampledAt"`
	CPU         float64          `json:"cpu"`
	IOWait      float64          `json:"iowait"`
	Cores       []CoreUsage      `json:"cores"`
	Load        []float64        `json:"load"`
	Uptime      int64            `json:"uptimeSeconds"`
	Processes   int              `json:"processes"`
	MemTotalKB  int64            `json:"memTotalKb"`
	MemAvailKB  int64            `json:"memAvailableKb"`
	CacheKB     int64            `json:"cacheKb"`
	SwapTotalKB int64            `json:"swapTotalKb"`
	SwapUsedKB  int64            `json:"swapUsedKb"`
	Disks       []DiskIO         `json:"disks"`
	Networks    []NetIO          `json:"networks"`
	TopCPU      []ProcessUsage   `json:"topCpu"`
	TopMemory   []ProcessUsage   `json:"topMemory"`
	TCPStates   map[string]int   `json:"tcpStates"`
	TopPeers    []map[string]any `json:"topPeers"`
	FileSystems []FileSystem     `json:"fileSystems"`
	Hints       []string         `json:"hints"`
}

type cpuTimes struct{ total, idle, iowait float64 }

func parseCPUBlock(lines []string) map[string]cpuTimes {
	out := map[string]cpuTimes{}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 6 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		var total float64
		values := []float64{}
		for _, field := range fields[1:] {
			value, _ := strconv.ParseFloat(field, 64)
			values = append(values, value)
		}
		// guest and guest_nice are already counted in user and nice.
		for index, value := range values {
			if index < 8 {
				total += value
			}
		}
		out[fields[0]] = cpuTimes{total: total, idle: values[3] + values[4], iowait: values[4]}
	}
	return out
}

type diskCounters struct{ reads, readSectors, writes, writeSectors, ioMillis float64 }

func realDisk(name string) bool {
	switch {
	case strings.HasPrefix(name, "loop"), strings.HasPrefix(name, "ram"), strings.HasPrefix(name, "sr"), strings.HasPrefix(name, "fd"):
		return false
	case strings.HasPrefix(name, "nvme"):
		return !strings.Contains(name[4:], "p")
	case strings.HasPrefix(name, "dm-"):
		return true
	}
	// sda, vda, xvda: whole disks only.
	last := name[len(name)-1]
	return last < '0' || last > '9'
}

func parseDiskBlock(lines []string) map[string]diskCounters {
	out := map[string]diskCounters{}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 14 || !realDisk(fields[2]) {
			continue
		}
		number := func(index int) float64 { value, _ := strconv.ParseFloat(fields[index], 64); return value }
		out[fields[2]] = diskCounters{reads: number(3), readSectors: number(5), writes: number(7), writeSectors: number(9), ioMillis: number(12)}
	}
	return out
}

func parseNetBlock(lines []string) map[string][2]float64 {
	out := map[string][2]float64{}
	for _, line := range lines {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		fields := strings.Fields(rest)
		if len(fields) < 9 || name == "lo" || strings.HasPrefix(name, "veth") {
			continue
		}
		rx, _ := strconv.ParseFloat(fields[0], 64)
		tx, _ := strconv.ParseFloat(fields[8], 64)
		out[name] = [2]float64{rx, tx}
	}
	return out
}

func splitSnapshot(lines []string) map[string][]string {
	blocks := map[string][]string{}
	current := ""
	for _, line := range lines {
		if strings.HasPrefix(line, "@") {
			current = line
			continue
		}
		blocks[current] = append(blocks[current], line)
	}
	return blocks
}

func round1(value float64) float64 { return float64(int64(value*10+0.5)) / 10 }

func parseResources(output string, now time.Time) (Resources, bool) {
	result := Resources{SampledAt: now.Format(time.RFC3339), Cores: []CoreUsage{}, Disks: []DiskIO{}, Networks: []NetIO{}, TopCPU: []ProcessUsage{}, TopMemory: []ProcessUsage{}, TCPStates: map[string]int{}, TopPeers: []map[string]any{}, FileSystems: []FileSystem{}, Hints: []string{}}
	if !strings.Contains(output, "__END__") {
		return result, false
	}
	lines := strings.Split(strings.ReplaceAll(output, "\r", ""), "\n")
	var first, second, rest []string
	section := ""
	for _, line := range lines {
		switch line {
		case "@S1", "@S2", "@TOP":
			section = line
			continue
		}
		switch section {
		case "@S1":
			first = append(first, line)
		case "@S2":
			second = append(second, line)
		default:
			rest = append(rest, line)
		}
	}
	a, b := splitSnapshot(first), splitSnapshot(second)
	cpuA, cpuB := parseCPUBlock(a["@CPU"]), parseCPUBlock(b["@CPU"])
	usage := func(name string) (float64, float64) {
		x, y := cpuA[name], cpuB[name]
		total := y.total - x.total
		if total <= 0 {
			return 0, 0
		}
		return round1(100 * (1 - (y.idle-x.idle)/total)), round1(100 * (y.iowait - x.iowait) / total)
	}
	result.CPU, result.IOWait = usage("cpu")
	for index := 0; ; index++ {
		name := "cpu" + strconv.Itoa(index)
		if _, ok := cpuB[name]; !ok {
			break
		}
		percent, _ := usage(name)
		result.Cores = append(result.Cores, CoreUsage{Name: name, Percent: percent})
	}
	diskA, diskB := parseDiskBlock(a["@DISK"]), parseDiskBlock(b["@DISK"])
	for name, y := range diskB {
		x, ok := diskA[name]
		if !ok {
			continue
		}
		result.Disks = append(result.Disks, DiskIO{Device: name, ReadKBps: round1((y.readSectors - x.readSectors) / 2), WriteKBps: round1((y.writeSectors - x.writeSectors) / 2),
			ReadIOPS: y.reads - x.reads, WriteIOPS: y.writes - x.writes, UtilPercent: round1(min(100, (y.ioMillis-x.ioMillis)/10))})
	}
	sort.Slice(result.Disks, func(i, j int) bool { return result.Disks[i].Device < result.Disks[j].Device })
	netA, netB := parseNetBlock(a["@NET"]), parseNetBlock(b["@NET"])
	for name, y := range netB {
		x, ok := netA[name]
		if !ok {
			continue
		}
		result.Networks = append(result.Networks, NetIO{Interface: name, RxKBps: round1((y[0] - x[0]) / 1024), TxKBps: round1((y[1] - x[1]) / 1024), RxTotalMB: round1(y[0] / 1048576), TxTotalMB: round1(y[1] / 1048576)})
	}
	sort.Slice(result.Networks, func(i, j int) bool {
		return result.Networks[i].RxTotalMB+result.Networks[i].TxTotalMB > result.Networks[j].RxTotalMB+result.Networks[j].TxTotalMB
	})
	hz := 100.0
	memory := map[string]int64{}
	for _, line := range rest {
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "HZ":
			if value, err := strconv.ParseFloat(fields[1], 64); err == nil && value > 0 {
				hz = value
			}
		}
	}
	for _, line := range rest {
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		atoi := func(value string) int64 {
			number, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			return number
		}
		switch fields[0] {
		case "P":
			if len(fields) >= 7 {
				ticks, _ := strconv.ParseFloat(fields[2], 64)
				result.TopCPU = append(result.TopCPU, ProcessUsage{PID: fields[1], CPU: round1(100 * ticks / hz), RSSKB: atoi(fields[3]), User: fields[4], Name: fields[5], Command: strings.TrimSpace(fields[6])})
			}
		case "R":
			if len(fields) >= 5 {
				result.TopMemory = append(result.TopMemory, ProcessUsage{PID: fields[1], User: fields[2], RSSKB: atoi(fields[3]), Name: fields[4]})
			}
		case "NPROC":
			result.Processes = int(atoi(fields[1]))
		case "LOAD":
			for _, field := range strings.Fields(fields[1])[:min(3, len(strings.Fields(fields[1])))] {
				value, _ := strconv.ParseFloat(field, 64)
				result.Load = append(result.Load, value)
			}
		case "UP":
			value, _ := strconv.ParseFloat(fields[1], 64)
			result.Uptime = int64(value)
		case "M":
			if len(fields) >= 3 {
				memory[strings.TrimSuffix(fields[1], ":")] = atoi(fields[2])
			}
		case "CS":
			if len(fields) >= 3 {
				result.TCPStates[fields[1]] = int(atoi(fields[2]))
			}
		case "CI":
			if len(fields) >= 3 {
				result.TopPeers = append(result.TopPeers, map[string]any{"ip": fields[1], "connections": atoi(fields[2])})
			}
		case "FS":
			if len(fields) >= 5 {
				size, used := atoi(fields[3]), atoi(fields[4])
				fs := FileSystem{Mount: fields[1], Type: fields[2], SizeKB: size, UsedKB: used}
				if size > 0 {
					fs.UsedPercent = round1(100 * float64(used) / float64(size))
				}
				result.FileSystems = append(result.FileSystems, fs)
			}
		case "FI":
			if len(fields) >= 4 {
				total, used := atoi(fields[2]), atoi(fields[3])
				for index := range result.FileSystems {
					if result.FileSystems[index].Mount == fields[1] && total > 0 {
						result.FileSystems[index].InodePct = round1(100 * float64(used) / float64(total))
					}
				}
			}
		}
	}
	result.MemTotalKB, result.MemAvailKB = memory["MemTotal"], memory["MemAvailable"]
	result.CacheKB = memory["Buffers"] + memory["Cached"]
	result.SwapTotalKB, result.SwapUsedKB = memory["SwapTotal"], memory["SwapTotal"]-memory["SwapFree"]
	result.Hints = resourceHints(result)
	return result, true
}

// resourceHints points at what deserves attention right now.
func resourceHints(r Resources) []string {
	hints := []string{}
	if r.CPU >= 90 {
		hints = append(hints, fmt.Sprintf("CPU 使用率 %.0f%%，最忙的进程见下表。", r.CPU))
	}
	if r.IOWait >= 20 {
		hints = append(hints, fmt.Sprintf("IO 等待 %.0f%%，磁盘可能是瓶颈。", r.IOWait))
	}
	if r.MemTotalKB > 0 && float64(r.MemAvailKB)/float64(r.MemTotalKB) < 0.1 {
		hints = append(hints, "可用内存不足 10%，有被系统强制结束进程（OOM）的风险。")
	}
	if r.SwapTotalKB > 0 && float64(r.SwapUsedKB)/float64(r.SwapTotalKB) > 0.5 {
		hints = append(hints, "交换分区使用超过一半，内存长期不足会明显拖慢服务。")
	}
	if len(r.Cores) > 0 && len(r.Load) > 0 && r.Load[0] > float64(len(r.Cores))*2 {
		hints = append(hints, fmt.Sprintf("1 分钟负载 %.1f，超过 CPU 核数（%d）的两倍。", r.Load[0], len(r.Cores)))
	}
	for _, fs := range r.FileSystems {
		if fs.UsedPercent >= 90 {
			hints = append(hints, fmt.Sprintf("%s 已用 %.0f%%。", fs.Mount, fs.UsedPercent))
		}
		if fs.InodePct >= 90 {
			hints = append(hints, fmt.Sprintf("%s 的 inode 已用 %.0f%%，小文件过多时即使有空间也无法写入。", fs.Mount, fs.InodePct))
		}
	}
	for _, disk := range r.Disks {
		if disk.UtilPercent >= 90 {
			hints = append(hints, fmt.Sprintf("磁盘 %s 繁忙度 %.0f%%。", disk.Device, disk.UtilPercent))
		}
	}
	if r.TCPStates["TIME-WAIT"] > 20000 {
		hints = append(hints, fmt.Sprintf("TIME-WAIT 连接 %d 个，短连接过多。", r.TCPStates["TIME-WAIT"]))
	}
	if r.TCPStates["SYN-RECV"] > 200 {
		hints = append(hints, fmt.Sprintf("SYN-RECV 连接 %d 个，可能正遭受 SYN 洪水攻击。", r.TCPStates["SYN-RECV"]))
	}
	for _, peer := range r.TopPeers {
		if count, _ := peer["connections"].(int64); count >= 200 {
			hints = append(hints, fmt.Sprintf("%v 占用 %d 个连接，若非业务来源可在安全中心封禁。", peer["ip"], count))
		}
	}
	return hints
}

// Resources takes a fresh one-second sample of the host.
func (s *Service) Resources(ctx context.Context, hostID string) (Resources, error) {
	var output string
	err := retryHostRead(ctx, func() error {
		var readErr error
		output, readErr = s.runScript(ctx, hostID, "resources", resourcesScript, 15*time.Second)
		return readErr
	})
	if err != nil {
		return Resources{}, err
	}
	result, ok := parseResources(output, s.now())
	if !ok {
		if rootRefused(output) {
			return Resources{}, ErrNoRoot
		}
		return Resources{}, fmt.Errorf("%w: the host returned no complete resource sample", ErrCheckFailed)
	}
	return result, nil
}
