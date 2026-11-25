package installer

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
)

type Probe interface {
	OSRelease(context.Context) (OSInfo, error)
	Resources(context.Context) (ResourceInfo, error)
	HasCommand(context.Context, string) bool
	PortStatus(context.Context, int) (PortStatus, error)
	FirewallStatus(context.Context, []int) (FirewallStatus, error)
	DNSReachable(context.Context) bool
	InternetReachable(context.Context) bool
}

type SystemProbe struct{ Runner CommandRunner }

func (p SystemProbe) commandRunner() CommandRunner {
	if p.Runner == nil {
		return ExecRunner{}
	}
	return p.Runner
}

func (p SystemProbe) OSRelease(ctx context.Context) (OSInfo, error) {
	info := OSInfo{Architecture: runtime.GOARCH}
	if runtime.GOOS != "linux" {
		info.Distribution = runtime.GOOS
		info.Supported = false
		return info, nil
	}
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return info, err
	}
	values := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := scanner.Text()
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			values[parts[0]] = strings.Trim(strings.TrimSpace(parts[1]), `"`)
		}
	}
	info.Distribution = values["ID"]
	if info.Distribution == "" {
		info.Distribution = values["NAME"]
	}
	info.Version = values["VERSION_ID"]
	if result, runErr := p.commandRunner().Run(ctx, "uname", "-r"); runErr == nil {
		info.Kernel = strings.TrimSpace(result.Stdout)
	}
	info.Supported = supportedDistribution(info.Distribution)
	return info, scanner.Err()
}

func supportedDistribution(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ubuntu", "debian", "rocky", "almalinux", "centos", "alibaba":
		return true
	default:
		return false
	}
}

func (p SystemProbe) Resources(ctx context.Context) (ResourceInfo, error) {
	result := ResourceInfo{CPUCores: runtime.NumCPU()}
	if runtime.GOOS == "linux" {
		if data, err := os.ReadFile("/proc/meminfo"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				fields := strings.Fields(line)
				if len(fields) >= 2 && fields[0] == "MemTotal:" {
					kb, _ := strconv.ParseInt(fields[1], 10, 64)
					result.MemoryBytes = kb * 1024
					break
				}
			}
		}
		if out, err := p.commandRunner().Run(ctx, "df", "-P", "/"); err == nil {
			lines := strings.Split(strings.TrimSpace(out.Stdout), "\n")
			if len(lines) >= 2 {
				fields := strings.Fields(lines[len(lines)-1])
				if len(fields) >= 4 {
					kb, _ := strconv.ParseInt(fields[3], 10, 64)
					result.DiskBytes = kb * 1024
				}
			}
		}
	}
	return result, nil
}

func (p SystemProbe) HasCommand(ctx context.Context, command string) bool {
	_, err := p.commandRunner().Run(ctx, "sh", "-c", "command -v -- \"$1\"", "panel-installer", command)
	return err == nil
}

func (p SystemProbe) PortStatus(ctx context.Context, port int) (PortStatus, error) {
	status := PortStatus{Port: port, Available: true}
	if port < 1 || port > 65535 {
		return status, fmt.Errorf("invalid port")
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		status.Available = false
		status.Owner = "unknown process"
		return status, nil
	}
	_ = listener.Close()
	return status, nil
}

func (p SystemProbe) FirewallStatus(_ context.Context, ports []int) (FirewallStatus, error) {
	status := FirewallStatus{Allowed: map[int]bool{}}
	// Firewall changes are never inferred as permission to mutate.  A missing
	// firewall command is reported as unknown/confirmation-needed.
	status.NeedsConfirmation = len(ports) > 0
	for _, port := range ports {
		status.Allowed[port] = false
	}
	return status, nil
}

func (p SystemProbe) DNSReachable(_ context.Context) bool {
	_, err := net.LookupHost("example.com")
	return err == nil
}
func (p SystemProbe) InternetReachable(_ context.Context) bool {
	conn, err := net.DialTimeout("tcp", "1.1.1.1:443", 2e9)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

type PreflightOptions struct {
	Ports                []int
	MinMemoryBytes       int64
	MinDiskBytes         int64
	AllowFirewallChanges bool
}

func EvaluatePreflight(ctx context.Context, probe Probe, options PreflightOptions) (PreflightReport, error) {
	if probe == nil {
		probe = SystemProbe{}
	}
	report := PreflightReport{Ports: map[int]PortStatus{}}
	osInfo, err := probe.OSRelease(ctx)
	if err != nil {
		return report, err
	}
	report.OS = osInfo
	resources, err := probe.Resources(ctx)
	if err != nil {
		return report, err
	}
	report.Resources = resources
	report.DNSReachable, report.InternetReachable = probe.DNSReachable(ctx), probe.InternetReachable(ctx)
	for _, port := range uniquePorts(options.Ports) {
		status, portErr := probe.PortStatus(ctx, port)
		if portErr != nil {
			return report, portErr
		}
		report.Ports[port] = status
	}
	firewall, err := probe.FirewallStatus(ctx, options.Ports)
	if err != nil {
		return report, err
	}
	// NeedsConfirmation stays as probed even when changes are allowed: the
	// installer relies on it to know that it must open the ports.
	report.Firewall = firewall
	report.Systemd = probe.HasCommand(ctx, "systemctl")
	if probe.HasCommand(ctx, "apt-get") {
		report.PackageManager = "apt"
	} else if probe.HasCommand(ctx, "dnf") {
		report.PackageManager = "dnf"
	} else if probe.HasCommand(ctx, "yum") {
		report.PackageManager = "yum"
	}
	report.Checks = []Check{
		{Name: "os", Status: boolStatus(report.OS.Supported), Detail: report.OS.Distribution},
		{Name: "architecture", Status: boolStatus(report.OS.Architecture == "amd64" || report.OS.Architecture == "arm64"), Detail: report.OS.Architecture},
		{Name: "dns", Status: boolStatus(report.DNSReachable)},
		{Name: "internet", Status: boolStatus(report.InternetReachable)},
		{Name: "package-manager", Status: boolStatus(report.PackageManager != ""), Detail: report.PackageManager},
		{Name: "systemd", Status: boolStatus(report.Systemd)},
	}
	status := "SUPPORTED"
	if !report.OS.Supported || (report.OS.Architecture != "amd64" && report.OS.Architecture != "arm64") {
		status = "UNSUPPORTED"
	}
	if (!report.DNSReachable || !report.InternetReachable) && status == "SUPPORTED" {
		status = "BLOCKED"
		report.Checks = append(report.Checks, Check{Name: "network", Status: "FAIL", Detail: "DNS 或 Internet 不可用"})
	}
	for port, value := range report.Ports {
		report.Checks = append(report.Checks, Check{Name: fmt.Sprintf("port-%d", port), Status: boolStatus(value.Available), Detail: value.Owner})
		if !value.Available && status == "SUPPORTED" {
			status = "BLOCKED"
		}
	}
	if report.Firewall.NeedsConfirmation && !options.AllowFirewallChanges && status == "SUPPORTED" {
		status = "BLOCKED"
	}
	if options.MinMemoryBytes > 0 && report.Resources.MemoryBytes > 0 && report.Resources.MemoryBytes < options.MinMemoryBytes {
		status = "BLOCKED"
		report.Checks = append(report.Checks, Check{Name: "memory", Status: "FAIL", Detail: string(ErrInsufficientMemory)})
	}
	if options.MinDiskBytes > 0 && report.Resources.DiskBytes > 0 && report.Resources.DiskBytes < options.MinDiskBytes {
		status = "BLOCKED"
		report.Checks = append(report.Checks, Check{Name: "disk", Status: "FAIL", Detail: string(ErrInsufficientDisk)})
	}
	report.Status = status
	return report, nil
}

func boolStatus(value bool) string {
	if value {
		return "PASS"
	}
	return "FAIL"
}
func uniquePorts(values []int) []int {
	seen := map[int]bool{}
	result := []int{}
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}
