//go:build windows

package agentclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// windowsKernelVersion is the NT version with build and update revision
// ("10.0.19045.5131"), what Linux calls the kernel release.
func windowsKernelVersion() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return "windows"
	}
	defer key.Close()
	major, _, majorErr := key.GetIntegerValue("CurrentMajorVersionNumber")
	minor, _, _ := key.GetIntegerValue("CurrentMinorVersionNumber")
	build, _, _ := key.GetStringValue("CurrentBuildNumber")
	revision, _, revisionErr := key.GetIntegerValue("UBR")
	return kernelVersionString(majorErr == nil, major, minor, build, revisionErr == nil, revision)
}

func kernelVersionString(hasMajor bool, major, minor uint64, build string, hasRevision bool, revision uint64) string {
	build = strings.TrimSpace(build)
	if !hasMajor || build == "" {
		// Before Windows 10 the registry keeps "CurrentVersion" only; the
		// build alone still tells the release apart.
		if build != "" {
			return build
		}
		return "windows"
	}
	value := fmt.Sprintf("%d.%d.%s", major, minor, build)
	if hasRevision {
		value += "." + strconv.FormatUint(revision, 10)
	}
	return value
}

// windowsCPUModel is the processor name shown in Task Manager.
func windowsCPUModel() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	name, _, _ := key.GetStringValue("ProcessorNameString")
	return strings.Join(strings.Fields(name), " ")
}

// windowsHardwareInventory reports CPU, memory, fixed drives and network
// interfaces in the same shape as the Linux Agent so the overview reads one
// format.
func windowsHardwareInventory() []protocol.InventoryItem {
	items := []protocol.InventoryItem{}
	if model := windowsCPUModel(); model != "" {
		items = append(items, protocol.InventoryItem{Category: "cpu", Key: "model", Value: model})
	}
	status := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if ok, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status))); ok != 0 && status.TotalPhys > 0 {
		total, available := int64(status.TotalPhys), int64(status.AvailPhys)
		items = append(items,
			protocol.InventoryItem{Category: "memory", Key: "total_bytes", Value: strconv.FormatInt(total, 10)},
			protocol.InventoryItem{Category: "memory", Key: "available_bytes", Value: strconv.FormatInt(available, 10)},
			protocol.InventoryItem{Category: "memory", Key: "used_bytes", Value: strconv.FormatInt(max(total-available, 0), 10)},
		)
	}
	items = append(items, windowsSwapInventory()...)
	items = append(items, windowsDiskInventory()...)
	items = append(items, windowsNetworkInventory()...)
	items = append(items, windowsRouteDNSInventory()...)
	items = append(items, windowsProcessInventory()...)
	items = append(items, windowsRuntimeInventory()...)
	return items
}

func windowsDiskInventory() []protocol.InventoryItem {
	items := []protocol.InventoryItem{}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return items
	}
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
		filesystem := make([]uint16, windows.MAX_PATH+1)
		label := make([]uint16, windows.MAX_PATH+1)
		fsName := ""
		if windows.GetVolumeInformation(rootPtr, &label[0], uint32(len(label)), nil, nil, nil, &filesystem[0], uint32(len(filesystem))) == nil {
			fsName = windows.UTF16ToString(filesystem)
		}
		mount := root[:2]
		value, _ := json.Marshal(map[string]any{"device": mount, "filesystem": fsName, "label": windows.UTF16ToString(label), "mount": mount, "totalBytes": total, "freeBytes": totalFree, "usedBytes": total - totalFree})
		items = append(items, protocol.InventoryItem{Category: "disk", Key: mount, Value: string(value)})
	}
	return items
}

func windowsNetworkInventory() []protocol.InventoryItem {
	items := []protocol.InventoryItem{}
	interfaces, err := net.Interfaces()
	if err != nil {
		return items
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		values := make([]string, 0, len(addresses))
		for _, address := range addresses {
			values = append(values, address.String())
		}
		value, _ := json.Marshal(map[string]any{"name": iface.Name, "mac": iface.HardwareAddr.String(), "flags": iface.Flags.String(), "addresses": values})
		items = append(items, protocol.InventoryItem{Category: "network", Key: "interface:" + iface.Name, Value: string(value)})
	}
	return items
}

// windowsSwapInventory reports the page file beyond physical memory as swap,
// the same keys as /proc/meminfo's SwapTotal and SwapFree on Linux.
func windowsSwapInventory() []protocol.InventoryItem {
	status := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if ok, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status))); ok == 0 {
		return nil
	}
	total, free := pageFileSwap(status)
	return []protocol.InventoryItem{
		{Category: "memory", Key: "swap_total_bytes", Value: strconv.FormatInt(total, 10)},
		{Category: "memory", Key: "swap_free_bytes", Value: strconv.FormatInt(free, 10)},
	}
}

// pageFileSwap is the same reading as the monitoring sample: the commit
// limit minus physical memory, used = commit charge beyond used RAM.
func pageFileSwap(status memoryStatusEx) (total, free int64) {
	if status.TotalPageFile <= status.TotalPhys {
		return 0, 0
	}
	total = int64(status.TotalPageFile - status.TotalPhys)
	ramUsed := int64(status.TotalPhys - status.AvailPhys)
	used := int64(status.TotalPageFile-status.AvailPageFile) - ramUsed
	used = max(0, min(used, total))
	return total, total - used
}

// windowsRouteDNSInventory reports default gateways and DNS servers per
// adapter in the Linux shapes: "route:<iface>:<dest>" = "<iface> via <gw>"
// and "dns:<n>" = server.
func windowsRouteDNSInventory() []protocol.InventoryItem {
	size := uint32(15 * 1024)
	var buffer []byte
	var first *windows.IpAdapterAddresses
	for attempt := 0; attempt < 3; attempt++ {
		buffer = make([]byte, size)
		first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_GATEWAYS|windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST, 0, first, &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil
		}
		first = nil
	}
	if first == nil {
		return nil
	}
	items := []protocol.InventoryItem{}
	seenDNS := map[string]bool{}
	dnsIndex := 0
	for adapter := first; adapter != nil; adapter = adapter.Next {
		if adapter.OperStatus != windows.IfOperStatusUp || adapter.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
			continue
		}
		name := windows.UTF16PtrToString(adapter.FriendlyName)
		for gateway := adapter.FirstGatewayAddress; gateway != nil; gateway = gateway.Next {
			ip := gateway.Address.IP()
			if ip == nil {
				continue
			}
			destination := "0.0.0.0"
			if ip.To4() == nil {
				destination = "::"
			}
			items = append(items, protocol.InventoryItem{Category: "network", Key: "route:" + name + ":" + destination, Value: name + " via " + ip.String()})
		}
		for server := adapter.FirstDnsServerAddress; server != nil; server = server.Next {
			ip := server.Address.IP()
			if ip == nil || seenDNS[ip.String()] {
				continue
			}
			// fec0:0:0:ffff::1-3 are IPv6 site-local placeholders Windows lists when no DNS is set.
			if strings.HasPrefix(ip.String(), "fec0:0:0:ffff::") {
				continue
			}
			seenDNS[ip.String()] = true
			items = append(items, protocol.InventoryItem{Category: "network", Key: "dns:" + strconv.Itoa(dnsIndex), Value: ip.String()})
			dnsIndex++
		}
	}
	return items
}

// windowsProcessInventory is the Linux shape: "count", then at most 100
// "pid:<n>" entries of {pid, name, state}. Windows has no run state per
// process, so state is left empty.
func windowsProcessInventory() []protocol.InventoryItem {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	items := []protocol.InventoryItem{}
	count := 0
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		count++
		if len(items) >= 100 {
			continue
		}
		pid := strconv.FormatUint(uint64(entry.ProcessID), 10)
		value, _ := json.Marshal(map[string]string{"pid": pid, "name": windows.UTF16ToString(entry.ExeFile[:]), "state": ""})
		items = append(items, protocol.InventoryItem{Category: "process", Key: "pid:" + pid, Value: string(value)})
	}
	return append([]protocol.InventoryItem{{Category: "process", Key: "count", Value: strconv.Itoa(count)}}, items...)
}

// windowsRuntimeInventory matches the Linux "docker/status" item: the
// engine pipe counts as the socket.
func windowsRuntimeInventory() []protocol.InventoryItem {
	docker := "unavailable"
	if _, err := os.Stat(`\.\pipe\docker_engine`); err == nil {
		docker = "socket-present"
	} else if locateDocker() != "" {
		docker = "installed"
	}
	return []protocol.InventoryItem{{Category: "docker", Key: "status", Value: docker}}
}

// windowsSoftwareVersion is the first stdout line of "<program> --version",
// as on Linux, bounded by a timeout and without a console window.
func windowsSoftwareVersion(executable string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "--version")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := command.Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(strings.ToUpper(line), "WARNING") {
			if len(line) > 128 {
				return line[:128]
			}
			return line
		}
	}
	return ""
}
