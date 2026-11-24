//go:build windows

package agentclient

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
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
	items = append(items, windowsDiskInventory()...)
	items = append(items, windowsNetworkInventory()...)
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
