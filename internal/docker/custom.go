package docker

import (
	"errors"
	pathpkg "path"
	"regexp"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// CustomCommandProfile creates an ordinary container the way an operator
// would with `docker run -d`: any image, published ports, environment,
// bind mounts and a restart policy. What stays closed is what turns a
// container into the host: privileged mode, capabilities, devices, host
// namespaces, the Docker socket and bind mounts of system directories.
const CustomCommandProfile = "custom"

var (
	customNamePattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	customPortPattern  = regexp.MustCompile(`^(?:(\d{1,3}(?:\.\d{1,3}){3}):)?(\d{1,5}):(\d{1,5})(?:/(tcp|udp))?$`)
	customEnvKey       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)
	customVolumeName   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	customImagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:@-]{0,254}$`)
	restartPolicies    = map[string]bool{"": true, "no": true, "always": true, "unless-stopped": true, "on-failure": true}
)

// protectedHostPaths may not be bind-mounted, nor any path inside them, nor
// "/" itself. Mounting them would hand the container the host.
var protectedHostPaths = []string{
	"/etc", "/proc", "/sys", "/dev", "/boot", "/root", "/run", "/var/run", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/var/lib/docker", "/var/lib/containerd", "/opt/server-panel", "/var/lib/server-panel", "/etc/server-panel",
}

var ErrCustomCreate = errors.New("docker custom create request is invalid")

func customFail(reason string) error { return errors.New(ErrCustomCreate.Error() + ": " + reason) }

// ValidateCustomCreate checks a custom create request.
func ValidateCustomCreate(request protocol.DockerRequest) error {
	if !request.Confirm {
		return customFail("confirmation is required")
	}
	name := strings.TrimSpace(request.ContainerName)
	if !customNamePattern.MatchString(name) || strings.HasPrefix(strings.ToLower(name), "server-panel") {
		return customFail("container name")
	}
	image := strings.TrimSpace(request.ImageRef)
	if !customImagePattern.MatchString(image) || strings.Contains(image, "..") || strings.Contains(image, "://") {
		return customFail("image")
	}
	if request.CPUMilli != 0 && (request.CPUMilli < 50 || request.CPUMilli > 256000) {
		return customFail("cpu limit")
	}
	if request.MemoryMiB != 0 && (request.MemoryMiB < 16 || request.MemoryMiB > 1<<20) {
		return customFail("memory limit")
	}
	if len(request.Command) > 64 {
		return customFail("command")
	}
	total := 0
	for _, arg := range request.Command {
		total += len(arg)
		if len(arg) > 4096 || strings.ContainsRune(arg, 0) {
			return customFail("command")
		}
	}
	if total > 16384 {
		return customFail("command")
	}
	if len(request.Ports) > 32 {
		return customFail("too many ports")
	}
	for _, port := range request.Ports {
		match := customPortPattern.FindStringSubmatch(strings.TrimSpace(port))
		if match == nil || !validPort(match[2]) || !validPort(match[3]) {
			return customFail("port " + port)
		}
	}
	if len(request.Env) > 128 {
		return customFail("too many environment variables")
	}
	envTotal := 0
	for _, item := range request.Env {
		key, value, ok := strings.Cut(item, "=")
		envTotal += len(item)
		if !ok || !customEnvKey.MatchString(key) || len(value) > 8192 || strings.ContainsAny(value, "\x00\n\r") {
			return customFail("environment variable " + key)
		}
	}
	if envTotal > 65536 {
		return customFail("environment too large")
	}
	if len(request.Binds) > 32 {
		return customFail("too many mounts")
	}
	for _, bind := range request.Binds {
		if _, err := parseCustomBind(bind); err != nil {
			return err
		}
	}
	if !restartPolicies[strings.TrimSpace(request.RestartPolicy)] {
		return customFail("restart policy")
	}
	return nil
}

func validPort(value string) bool {
	port, err := strconv.Atoi(value)
	return err == nil && port >= 1 && port <= 65535
}

type customBind struct{ source, target, mode string }

// parseCustomBind accepts "/host/path:/container/path[:ro|rw]" or
// "volume-name:/container/path[:ro|rw]".
func parseCustomBind(value string) (customBind, error) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return customBind{}, customFail("mount " + value)
	}
	bind := customBind{source: parts[0], target: parts[1], mode: "rw"}
	if len(parts) == 3 {
		bind.mode = parts[2]
	}
	if bind.mode != "rw" && bind.mode != "ro" {
		return customBind{}, customFail("mount mode " + value)
	}
	if !pathpkg.IsAbs(bind.target) || pathpkg.Clean(bind.target) != bind.target || bind.target == "/" || strings.ContainsAny(bind.target, ",\x00") {
		return customBind{}, customFail("mount target " + value)
	}
	if strings.HasPrefix(bind.source, "/") {
		clean := pathpkg.Clean(bind.source)
		if clean != bind.source || clean == "/" || strings.ContainsAny(clean, ",\x00") || ProtectedHostPath(clean) {
			return customBind{}, customFail("host path " + bind.source + " is a system directory and cannot be mounted")
		}
		return bind, nil
	}
	if !customVolumeName.MatchString(bind.source) {
		return customBind{}, customFail("mount source " + value)
	}
	return bind, nil
}

// ProtectedHostPath reports whether a host path is, or lies inside, a system
// directory, or is the Docker socket.
func ProtectedHostPath(clean string) bool {
	if clean == "/" || strings.HasSuffix(clean, "/docker.sock") || strings.HasSuffix(clean, "/containerd.sock") {
		return true
	}
	for _, protected := range protectedHostPaths {
		if clean == protected || strings.HasPrefix(clean, protected+"/") || strings.HasPrefix(protected, clean+"/") {
			return true
		}
	}
	return false
}

// CustomRunArgs is the docker CLI argument list (after "docker") for a
// validated custom create. The container starts right away, like `docker
// run -d`. It carries the panel's labels so it shows as created here.
func CustomRunArgs(request protocol.DockerRequest) []string {
	args := []string{"run", "-d", "--name", strings.TrimSpace(request.ContainerName), "--label", "com.server-panel.managed=true", "--label", "com.server-panel.owner=server-panel", "--label", "com.server-panel.profile=custom"}
	if policy := strings.TrimSpace(request.RestartPolicy); policy != "" {
		args = append(args, "--restart", policy)
	}
	if request.CPUMilli > 0 {
		args = append(args, "--cpus", strconv.FormatFloat(float64(request.CPUMilli)/1000, 'f', 3, 64))
	}
	if request.MemoryMiB > 0 {
		args = append(args, "--memory", strconv.Itoa(request.MemoryMiB)+"m")
	}
	for _, port := range request.Ports {
		args = append(args, "--publish", strings.TrimSpace(port))
	}
	for _, item := range request.Env {
		args = append(args, "--env", item)
	}
	for _, bind := range request.Binds {
		parsed, _ := parseCustomBind(bind)
		args = append(args, "--volume", parsed.source+":"+parsed.target+":"+parsed.mode)
	}
	args = append(args, strings.TrimSpace(request.ImageRef))
	return append(args, request.Command...)
}

// PanelInfrastructureContainer reports containers the panel itself runs on
// (its database and helpers). Lifecycle actions on them are refused so the
// panel cannot stop or delete itself from its own UI.
func PanelInfrastructureContainer(name string, managed bool) bool {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	return !managed && strings.HasPrefix(name, "server-panel")
}
