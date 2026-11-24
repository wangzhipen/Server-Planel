//go:build windows

package agentclient

import (
	"fmt"
	"net"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"golang.org/x/sys/windows"
)

// Native Windows metrics: Win32 calls instead of a PowerShell process per
// sample (that cost about a second of CPU and could not read CPU times, the
// page file, disk I/O, interface counters or per-process CPU). Rates need the
// previous sample, which windowsCounters keeps.

var (
	modKernel32                = windows.NewLazySystemDLL("kernel32.dll")
	modIphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetSystemTimes         = modKernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx   = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64         = modKernel32.NewProc("GetTickCount64")
	procK32GetProcessMemoryInf = modKernel32.NewProc("K32GetProcessMemoryInfo")
	procGetExtendedTcpTable    = modIphlpapi.NewProc("GetExtendedTcpTable")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type processMemoryCounters struct {
	Cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

// diskPerformance is DISK_PERFORMANCE (IOCTL_DISK_PERFORMANCE).
type diskPerformance struct {
	BytesRead           int64
	BytesWritten        int64
	ReadTime            int64
	WriteTime           int64
	IdleTime            int64
	ReadCount           uint32
	WriteCount          uint32
	QueueDepth          uint32
	SplitCount          uint32
	QueryTime           int64
	StorageDeviceNumber uint32
	StorageManagerName  [8]uint16
}

const ioctlDiskPerformance = 0x70020

type windowsCounters struct {
	mu        sync.Mutex
	at        time.Time
	idle      uint64
	kernel    uint64
	user      uint64
	processes map[uint32]uint64 // pid -> kernel+user time (100 ns)
	disks     map[string][2]int64
	network   map[string][2]int64 // interface -> received, sent bytes
}

var counters = &windowsCounters{processes: map[uint32]uint64{}, disks: map[string][2]int64{}, network: map[string][2]int64{}}

func filetime(value windows.Filetime) uint64 {
	return uint64(value.HighDateTime)<<32 | uint64(value.LowDateTime)
}

// collectNative fills everything but the identity fields.
func collectNative(now time.Time, sample *monitoring.Sample) {
	counters.mu.Lock()
	defer counters.mu.Unlock()
	elapsed := now.Sub(counters.at)
	first := counters.at.IsZero()

	// CPU: GetSystemTimes kernel time includes idle time.
	var idleTime, kernelTime, userTime windows.Filetime
	if ok, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idleTime)), uintptr(unsafe.Pointer(&kernelTime)), uintptr(unsafe.Pointer(&userTime))); ok != 0 {
		idle, kernel, user := filetime(idleTime), filetime(kernelTime), filetime(userTime)
		if !first {
			dIdle, dKernel, dUser := float64(idle-counters.idle), float64(kernel-counters.kernel), float64(user-counters.user)
			if total := dKernel + dUser; total > 0 {
				sample.CPU.Idle = dIdle * 100 / total
				sample.CPU.System = (dKernel - dIdle) * 100 / total
				sample.CPU.User = dUser * 100 / total
				sample.CPU.Usage = 100 - sample.CPU.Idle
			}
		}
		counters.idle, counters.kernel, counters.user = idle, kernel, user
	}
	sample.CPU.Cores = runtime.NumCPU()

	// Memory and the page file (the commit limit minus physical memory).
	status := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if ok, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status))); ok != 0 {
		total, available := int64(status.TotalPhys), int64(status.AvailPhys)
		sample.Memory = monitoring.MemorySample{TotalBytes: total, AvailableBytes: available, UsedBytes: total - available}
		if total > 0 {
			sample.Memory.Usage = float64(total-available) * 100 / float64(total)
		}
		if status.TotalPageFile > status.TotalPhys {
			swapTotal := int64(status.TotalPageFile - status.TotalPhys)
			commitUsed := int64(status.TotalPageFile - status.AvailPageFile)
			swapUsed := commitUsed - (total - available)
			swapUsed = max(0, min(swapUsed, swapTotal))
			sample.Swap = monitoring.SwapSample{TotalBytes: swapTotal, UsedBytes: swapUsed}
		}
	}

	// Uptime.
	if ticks, _, _ := procGetTickCount64.Call(); ticks != 0 {
		uptime := time.Duration(ticks) * time.Millisecond
		sample.UptimeSeconds = uptime.Seconds()
		sample.BootTime = now.Add(-uptime).UTC().Truncate(time.Second)
	}

	// Fixed drives.
	sample.Disk = []monitoring.DiskSample{}
	if mask, err := windows.GetLogicalDrives(); err == nil {
		for letter := 0; letter < 26; letter++ {
			if mask&(1<<letter) == 0 {
				continue
			}
			root := string(rune('A'+letter)) + `:\`
			rootPtr, _ := windows.UTF16PtrFromString(root)
			if windows.GetDriveType(rootPtr) != windows.DRIVE_FIXED {
				continue
			}
			var free, total, totalFree uint64
			if windows.GetDiskFreeSpaceEx(rootPtr, &free, &total, &totalFree) != nil || total == 0 {
				continue
			}
			name := root[:2]
			used := int64(total - totalFree)
			sample.Disk = append(sample.Disk, monitoring.DiskSample{Filesystem: name, Mount: name, TotalBytes: int64(total), FreeBytes: int64(totalFree), UsedBytes: used, Usage: float64(used) * 100 / float64(total)})
		}
	}

	// Physical disk I/O counters.
	sample.DiskIO = []monitoring.DiskIOSample{}
	for index := 0; index < 16; index++ {
		device := fmt.Sprintf(`\\.\PhysicalDrive%d`, index)
		path, _ := windows.UTF16PtrFromString(device)
		handle, err := windows.CreateFile(path, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			continue
		}
		var perf diskPerformance
		var returned uint32
		err = windows.DeviceIoControl(handle, ioctlDiskPerformance, nil, 0, (*byte)(unsafe.Pointer(&perf)), uint32(unsafe.Sizeof(perf)), &returned, nil)
		windows.CloseHandle(handle)
		if err != nil {
			continue
		}
		name := fmt.Sprintf("PhysicalDrive%d", index)
		item := monitoring.DiskIOSample{Device: name, ReadBytes: perf.BytesRead, WriteBytes: perf.BytesWritten}
		if previous, ok := counters.disks[name]; ok && elapsed > 0 {
			item.ReadRateBytes = max(0, float64(perf.BytesRead-previous[0])/elapsed.Seconds())
			item.WriteRateBytes = max(0, float64(perf.BytesWritten-previous[1])/elapsed.Seconds())
		}
		counters.disks[name] = [2]int64{perf.BytesRead, perf.BytesWritten}
		sample.DiskIO = append(sample.DiskIO, item)
	}

	// Interfaces with their cumulative counters.
	sample.Network = []monitoring.NetworkSample{}
	network := map[string][2]int64{}
	if interfaces, err := net.Interfaces(); err == nil {
		for _, item := range interfaces {
			if item.Flags&net.FlagLoopback != 0 || item.Flags&net.FlagUp == 0 {
				continue
			}
			row := windows.MibIfRow2{InterfaceIndex: uint32(item.Index)}
			if windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row) != nil {
				continue
			}
			entry := monitoring.NetworkSample{Interface: item.Name, ReceiveBytes: int64(row.InOctets), TransmitBytes: int64(row.OutOctets), ReceivePackets: int64(row.InUcastPkts + row.InNUcastPkts), TransmitPackets: int64(row.OutUcastPkts + row.OutNUcastPkts), ReceiveErrors: int64(row.InErrors), TransmitErrors: int64(row.OutErrors), ReceiveDrops: int64(row.InDiscards), TransmitDrops: int64(row.OutDiscards)}
			// Per-second rates from the previous sample, as the Linux Agent does.
			if previous, ok := counters.network[item.Name]; ok && elapsed > 0 {
				entry.ReceiveRateBytes = max(0, float64(entry.ReceiveBytes-previous[0])/elapsed.Seconds())
				entry.TransmitRateBytes = max(0, float64(entry.TransmitBytes-previous[1])/elapsed.Seconds())
			}
			network[item.Name] = [2]int64{entry.ReceiveBytes, entry.TransmitBytes}
			if addresses, err := item.Addrs(); err == nil {
				for _, address := range addresses {
					if ip, _, err := net.ParseCIDR(address.String()); err == nil {
						entry.Addresses = append(entry.Addresses, ip.String())
					}
				}
			}
			sample.Network = append(sample.Network, entry)
		}
	}

	// Processes: count, per-process CPU from time deltas, top 10.
	sample.ProcessTop = []monitoring.ProcessSample{}
	type proc struct {
		pid    uint32
		name   string
		cpu    float64
		memory int64
	}
	var all []proc
	seen := map[uint32]uint64{}
	if snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0); err == nil {
		entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
		for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
			item := proc{pid: entry.ProcessID, name: strings.TrimSuffix(windows.UTF16ToString(entry.ExeFile[:]), ".exe")}
			if handle, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID); openErr == nil {
				var created, exited, kernel, user windows.Filetime
				if windows.GetProcessTimes(handle, &created, &exited, &kernel, &user) == nil {
					busy := filetime(kernel) + filetime(user)
					seen[entry.ProcessID] = busy
					if previous, ok := counters.processes[entry.ProcessID]; ok && elapsed > 0 && busy >= previous {
						// Percent of one core, as Linux reports it.
						item.cpu = float64(busy-previous) / (elapsed.Seconds() * 1e7) * 100
					}
				}
				memory := processMemoryCounters{Cb: uint32(unsafe.Sizeof(processMemoryCounters{}))}
				if ok, _, _ := procK32GetProcessMemoryInf.Call(uintptr(handle), uintptr(unsafe.Pointer(&memory)), uintptr(memory.Cb)); ok != 0 {
					item.memory = int64(memory.WorkingSetSize)
				}
				windows.CloseHandle(handle)
			}
			all = append(all, item)
		}
		windows.CloseHandle(snapshot)
	}
	counters.processes = seen
	sample.ProcessCount = len(all)
	sort.Slice(all, func(i, j int) bool {
		if all[i].cpu != all[j].cpu {
			return all[i].cpu > all[j].cpu
		}
		return all[i].memory > all[j].memory
	})
	for _, item := range all {
		if len(sample.ProcessTop) == 10 {
			break
		}
		if item.pid == 0 {
			continue // System Idle Process
		}
		sample.ProcessTop = append(sample.ProcessTop, monitoring.ProcessSample{PID: int(item.pid), Name: item.name, User: processUser(item.pid), CPU: item.cpu, Memory: memoryPercent(item.memory, sample.Memory.TotalBytes)})
	}
	sample.TCPConnections = tcpConnections(windows.AF_INET) + tcpConnections(windows.AF_INET6)
	counters.network = network
	counters.at = now
}

func processUser(pid uint32) string {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(handle)
	var token windows.Token
	if windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token) != nil {
		return ""
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return ""
	}
	account, domain, _, err := user.User.Sid.LookupAccount("")
	if err != nil {
		return user.User.Sid.String()
	}
	if domain != "" && !strings.EqualFold(domain, "NT AUTHORITY") {
		return domain + `\` + account
	}
	return account
}

// tcpConnections counts TCP connections (all states) for one family; the
// table starts with its entry count.
func tcpConnections(family uint32) int {
	const tcpTableOwnerPidAll = 5
	var size uint32
	procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, uintptr(family), tcpTableOwnerPidAll, 0)
	if size < 4 {
		return 0
	}
	buffer := make([]byte, size+1024)
	size = uint32(len(buffer))
	if ret, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), tcpTableOwnerPidAll, 0); ret != 0 {
		return 0
	}
	return int(*(*uint32)(unsafe.Pointer(&buffer[0])))
}
