package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
)

var errSoftwareInvalid = errors.New("software request is not allowed")

const softwareHelperBinary = "/usr/local/bin/server-panel-agent"
const softwareDefaultTargetDir = "/opt/server-panel/software"

// helperBinaryPath returns the executable used for privileged self-dispatch.
// Production keeps the stable /usr/local/bin path, while isolated Agent
// instances (for example an acceptance fixture) can point at their own copy
// without changing the global host filesystem. The value is deliberately
// restricted to an absolute path whose basename is server-panel-agent so an
// ambient environment cannot turn the sudo boundary into an arbitrary binary
// launcher.
func helperBinaryPath() string {
	configured := strings.TrimSpace(os.Getenv("SERVER_PANEL_AGENT_HELPER_BINARY"))
	if configured == "" || !filepath.IsAbs(configured) || filepath.Base(configured) != "server-panel-agent" || strings.ContainsAny(configured, "\r\n\t") {
		return softwareHelperBinary
	}
	return filepath.Clean(configured)
}

var softwareCatalogIDs = map[string]struct{}{
	"apache": {}, "openresty": {}, "php": {}, "java": {}, "python": {}, "nodejs": {}, "nginx": {}, "tomcat": {}, "mysql": {}, "mariadb": {}, "postgresql": {}, "mongodb": {}, "redis": {}, "memcached": {}, "rabbitmq": {}, "kafka": {}, "zookeeper": {}, "elasticsearch": {}, "docker": {}, "go": {}, "bun": {}, "git": {}, "docker-compose": {}, "supervisor": {}, "pm2": {}, "node-exporter": {}, "prometheus": {}, "grafana": {}, "acl": {},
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
	if runtime.GOOS == "linux" && request.Operation != "inventory" {
		if err := validateSoftwareRequest(request); err != nil {
			softwareResponse(frame, send, protocol.SoftwareResponse{Operation: request.Operation, Software: request.Software, Error: err.Error()})
			return
		}
		response, handled := softwarebroker.Request(parent, softwarebroker.SocketPath, request)
		if !handled {
			response = protocol.SoftwareResponse{Operation: request.Operation, Software: request.Software, Error: "restricted software helper is not installed; configure the V8 Agent software broker"}
		}
		softwareResponse(frame, send, response)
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
		return "sudo", []string{"-n", helperBinaryPath(), "software-helper", request.Operation, strings.TrimSpace(request.Software), request.Version}, nil
	}
	return fixedSoftwarePackageCommand(request)
}

func fixedSoftwareCommand(request protocol.SoftwareRequest) (string, []string, error) {
	return fixedSoftwarePackageCommand(request)
}

func validateSoftwareRequest(request protocol.SoftwareRequest) error {
	if request.Operation != "install" && request.Operation != "uninstall" && request.Operation != "upgrade" && request.Operation != "preflight" && request.Operation != "inventory" {
		return errSoftwareInvalid
	}
	if request.Version != "system" {
		item, ok := software.GetSoftware(strings.TrimSpace(request.Software))
		if !ok || request.Operation == "inventory" {
			return errSoftwareInvalid
		}
		versionSupported := false
		for _, candidate := range item.Versions {
			if candidate == request.Version {
				versionSupported = true
				break
			}
		}
		if !versionSupported {
			return errSoftwareInvalid
		}
		if _, artifactOK := item.Artifacts[request.Version]; !artifactOK && !strings.Contains(item.InstallMethod, "system-package") {
			return errSoftwareInvalid
		}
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
		patterns := map[string]string{"java": "Java|Temurin|OpenJDK", "python": "Python", "nodejs": "Node.js", "nginx": "nginx", "openresty": "OpenResty", "mysql": "MySQL", "mariadb": "MariaDB", "postgresql": "PostgreSQL", "redis": "Redis", "docker": "Docker Desktop", "go": "Go Programming Language", "git": "Git", "docker-compose": "Docker Compose", "supervisor": "Supervisor", "pm2": "PM2", "node-exporter": "Node Exporter", "prometheus": "Prometheus", "grafana": "Grafana"}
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
	prefix := ""
	if request.Software == "docker-compose" {
		prefix = software.ManagedComposeInventoryProbe()
	}
	return "/bin/sh", []string{"-c", prefix + softwareInventoryScript(candidates)}, nil
}

type softwareInventoryPackageSet struct {
	Debian []string
	RPM    []string
	Alpine []string
	// Binaries catches tarball and vendor-script installs (for example MySQL
	// unpacked under /usr/local/mysql) that no package manager knows about.
	Binaries []string
}

// These candidates are a closed catalog, not browser input. Different Linux
// families use different package names for the same product, especially Java,
// Apache, MySQL/MariaDB, and Docker.
var softwareInventoryPackages = map[string]softwareInventoryPackageSet{
	"acl":            {Debian: []string{"acl"}, RPM: []string{"acl"}, Alpine: []string{"acl"}},
	"apache":         {Debian: []string{"apache2"}, RPM: []string{"httpd"}, Alpine: []string{"apache2"}},
	"openresty":      {Debian: []string{"openresty"}, RPM: []string{"openresty"}, Alpine: []string{"openresty"}},
	"php":            {Debian: []string{"php", "php-fpm"}, RPM: []string{"php", "php-fpm"}, Alpine: []string{"php", "php-fpm"}},
	"java":           {Debian: []string{"default-jre", "openjdk-21-jre", "openjdk-17-jre", "openjdk-11-jre", "openjdk-8-jre"}, RPM: []string{"java-21-openjdk", "java-17-openjdk", "java-11-openjdk", "java-1.8.0-openjdk"}, Alpine: []string{"openjdk21-jre", "openjdk17-jre", "openjdk11-jre", "openjdk8-jre"}},
	"python":         {Debian: []string{"python3"}, RPM: []string{"python3"}, Alpine: []string{"python3"}},
	"nodejs":         {Debian: []string{"nodejs"}, RPM: []string{"nodejs"}, Alpine: []string{"nodejs"}, Binaries: []string{"node"}},
	"nginx":          {Debian: []string{"nginx"}, RPM: []string{"nginx"}, Alpine: []string{"nginx"}},
	"tomcat":         {Debian: []string{"tomcat10", "tomcat9", "tomcat"}, RPM: []string{"tomcat"}, Alpine: []string{"tomcat"}},
	"mysql":          {Debian: []string{"mysql-server", "mysql-community-server", "mariadb-server"}, RPM: []string{"mysql-community-server", "mysql-server", "mariadb-server"}, Alpine: []string{"mysql", "mariadb"}, Binaries: []string{"mysqld", "/usr/local/mysql/bin/mysqld", "/usr/sbin/mysqld"}},
	"mariadb":        {Debian: []string{"mariadb-server"}, RPM: []string{"mariadb-server"}, Alpine: []string{"mariadb"}, Binaries: []string{"mariadbd", "/usr/local/mariadb/bin/mariadbd"}},
	"postgresql":     {Debian: []string{"postgresql"}, RPM: []string{"postgresql-server", "postgresql"}, Alpine: []string{"postgresql"}},
	"mongodb":        {Debian: []string{"mongodb-org", "mongodb"}, RPM: []string{"mongodb-org", "mongodb"}, Alpine: []string{"mongodb"}},
	"redis":          {Debian: []string{"redis-server"}, RPM: []string{"redis"}, Alpine: []string{"redis"}, Binaries: []string{"redis-server", "/usr/local/redis/bin/redis-server"}},
	"memcached":      {Debian: []string{"memcached"}, RPM: []string{"memcached"}, Alpine: []string{"memcached"}},
	"rabbitmq":       {Debian: []string{"rabbitmq-server"}, RPM: []string{"rabbitmq-server"}, Alpine: []string{"rabbitmq-server"}},
	"kafka":          {Debian: []string{"kafka"}, RPM: []string{"kafka"}, Alpine: []string{"kafka"}},
	"zookeeper":      {Debian: []string{"zookeeper"}, RPM: []string{"zookeeper"}, Alpine: []string{"zookeeper"}},
	"elasticsearch":  {Debian: []string{"elasticsearch"}, RPM: []string{"elasticsearch"}, Alpine: []string{"elasticsearch"}},
	"docker":         {Debian: []string{"docker.io", "docker-ce", "docker-ce-cli"}, RPM: []string{"docker-ce", "moby-engine", "docker"}, Alpine: []string{"docker"}},
	"go":             {Debian: []string{"golang"}, RPM: []string{"golang"}, Alpine: []string{"go"}},
	"bun":            {Debian: []string{"bun"}, RPM: []string{"bun"}, Alpine: []string{"bun"}},
	"git":            {Debian: []string{"git"}, RPM: []string{"git"}, Alpine: []string{"git"}},
	"docker-compose": {Debian: []string{"docker-compose-plugin", "docker-compose"}, RPM: []string{"docker-compose-plugin", "docker-compose"}, Alpine: []string{"docker-cli-compose"}},
	"supervisor":     {Debian: []string{"supervisor"}, RPM: []string{"supervisor"}, Alpine: []string{"supervisor"}},
	"pm2":            {Debian: []string{"pm2"}, RPM: []string{"pm2"}, Alpine: []string{"pm2"}},
	"node-exporter":  {Debian: []string{"prometheus-node-exporter"}, RPM: []string{"golang-github-prometheus-node-exporter", "node_exporter"}, Alpine: []string{"node-exporter"}},
	"prometheus":     {Debian: []string{"prometheus"}, RPM: []string{"golang-github-prometheus", "prometheus"}, Alpine: []string{"prometheus"}},
	"grafana":        {Debian: []string{"grafana"}, RPM: []string{"grafana"}, Alpine: []string{"grafana"}},
}

func softwareInventoryScript(packages softwareInventoryPackageSet) string {
	return "if command -v dpkg-query >/dev/null 2>&1; then for pkg in " + strings.Join(packages.Debian, " ") + "; do status=$(dpkg-query -W -f='${db:Status-Abbrev}' -- \"$pkg\" 2>/dev/null) || continue; case \"${status#?}\" in i*) version=$(dpkg-query -W -f='${Version}' -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; } ;; esac; done; elif command -v rpm >/dev/null 2>&1; then for pkg in " + strings.Join(packages.RPM, " ") + "; do version=$(rpm -q --qf '%{VERSION}-%{RELEASE}' -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; elif command -v apk >/dev/null 2>&1; then for pkg in " + strings.Join(packages.Alpine, " ") + "; do version=$(apk info -e -v -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; fi; " + softwareBinaryProbe(packages.Binaries) + "printf 'absent\\t\\n'"
}

// softwareBinaryProbe reports the first runnable binary and the first dotted
// number its --version prints. Names come from the closed catalog above.
func softwareBinaryProbe(binaries []string) string {
	if len(binaries) == 0 {
		return ""
	}
	return "for bin in " + strings.Join(binaries, " ") + "; do path=$(command -v \"$bin\" 2>/dev/null) || continue; version=$(\"$path\" --version 2>/dev/null | grep -o '[0-9][0-9]*\\.[0-9][0-9.]*' | head -n 1); printf 'installed\\t%s\\n' \"$version\"; exit 0; done; "
}

func fixedSoftwarePackageCommand(request protocol.SoftwareRequest) (string, []string, error) {
	if err := validateSoftwareRequest(request); err != nil {
		return "", nil, err
	}
	if request.Operation == "preflight" {
		if request.Version != "system" {
			artifact, err := (software.ArtifactResolver{}).Resolve(context.Background(), request.Software, request.Version)
			if err != nil {
				return "", nil, errSoftwareInvalid
			}
			return "/bin/sh", []string{"-c", software.ArtifactPreflightCommand(artifact)}, nil
		}
		if runtime.GOOS == "windows" {
			return "winget", []string{"--version"}, nil
		}
		return "/bin/sh", []string{"-c", "command -v apt-get >/dev/null 2>&1 || command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1 || command -v apk >/dev/null 2>&1"}, nil
	}
	if runtime.GOOS == "windows" {
		if request.Version != "system" {
			return "", nil, errSoftwareInvalid
		}
		ids := map[string]string{"java": "EclipseAdoptium.Temurin.21.JDK", "python": "Python.Python.3.12", "nodejs": "OpenJS.NodeJS.LTS", "nginx": "nginx.nginx", "openresty": "OpenResty.OpenResty", "mysql": "Oracle.MySQL", "mariadb": "MariaDB.Server", "postgresql": "PostgreSQL.PostgreSQL", "redis": "Redis.Redis", "docker": "Docker.DockerDesktop", "go": "GoLang.Go", "git": "Git.Git", "docker-compose": "Docker.DockerCompose", "grafana": "GrafanaLabs.Grafana"}
		id := ids[strings.TrimSpace(request.Software)]
		if id == "" {
			return "", nil, errSoftwareInvalid
		}
		action := "install"
		if request.Operation == "uninstall" {
			action = "uninstall"
		} else if request.Operation == "upgrade" {
			action = "upgrade"
		}
		return "winget", []string{action, "--id", id, "--exact", "--silent", "--accept-source-agreements", "--accept-package-agreements"}, nil
	}
	packages := map[string]string{"apache": "apache2", "openresty": "openresty", "php": "php", "java": "openjdk", "python": "python3", "nodejs": "nodejs", "nginx": "nginx", "tomcat": "tomcat", "mysql": "mysql-server", "mariadb": "mariadb-server", "postgresql": "postgresql", "mongodb": "mongodb", "redis": "redis-server", "memcached": "memcached", "rabbitmq": "rabbitmq-server", "kafka": "kafka", "zookeeper": "zookeeper", "elasticsearch": "elasticsearch", "docker": "docker.io", "go": "golang", "bun": "bun", "git": "git", "docker-compose": "docker-compose-plugin", "supervisor": "supervisor", "pm2": "pm2", "node-exporter": "golang-github-prometheus-node-exporter", "prometheus": "golang-github-prometheus", "grafana": "grafana"}
	if request.Version != "system" {
		artifact, err := (software.ArtifactResolver{}).Resolve(context.Background(), request.Software, request.Version)
		if err != nil {
			return "", nil, errSoftwareInvalid
		}
		command, err := software.ArtifactCommand(request.Operation, request.Software, request.Version, artifact)
		if err != nil {
			return "", nil, errSoftwareInvalid
		}
		return "/bin/sh", []string{"-c", command}, nil
	}
	name := packages[strings.TrimSpace(request.Software)]
	if name == "" {
		return "", nil, errSoftwareInvalid
	}
	verb := "install"
	if request.Operation == "uninstall" {
		verb = "remove"
	}
	if request.Operation == "upgrade" {
		return "/bin/sh", []string{"-c", hostlimit.Wrap("if command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive apt-get install --only-upgrade -y -- " + name + "; elif command -v dnf >/dev/null 2>&1; then dnf upgrade -y -- " + name + "; elif command -v yum >/dev/null 2>&1; then yum update -y -- " + name + "; elif command -v apk >/dev/null 2>&1; then apk upgrade --no-cache " + name + "; else exit 127; fi")}, nil
	}
	command := "if command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive apt-get " + verb + " -y -- " + name + "; elif command -v dnf >/dev/null 2>&1; then dnf " + verb + " -y -- " + name + "; elif command -v yum >/dev/null 2>&1; then yum " + verb + " -y -- " + name + "; elif command -v apk >/dev/null 2>&1; then apk " + map[string]string{"install": "add --no-cache", "remove": "del"}[verb] + " " + name + "; else exit 127; fi"
	return "/bin/sh", []string{"-c", hostlimit.Wrap(command)}, nil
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
	ids := []string{"apache", "openresty", "php", "java", "python", "nodejs", "nginx", "tomcat", "mysql", "mariadb", "postgresql", "mongodb", "redis", "memcached", "rabbitmq", "kafka", "zookeeper", "elasticsearch", "docker", "go", "bun", "git", "docker-compose", "supervisor", "pm2", "node-exporter", "prometheus", "grafana"}
	parts := make([]string, 0, len(ids)*2)
	for _, operation := range []string{"install", "upgrade", "uninstall"} {
		for _, id := range ids {
			parts = append(parts, softwareHelperBinary+" software-helper "+operation+" "+id+" system")
		}
	}
	parts = append(parts,
		softwareHelperBinary+" software-helper install nginx 1.20.1",
		softwareHelperBinary+" software-helper upgrade nginx 1.20.1",
		softwareHelperBinary+" software-helper uninstall nginx 1.20.1",
	)
	return "server-panel-agent ALL=(root) NOPASSWD: " + strings.Join(parts, ", ") + "\n"
}
