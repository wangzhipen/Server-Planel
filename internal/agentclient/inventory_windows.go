//go:build windows

package agentclient

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"
)

// CollectInventory reports the system, the programs registered for
// uninstall (what "Apps & features" lists) and the state of common server
// software, read from the registry and the service manager only.
func CollectInventory() ([]protocol.InventoryItem, error) {
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	identity, _ := Identity()
	items := []protocol.InventoryItem{
		{Category: "system", Key: "hostname", Value: host},
		{Category: "system", Key: "os", Value: identity.OS},
		{Category: "system", Key: "distribution", Value: "windows"},
		{Category: "system", Key: "distribution_version", Value: identity.OSVersion},
		{Category: "system", Key: "kernel", Value: identity.Kernel},
		{Category: "system", Key: "arch", Value: runtime.GOARCH},
		{Category: "cpu", Key: "cores", Value: strconv.Itoa(runtime.NumCPU())},
	}
	items = append(items, windowsHardwareInventory()...)
	items = append(items, serverSoftwareInventory()...)
	items = append(items, installedPrograms()...)
	items = append(items, protocol.InventoryItem{Category: "package", Key: "manager", Value: "windows-installer"}, protocol.InventoryItem{Category: "package", Key: "database", Value: `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`})
	items = append(items, protocol.InventoryItem{Category: "agent", Key: "collected_at", Value: time.Now().UTC().Format(time.RFC3339Nano)})
	return items, nil
}

type windowsSoftwareProbe struct {
	Name     string
	Services []string // service names or prefixes ending in *
	Programs []string // executables looked up on PATH
}

// serverSoftwareInventory reports well-known server software by its
// Windows service (active/inactive) or executable.
func serverSoftwareInventory() []protocol.InventoryItem {
	probes := []windowsSoftwareProbe{
		{Name: "iis", Services: []string{"W3SVC"}},
		{Name: "mysql", Services: []string{"MySQL*", "MariaDB*"}, Programs: []string{"mysqld"}},
		{Name: "sqlserver", Services: []string{"MSSQLSERVER", "MSSQL$*"}},
		{Name: "postgresql", Services: []string{"postgresql*"}, Programs: []string{"postgres"}},
		{Name: "redis", Services: []string{"Redis*"}, Programs: []string{"redis-server"}},
		{Name: "nginx", Services: []string{"nginx*"}, Programs: []string{"nginx"}},
		{Name: "docker", Services: []string{"com.docker.service", "docker"}, Programs: []string{"docker"}},
		{Name: "java", Programs: []string{"java"}},
		{Name: "node", Programs: []string{"node"}},
		{Name: "python", Programs: []string{"python"}},
		{Name: "git", Programs: []string{"git"}},
	}
	states := windowsServiceStates()
	items := []protocol.InventoryItem{}
	for _, probe := range probes {
		installed, status := false, "unavailable"
		for _, pattern := range probe.Services {
			for name, running := range states {
				if !matchesPattern(name, pattern) {
					continue
				}
				installed = true
				if running {
					status = "active"
				} else if status != "active" {
					status = "inactive"
				}
			}
		}
		version := ""
		for _, program := range probe.Programs {
			path, err := exec.LookPath(program)
			if err != nil {
				continue
			}
			installed = true
			if status == "unavailable" {
				status = "installed"
			}
			// The Microsoft Store stand-ins under WindowsApps (python) are not installs to run.
			if version == "" && !strings.Contains(strings.ToLower(path), `\windowsapps\`) {
				version = windowsSoftwareVersion(path)
			}
		}
		value, _ := json.Marshal(map[string]any{"installed": installed, "status": status, "version": version, "source": "agent-inventory"})
		items = append(items, protocol.InventoryItem{Category: "software", Key: probe.Name, Value: string(value)})
		// Same as Linux: software run as a service also reports the service state.
		if len(probe.Services) > 0 {
			items = append(items, protocol.InventoryItem{Category: "service", Key: probe.Name, Value: status})
		}
	}
	return append(items, protocol.InventoryItem{Category: "service", Key: "unit_count", Value: strconv.Itoa(len(states))})
}

func matchesPattern(name, pattern string) bool {
	name, pattern = strings.ToLower(name), strings.ToLower(pattern)
	if prefix, found := strings.CutSuffix(pattern, "*"); found {
		return strings.HasPrefix(name, prefix)
	}
	return name == pattern
}

// windowsServiceStates maps every service name to whether it runs.
func windowsServiceStates() map[string]bool {
	states := map[string]bool{}
	// Connect and enumerate rights only (mgr.Connect asks for full access).
	handle, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return states
	}
	manager := &mgr.Mgr{Handle: handle}
	defer manager.Disconnect()
	names, err := manager.ListServices()
	if err != nil {
		return states
	}
	for _, name := range names {
		// Query access only: enough to read the state, granted widely.
		namePtr, _ := windows.UTF16PtrFromString(name)
		handle, err := windows.OpenService(manager.Handle, namePtr, windows.SERVICE_QUERY_STATUS)
		if err != nil {
			continue
		}
		var status windows.SERVICE_STATUS
		if windows.QueryServiceStatus(handle, &status) == nil {
			states[name] = status.CurrentState == windows.SERVICE_RUNNING
		}
		windows.CloseServiceHandle(handle)
	}
	return states
}

// installedPrograms lists Apps & features entries (64-bit and 32-bit
// views), without system components and updates, at most 800.
func installedPrograms() []protocol.InventoryItem {
	seen := map[string]bool{}
	var items []protocol.InventoryItem
	for _, root := range []string{`SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`} {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, root, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		subkeys, _ := key.ReadSubKeyNames(-1)
		key.Close()
		for _, subkey := range subkeys {
			entry, err := registry.OpenKey(registry.LOCAL_MACHINE, root+`\`+subkey, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			name, _, _ := entry.GetStringValue("DisplayName")
			version, _, _ := entry.GetStringValue("DisplayVersion")
			publisher, _, _ := entry.GetStringValue("Publisher")
			system, _, _ := entry.GetIntegerValue("SystemComponent")
			parent, _, _ := entry.GetStringValue("ParentKeyName")
			entry.Close()
			name = strings.TrimSpace(name)
			if name == "" || system == 1 || parent != "" || seen[strings.ToLower(name)] {
				continue
			}
			seen[strings.ToLower(name)] = true
			value, _ := json.Marshal(map[string]any{"installed": true, "status": "installed", "version": strings.TrimSpace(version), "publisher": strings.TrimSpace(publisher), "source": "windows-programs"})
			items = append(items, protocol.InventoryItem{Category: "software", Key: name, Value: string(value)})
		}
	}
	sort.Slice(items, func(i, j int) bool { return strings.ToLower(items[i].Key) < strings.ToLower(items[j].Key) })
	if len(items) > 800 {
		items = items[:800]
	}
	return items
}

// InventoryCapabilities lists the modules this Windows Agent serves.
func InventoryCapabilities() []string {
	capabilities := []string{"inventory", "monitoring", "files", "terminal", "processes", "ports", "network", "services", "software", "cron", "website", "audit_logs", "command_ledger", "ops_logs", BlackboxCapability}
	if docker := locateDocker(); docker != "" {
		capabilities = append(capabilities, "docker")
		if composeAvailable(docker) {
			capabilities = append(capabilities, "docker_compose")
		}
	}
	if windowsDatabaseManageable() {
		capabilities = append(capabilities, "database_management")
		capabilities = append(capabilities, "database.rows", "database.tables.paged", "database.sql")
	}
	return capabilities
}
