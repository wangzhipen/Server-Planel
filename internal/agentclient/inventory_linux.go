//go:build linux

package agentclient

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
)

// CollectInventory reads fixed, read-only Linux kernel/configuration files.
// It deliberately has no command-string input and never invokes a shell.
func CollectInventory() ([]protocol.InventoryItem, error) {
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	release := readKeyValues("/etc/os-release")
	kernel := strings.TrimSpace(readFile("/proc/sys/kernel/osrelease"))
	if kernel == "" {
		kernel = strings.TrimSpace(readFile("/proc/version"))
	}
	items := []protocol.InventoryItem{
		{Category: "system", Key: "hostname", Value: host},
		{Category: "system", Key: "os", Value: release["NAME"]},
		{Category: "system", Key: "distribution", Value: release["ID"]},
		{Category: "system", Key: "distribution_version", Value: release["VERSION_ID"]},
		{Category: "system", Key: "kernel", Value: kernel},
		{Category: "system", Key: "arch", Value: runtime.GOARCH},
		{Category: "cpu", Key: "model", Value: cpuModel()},
		{Category: "cpu", Key: "cores", Value: strconv.Itoa(runtime.NumCPU())},
		{Category: "cpu", Key: "load", Value: strings.Join(strings.Fields(readFile("/proc/loadavg"))[:minInt(3, len(strings.Fields(readFile("/proc/loadavg"))))], " ")},
	}
	mem := readKeyValues("/proc/meminfo")
	total := kilobytes(mem["MemTotal"])
	available := kilobytes(mem["MemAvailable"])
	items = append(items,
		protocol.InventoryItem{Category: "memory", Key: "total_bytes", Value: strconv.FormatInt(total, 10)},
		protocol.InventoryItem{Category: "memory", Key: "available_bytes", Value: strconv.FormatInt(available, 10)},
		protocol.InventoryItem{Category: "memory", Key: "used_bytes", Value: strconv.FormatInt(maxInt64(total-available, 0), 10)},
		protocol.InventoryItem{Category: "memory", Key: "swap_total_bytes", Value: strconv.FormatInt(kilobytes(mem["SwapTotal"]), 10)},
		protocol.InventoryItem{Category: "memory", Key: "swap_free_bytes", Value: strconv.FormatInt(kilobytes(mem["SwapFree"]), 10)},
	)
	items = append(items, diskInventory()...)
	items = append(items, networkInventory()...)
	items = append(items, processInventory()...)
	items = append(items, serviceInventory()...)
	items = append(items, softwareInventory()...)
	items = append(items, runtimeInventory()...)
	items = append(items, packageInventory()...)
	items = append(items, defaultFingerprinter.Items()...)
	items = append(items, protocol.InventoryItem{Category: "agent", Key: "collected_at", Value: time.Now().UTC().Format(time.RFC3339Nano)})
	return items, nil
}

func InventoryCapabilities() []string {
	// These operation areas are implemented by the Agent operation
	// protocol as well as the inventory/metrics collectors. Advertise them at
	// the identity boundary so the React capability gate does not hide working
	// processes and ports views.
	capabilities := []string{"inventory", "monitoring", "files", "terminal", "processes", "network", "cron", "website", "audit_logs", "command_ledger", "ops_logs", BlackboxCapability}
	if _, err := exec.LookPath("docker"); err == nil {
		capabilities = append(capabilities, dockerservice.Capability)
		if _, err := exec.LookPath("docker-compose"); err == nil {
			capabilities = append(capabilities, "docker_compose")
		} else if _, err := exec.LookPath("docker"); err == nil {
			if _, err := runCommand("docker", "compose", "version", "--short"); err == nil {
				capabilities = append(capabilities, "docker_compose")
			}
		}
	}
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		if _, err := exec.LookPath("systemctl"); err == nil {
			capabilities = append(capabilities, "systemd")
		}
	}
	for _, pair := range [][2]string{{"mariadb", "mariadb-dump"}, {"mysql", "mysqldump"}, {"psql", "pg_dump"}} {
		if _, err := exec.LookPath(pair[0]); err == nil {
			if _, dumpErr := exec.LookPath(pair[1]); dumpErr == nil && !containsCapability(capabilities, "database_management") {
				capabilities = append(capabilities, "database_management")
				capabilities = append(capabilities, "database.rows", "database.tables.paged", "database.sql")
			}
		}
	}
	return capabilities
}

func containsCapability(capabilities []string, expected string) bool {
	for _, capability := range capabilities {
		if capability == expected {
			return true
		}
	}
	return false
}

func cpuModel() string {
	return cpuModelFrom(readFile("/proc/cpuinfo"))
}

// bareCPUModel is a model name that is only family/model numbers, as some
// hypervisors report it (VMware on AMD: "17/68").
var bareCPUModel = regexp.MustCompile(`^[0-9]+/[0-9]+$`)

// cpuModelFrom reads the model from /proc/cpuinfo. A bare "17/68" gets its
// vendor in front (found in acceptance, r390, where the overview said only
// "17/68").
func cpuModelFrom(cpuinfo string) string {
	model, vendor := "", ""
	for _, line := range strings.Split(cpuinfo, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key, value := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		switch {
		case value == "":
		case model == "" && (key == "model name" || key == "Hardware"):
			model = value
		case vendor == "" && key == "vendor_id":
			vendor = value
		}
	}
	if !bareCPUModel.MatchString(model) || vendor == "" {
		return model
	}
	switch vendor {
	case "AuthenticAMD":
		return "AMD " + model
	case "GenuineIntel":
		return "Intel " + model
	}
	return vendor + " " + model
}

func diskInventory() []protocol.InventoryItem {
	items := []protocol.InventoryItem{}
	for _, line := range strings.Split(strings.TrimSpace(readFile("/proc/mounts")), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || strings.HasPrefix(fields[1], "/proc") || strings.HasPrefix(fields[1], "/sys") || strings.HasPrefix(fields[1], "/dev") {
			continue
		}
		mount := strings.ReplaceAll(strings.ReplaceAll(fields[1], "\\040", " "), "\\011", "\t")
		var stat syscall.Statfs_t
		if err := syscall.Statfs(mount, &stat); err != nil || stat.Blocks == 0 {
			continue
		}
		blockSize := uint64(stat.Bsize)
		value, _ := json.Marshal(map[string]any{"device": fields[0], "filesystem": fields[2], "mount": mount, "totalBytes": stat.Blocks * blockSize, "freeBytes": stat.Bavail * blockSize, "usedBytes": (stat.Blocks - stat.Bfree) * blockSize})
		items = append(items, protocol.InventoryItem{Category: "disk", Key: mount, Value: string(value)})
	}
	return items
}

func networkInventory() []protocol.InventoryItem {
	items := []protocol.InventoryItem{}
	interfaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range interfaces {
			addresses, _ := iface.Addrs()
			values := make([]string, 0, len(addresses))
			for _, address := range addresses {
				values = append(values, address.String())
			}
			value, _ := json.Marshal(map[string]any{"name": iface.Name, "mac": iface.HardwareAddr.String(), "flags": iface.Flags.String(), "addresses": values})
			items = append(items, protocol.InventoryItem{Category: "network", Key: "interface:" + iface.Name, Value: string(value)})
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(readFile("/proc/net/route")), "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		gateway := fields[2]
		if decoded, decodeErr := decodeIPv4Hex(gateway); decodeErr == nil {
			gateway = decoded
		}
		items = append(items, protocol.InventoryItem{Category: "network", Key: "route:" + fields[0] + ":" + fields[1], Value: fields[0] + " via " + gateway})
	}
	dnsIndex := 0
	for _, line := range strings.Split(readFile("/etc/resolv.conf"), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "nameserver" {
			items = append(items, protocol.InventoryItem{Category: "network", Key: "dns:" + strconv.Itoa(dnsIndex), Value: fields[1]})
			dnsIndex++
		}
	}
	return items
}

func processInventory() []protocol.InventoryItem {
	entries, _ := os.ReadDir("/proc")
	items := []protocol.InventoryItem{}
	count := 0
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		count++
		if len(items) >= 100 {
			continue
		}
		pid := entry.Name()
		name := strings.TrimSpace(readFile("/proc/" + pid + "/comm"))
		stat := strings.Fields(readFile("/proc/" + pid + "/stat"))
		state := ""
		if len(stat) > 2 {
			state = stat[2]
		}
		value, _ := json.Marshal(map[string]string{"pid": pid, "name": name, "state": state})
		items = append(items, protocol.InventoryItem{Category: "process", Key: "pid:" + pid, Value: string(value)})
	}
	return append([]protocol.InventoryItem{{Category: "process", Key: "count", Value: strconv.Itoa(count)}}, items...)
}

func serviceInventory() []protocol.InventoryItem {
	items := []protocol.InventoryItem{}
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		items = append(items, protocol.InventoryItem{Category: "service", Key: "systemd", Value: "running"})
	} else {
		items = append(items, protocol.InventoryItem{Category: "service", Key: "systemd", Value: "unavailable"})
	}
	count := 0
	for _, root := range []string{"/etc/systemd/system", "/usr/lib/systemd/system"} {
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".service") {
				count++
			}
		}
	}
	items = append(items, protocol.InventoryItem{Category: "service", Key: "unit_count", Value: strconv.Itoa(count)})
	return items
}

type softwareProbe struct {
	Name        string
	Executables []string
	Unit        string
}

// softwareInventory is a bounded, read-only discovery catalog. It uses
// executable lookup and fixed systemd unit identifiers only; no shell text or
// user-provided command crosses the Agent boundary.
func softwareInventory() []protocol.InventoryItem {
	probes := []softwareProbe{
		{Name: "docker", Executables: []string{"docker"}, Unit: "docker.service"},
		{Name: "nginx", Executables: []string{"nginx"}, Unit: "nginx.service"},
		{Name: "mysql", Executables: []string{"mysqld", "mariadbd"}, Unit: "mysql.service"},
		{Name: "redis", Executables: []string{"redis-server"}, Unit: "redis.service"},
		{Name: "java", Executables: []string{"java"}},
		{Name: "node", Executables: []string{"node"}},
	}
	items := make([]protocol.InventoryItem, 0, len(probes))
	for _, probe := range probes {
		installed := false
		for _, executable := range probe.Executables {
			if _, err := exec.LookPath(executable); err == nil {
				installed = true
				break
			}
		}
		status := "unavailable"
		if installed {
			status = "installed"
			if probe.Unit != "" {
				if _, err := exec.LookPath("systemctl"); err == nil {
					if err := exec.Command("systemctl", "is-active", "--quiet", probe.Unit).Run(); err == nil {
						status = "active"
					} else {
						status = "inactive"
					}
				}
			}
		}
		version := ""
		if installed {
			for _, executable := range probe.Executables {
				if _, err := exec.LookPath(executable); err == nil {
					version = softwareVersion(executable)
					if version != "" {
						break
					}
				}
			}
		}
		value, _ := json.Marshal(map[string]any{"installed": installed, "status": status, "version": version, "source": "agent-inventory"})
		items = append(items, protocol.InventoryItem{Category: "software", Key: probe.Name, Value: string(value)})
		if probe.Unit != "" {
			items = append(items, protocol.InventoryItem{Category: "service", Key: probe.Name, Value: status})
		}
	}
	return items
}

func softwareVersion(executable string) string {
	// Stdout only: tools such as docker print config warnings on stderr
	// ("WARNING: Error loading config file ...") before any version.
	output, err := exec.Command(executable, "--version").Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n")
	for _, line := range lines {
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

func runtimeInventory() []protocol.InventoryItem {
	docker := "unavailable"
	if _, err := os.Stat("/var/run/docker.sock"); err == nil {
		docker = "socket-present"
	} else if _, err := os.Stat("/var/lib/docker"); err == nil {
		docker = "installed"
	}
	return []protocol.InventoryItem{{Category: "docker", Key: "status", Value: docker}}
}

func packageInventory() []protocol.InventoryItem {
	manager, database := "unknown", ""
	for _, root := range []string{"/var/lib/rpm", "/usr/lib/sysimage/rpm"} {
		if entries, err := os.ReadDir(root); err == nil {
			manager = "rpm"
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), "rpmdb") || strings.HasPrefix(entry.Name(), "Packages") {
					database = root + "/" + entry.Name()
					break
				}
			}
			if database != "" {
				break
			}
		}
	}
	if manager == "unknown" {
		if _, err := os.Stat("/var/lib/dpkg/status"); err == nil {
			manager, database = "dpkg", "/var/lib/dpkg/status"
		}
	}
	return []protocol.InventoryItem{{Category: "package", Key: "manager", Value: manager}, {Category: "package", Key: "database", Value: database}}
}

func decodeIPv4Hex(value string) (string, error) {
	if len(value) != 8 {
		return "", errors.New("invalid IPv4 route")
	}
	raw, err := hex.DecodeString(value)
	if err != nil {
		return "", err
	}
	return net.IPv4(raw[3], raw[2], raw[1], raw[0]).String(), nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt64(value, min int64) int64 {
	if value < min {
		return min
	}
	return value
}
