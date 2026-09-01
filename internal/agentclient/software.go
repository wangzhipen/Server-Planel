package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

var errSoftwareInvalid = errors.New("software request is not allowed")

const softwareHelperBinary = "/usr/local/bin/server-panel-v4-agent"
const softwareDefaultTargetDir = "/opt/server-panel/software"

var softwareCatalogIDs = map[string]struct{}{
	"apache": {}, "php": {}, "java": {}, "python": {}, "nodejs": {}, "nginx": {}, "tomcat": {}, "mysql": {}, "postgresql": {}, "mongodb": {}, "redis": {}, "memcached": {}, "rabbitmq": {}, "kafka": {}, "zookeeper": {}, "elasticsearch": {}, "docker": {}, "node_exporter": {},
}

func (o *Operations) enqueueSoftware(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	o.mu.Lock()
	session := o.softwareSessions[frame.SessionID]
	o.mu.Unlock()
	if session == nil {
		softwareResponse(frame, send, protocol.SoftwareResponse{Error: "software session is unavailable"})
		return
	}
	select {
	case session.queue <- frame:
	default:
		softwareResponse(frame, send, protocol.SoftwareResponse{Error: "software session is busy"})
	}
}

func (o *Operations) runSoftwareSession(ctx context.Context, session *softwareSession, send func(protocol.TunnelFrame) error) {
	for {
		select {
		case <-ctx.Done():
			return
		case frame := <-session.queue:
			o.software(ctx, frame, send)
		}
	}
}

func (o *Operations) software(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var request protocol.SoftwareRequest
	if err := json.Unmarshal(frame.Payload, &request); err != nil {
		softwareResponse(frame, send, protocol.SoftwareResponse{Error: errSoftwareInvalid.Error()})
		return
	}
	command, args, err := softwareCommand(request)
	if err != nil {
		softwareResponse(frame, send, protocol.SoftwareResponse{Operation: request.Operation, Software: request.Software, Error: err.Error()})
		return
	}
	timeout := 30 * time.Minute
	if request.Operation == "inventory" {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	var output limitedOperationBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	response := protocol.SoftwareResponse{Success: err == nil, Operation: request.Operation, Software: request.Software, Output: output.String()}
	if request.Operation == "inventory" && err == nil {
		response.Installed, response.Version = parseSoftwareInventory(output.String())
	}
	if err != nil {
		if ctx.Err() != nil {
			response.Error = "software deployment timed out"
		} else {
			response.Error = "software deployment failed"
		}
	}
	softwareResponse(frame, send, response)
}

func softwareResponse(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error, response protocol.SoftwareResponse) {
	payload, _ := json.Marshal(response)
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: payload})
}

func softwareCommand(request protocol.SoftwareRequest) (string, []string, error) {
	if err := validateSoftwareRequest(request); err != nil {
		return "", nil, err
	}
	if request.Operation == "inventory" {
		return fixedSoftwareInventoryCommand(request)
	}
	if request.Operation == "preflight" {
		return fixedSoftwarePackageCommand(request)
	}
	if runtime.GOOS == "linux" {
		return "sudo", []string{"-n", softwareHelperBinary, "software-helper", request.Operation, strings.TrimSpace(request.Software), request.Version}, nil
	}
	return fixedSoftwarePackageCommand(request)
}

func fixedSoftwareCommand(request protocol.SoftwareRequest) (string, []string, error) {
	return fixedSoftwarePackageCommand(request)
}

func validateSoftwareRequest(request protocol.SoftwareRequest) error {
	if request.Operation != "install" && request.Operation != "uninstall" && request.Operation != "preflight" && request.Operation != "inventory" || request.Version != "system" {
		return errSoftwareInvalid
	}
	if target := strings.TrimSpace(request.TargetDir); target != "" && target != softwareDefaultTargetDir {
		return errSoftwareInvalid
	}
	if _, ok := softwareCatalogIDs[strings.TrimSpace(request.Software)]; !ok {
		return errSoftwareInvalid
	}
	return nil
}

func parseSoftwareInventory(output string) (bool, string) {
	fields := strings.SplitN(strings.TrimSpace(output), "\t", 2)
	if len(fields) == 0 || fields[0] != "installed" {
		return false, ""
	}
	if len(fields) == 2 {
		return true, strings.TrimSpace(fields[1])
	}
	return true, ""
}

func fixedSoftwareInventoryCommand(request protocol.SoftwareRequest) (string, []string, error) {
	if err := validateSoftwareRequest(request); err != nil {
		return "", nil, err
	}
	if runtime.GOOS == "windows" {
		patterns := map[string]string{"java": "Java|Temurin|OpenJDK", "python": "Python", "nodejs": "Node.js", "nginx": "nginx", "mysql": "MySQL", "postgresql": "PostgreSQL", "redis": "Redis", "docker": "Docker Desktop"}
		pattern := patterns[strings.TrimSpace(request.Software)]
		if pattern == "" {
			return "", nil, errSoftwareInvalid
		}
		script := "$items = Get-ItemProperty 'HKLM:\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\*','HKLM:\\Software\\Wow6432Node\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\*' -ErrorAction SilentlyContinue; $item = $items | Where-Object { $_.DisplayName -match '" + pattern + "' } | Select-Object -First 1; if ($item) { Write-Output ('installed`t' + [string]$item.DisplayVersion) } else { Write-Output 'absent`t' }"
		return "powershell.exe", []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script}, nil
	}
	candidates, ok := softwareInventoryPackages[strings.TrimSpace(request.Software)]
	if !ok {
		return "", nil, errSoftwareInvalid
	}
	return "/bin/sh", []string{"-c", softwareInventoryScript(candidates)}, nil
}

type softwareInventoryPackageSet struct {
	Debian []string
	RPM    []string
	Alpine []string
}

// These candidates are a closed catalog, not browser input. Different Linux
// families use different package names for the same product, especially Java,
// Apache, MySQL/MariaDB, and Docker.
var softwareInventoryPackages = map[string]softwareInventoryPackageSet{
	"apache":        {Debian: []string{"apache2"}, RPM: []string{"httpd"}, Alpine: []string{"apache2"}},
	"php":           {Debian: []string{"php", "php-fpm"}, RPM: []string{"php", "php-fpm"}, Alpine: []string{"php", "php-fpm"}},
	"java":          {Debian: []string{"default-jre", "openjdk-21-jre", "openjdk-17-jre", "openjdk-11-jre", "openjdk-8-jre"}, RPM: []string{"java-21-openjdk", "java-17-openjdk", "java-11-openjdk", "java-1.8.0-openjdk"}, Alpine: []string{"openjdk21-jre", "openjdk17-jre", "openjdk11-jre", "openjdk8-jre"}},
	"python":        {Debian: []string{"python3"}, RPM: []string{"python3"}, Alpine: []string{"python3"}},
	"nodejs":        {Debian: []string{"nodejs"}, RPM: []string{"nodejs"}, Alpine: []string{"nodejs"}},
	"nginx":         {Debian: []string{"nginx"}, RPM: []string{"nginx"}, Alpine: []string{"nginx"}},
	"tomcat":        {Debian: []string{"tomcat10", "tomcat9", "tomcat"}, RPM: []string{"tomcat"}, Alpine: []string{"tomcat"}},
	"mysql":         {Debian: []string{"mysql-server", "mysql-community-server", "mariadb-server"}, RPM: []string{"mysql-community-server", "mysql-server", "mariadb-server"}, Alpine: []string{"mysql", "mariadb"}},
	"postgresql":    {Debian: []string{"postgresql"}, RPM: []string{"postgresql-server", "postgresql"}, Alpine: []string{"postgresql"}},
	"mongodb":       {Debian: []string{"mongodb-org", "mongodb"}, RPM: []string{"mongodb-org", "mongodb"}, Alpine: []string{"mongodb"}},
	"redis":         {Debian: []string{"redis-server"}, RPM: []string{"redis"}, Alpine: []string{"redis"}},
	"memcached":     {Debian: []string{"memcached"}, RPM: []string{"memcached"}, Alpine: []string{"memcached"}},
	"rabbitmq":      {Debian: []string{"rabbitmq-server"}, RPM: []string{"rabbitmq-server"}, Alpine: []string{"rabbitmq-server"}},
	"kafka":         {Debian: []string{"kafka"}, RPM: []string{"kafka"}, Alpine: []string{"kafka"}},
	"zookeeper":     {Debian: []string{"zookeeper"}, RPM: []string{"zookeeper"}, Alpine: []string{"zookeeper"}},
	"elasticsearch": {Debian: []string{"elasticsearch"}, RPM: []string{"elasticsearch"}, Alpine: []string{"elasticsearch"}},
	"docker":        {Debian: []string{"docker.io", "docker-ce", "docker-ce-cli"}, RPM: []string{"docker-ce", "moby-engine", "docker"}, Alpine: []string{"docker"}},
	"node_exporter": {Debian: []string{"prometheus-node-exporter"}, RPM: []string{"node_exporter", "node-exporter"}, Alpine: []string{"node-exporter"}},
}

func softwareInventoryScript(packages softwareInventoryPackageSet) string {
	return "if command -v dpkg-query >/dev/null 2>&1; then for pkg in " + strings.Join(packages.Debian, " ") + "; do version=$(dpkg-query -W -f='${Version}' -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; elif command -v rpm >/dev/null 2>&1; then for pkg in " + strings.Join(packages.RPM, " ") + "; do version=$(rpm -q --qf '%{VERSION}-%{RELEASE}' -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; elif command -v apk >/dev/null 2>&1; then for pkg in " + strings.Join(packages.Alpine, " ") + "; do version=$(apk info -e -v -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; fi; printf 'absent\\t\\n'"
}

func fixedSoftwarePackageCommand(request protocol.SoftwareRequest) (string, []string, error) {
	if err := validateSoftwareRequest(request); err != nil {
		return "", nil, err
	}
	if request.Operation == "preflight" {
		if runtime.GOOS == "windows" {
			return "winget", []string{"--version"}, nil
		}
		return "/bin/sh", []string{"-c", "command -v apt-get >/dev/null 2>&1 || command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1 || command -v apk >/dev/null 2>&1"}, nil
	}
	if runtime.GOOS == "windows" {
		ids := map[string]string{"java": "EclipseAdoptium.Temurin.21.JDK", "python": "Python.Python.3.12", "nodejs": "OpenJS.NodeJS.LTS", "nginx": "nginx.nginx", "mysql": "Oracle.MySQL", "postgresql": "PostgreSQL.PostgreSQL", "redis": "Redis.Redis", "docker": "Docker.DockerDesktop"}
		id := ids[strings.TrimSpace(request.Software)]
		if id == "" {
			return "", nil, errSoftwareInvalid
		}
		action := "install"
		if request.Operation == "uninstall" {
			action = "uninstall"
		}
		return "winget", []string{action, "--id", id, "--exact", "--silent", "--accept-source-agreements", "--accept-package-agreements"}, nil
	}
	packages := map[string]string{"apache": "apache2", "php": "php", "java": "openjdk", "python": "python3", "nodejs": "nodejs", "nginx": "nginx", "tomcat": "tomcat", "mysql": "mysql-server", "postgresql": "postgresql", "mongodb": "mongodb", "redis": "redis-server", "memcached": "memcached", "rabbitmq": "rabbitmq-server", "kafka": "kafka", "zookeeper": "zookeeper", "elasticsearch": "elasticsearch", "docker": "docker.io", "node_exporter": "prometheus-node-exporter"}
	name := packages[strings.TrimSpace(request.Software)]
	if name == "" {
		return "", nil, errSoftwareInvalid
	}
	verb := "install"
	if request.Operation == "uninstall" {
		verb = "remove"
	}
	command := "if command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive apt-get " + verb + " -y -- " + name + "; elif command -v dnf >/dev/null 2>&1; then dnf " + verb + " -y -- " + name + "; elif command -v yum >/dev/null 2>&1; then yum " + verb + " -y -- " + name + "; elif command -v apk >/dev/null 2>&1; then apk " + map[string]string{"install": "add --no-cache", "remove": "del"}[verb] + " " + name + "; else exit 127; fi"
	return "/bin/sh", []string{"-c", command}, nil
}

// ValidateSoftwareHelperArgs validates the only arguments accepted by the
// privileged helper. It intentionally accepts no command, package, or path
// supplied by a caller.
func ValidateSoftwareHelperArgs(args []string) (protocol.SoftwareRequest, error) {
	if len(args) != 3 {
		return protocol.SoftwareRequest{}, errSoftwareInvalid
	}
	request := protocol.SoftwareRequest{Operation: args[0], Software: args[1], Version: args[2]}
	if err := validateSoftwareRequest(request); err != nil {
		return protocol.SoftwareRequest{}, err
	}
	if _, _, err := fixedSoftwarePackageCommand(request); err != nil {
		return protocol.SoftwareRequest{}, err
	}
	return request, nil
}

// SoftwareHelperCommand returns the fixed package-manager command executed by
// the root-only helper, without invoking a shell on the caller's behalf.
func SoftwareHelperCommand(args []string) (string, []string, error) {
	request, err := ValidateSoftwareHelperArgs(args)
	if err != nil {
		return "", nil, err
	}
	return fixedSoftwarePackageCommand(request)
}

// SoftwareHelperSudoers returns exact sudoers command entries for the closed
// software catalog. No wildcard arguments are used.
func SoftwareHelperSudoers() string {
	ids := []string{"apache", "php", "java", "python", "nodejs", "nginx", "tomcat", "mysql", "postgresql", "mongodb", "redis", "memcached", "rabbitmq", "kafka", "zookeeper", "elasticsearch", "docker", "node_exporter"}
	parts := make([]string, 0, len(ids)*2)
	for _, operation := range []string{"install", "uninstall"} {
		for _, id := range ids {
			parts = append(parts, softwareHelperBinary+" software-helper "+operation+" "+id+" system")
		}
	}
	return "server-panel-v4-agent ALL=(root) NOPASSWD: " + strings.Join(parts, ", ") + "\n"
}
