package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// DaemonConfigPath is the Docker daemon configuration file the registry
// mirror actions edit. Only the "registry-mirrors" key is changed.
const DaemonConfigPath = "/etc/docker/daemon.json"

const (
	MaxRegistryMirrors = 8
	// ImagePullTimeout bounds one image pull through any channel.
	ImagePullTimeout = 10 * time.Minute
	// ComposeActionTimeout covers a stack: several images, then starting it.
	ComposeActionTimeout = 30 * time.Minute
)

// RegistryExecutor is the optional image-pull and registry-mirror seam.
type RegistryExecutor interface {
	PullImage(context.Context, string) (protocol.DockerResponse, error)
	RegistryMirrors(context.Context) (protocol.DockerResponse, error)
	SetRegistryMirrors(context.Context, []string, bool) (protocol.DockerResponse, error)
}

// NormalizeMirrors validates registry mirror URLs: http(s) only, no
// credentials, query or fragment, at most MaxRegistryMirrors, deduplicated.
func NormalizeMirrors(values []string) ([]string, error) {
	if len(values) > MaxRegistryMirrors {
		return nil, fmt.Errorf("%w: at most %d registry mirrors are allowed", ErrInvalid, MaxRegistryMirrors)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		parsed, err := url.Parse(value)
		if err != nil || len(value) > 200 || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || strings.ContainsAny(value, " \t\r\n'\"\\`$;|&<>") {
			return nil, fmt.Errorf("%w: invalid registry mirror %q", ErrInvalid, value)
		}
		normalized := strings.TrimRight(parsed.Scheme+"://"+parsed.Host+parsed.EscapedPath(), "/")
		if !seen[normalized] {
			seen[normalized] = true
			out = append(out, normalized)
		}
	}
	return out, nil
}

// MergeRegistryMirrors returns daemon.json content with registry-mirrors
// replaced and every other key preserved. An empty mirror list removes the key.
func MergeRegistryMirrors(existing []byte, mirrors []string) ([]byte, error) {
	config := map[string]json.RawMessage{}
	if trimmed := bytes.TrimSpace(existing); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &config); err != nil {
			return nil, fmt.Errorf("%w: %s is not valid JSON; fix it before changing mirrors", ErrInvalid, DaemonConfigPath)
		}
	}
	if len(mirrors) == 0 {
		delete(config, "registry-mirrors")
	} else {
		raw, err := json.Marshal(mirrors)
		if err != nil {
			return nil, err
		}
		config["registry-mirrors"] = raw
	}
	content, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(content, '\n'), nil
}

// ConfiguredMirrors reads registry-mirrors from daemon.json content.
func ConfiguredMirrors(content []byte) []string {
	var config struct {
		Mirrors []string `json:"registry-mirrors"`
	}
	if json.Unmarshal(bytes.TrimSpace(content), &config) != nil {
		return []string{}
	}
	if config.Mirrors == nil {
		return []string{}
	}
	return config.Mirrors
}

// ParseActiveMirrors reads `docker info --format '{{json .RegistryConfig.Mirrors}}'`.
func ParseActiveMirrors(output string) []string {
	var mirrors []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") || line == "null" {
			if json.Unmarshal([]byte(line), &mirrors) == nil {
				break
			}
		}
	}
	out := []string{}
	for _, mirror := range mirrors {
		out = append(out, strings.TrimRight(mirror, "/"))
	}
	return out
}

// SameMirrors compares two mirror lists ignoring trailing slashes and order.
func SameMirrors(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[string]int{}
	for _, value := range a {
		set[strings.TrimRight(value, "/")]++
	}
	for _, value := range b {
		key := strings.TrimRight(value, "/")
		if set[key] == 0 {
			return false
		}
		set[key]--
	}
	return true
}

// PullFailurePrefix marks image pull diagnostics that may be shown to the
// operator verbatim (they never contain credentials: mirrors are validated).
const PullFailurePrefix = "image pull failed: "

// PullFailure explains a failed pull. serverVersion is the daemon version
// when known; pre-18.06 daemons cannot read OCI image indexes, and a mirror
// serving one makes the daemon fall back to Docker Hub, which then looks
// like a network failure.
func PullFailure(output, serverVersion string) string {
	message := FriendlyPullError(output)
	if legacyDaemon(serverVersion) && !strings.Contains(message, "OCI") {
		message = "Docker " + strings.TrimSpace(serverVersion) + " cannot read OCI image indexes used by most current images; when a mirror serves one the daemon falls back to Docker Hub and the pull fails. Use an older tag or upgrade Docker (18.06+). " + message
	}
	return PullFailurePrefix + tail(message, 700)
}

func legacyDaemon(version string) bool {
	version = strings.TrimSpace(version)
	if version == "" {
		return false
	}
	var major, minor int
	if _, err := fmt.Sscanf(version, "%d.%d", &major, &minor); err != nil {
		return false
	}
	return major < 18 || major == 18 && minor < 6
}

// FriendlyPullError explains common pull failures, notably old daemons that
// cannot read OCI image indexes published by current images.
func FriendlyPullError(output string) string {
	text := strings.TrimSpace(output)
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "unsupported manifest") || strings.Contains(lower, "mediatype") && strings.Contains(lower, "oci") || strings.Contains(lower, "manifest unknown") && strings.Contains(lower, "oci") || strings.Contains(lower, "distribution.manifest.list.v2") && strings.Contains(lower, "unknown"):
		return "this Docker version cannot read the image's OCI manifest index (Docker 1.13 and other pre-18.06 daemons). Upgrade Docker or pull an older tag published with a Docker v2 schema 2 manifest. Detail: " + tail(text, 300)
	case strings.Contains(lower, "no matching manifest"):
		return "the image has no build for this host's CPU architecture. Detail: " + tail(text, 300)
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "i/o timeout") || strings.Contains(lower, "tls handshake") || strings.Contains(lower, "connection reset") || strings.Contains(lower, "connection refused"):
		return "the registry could not be reached; configure a registry mirror or a proxy for the Docker daemon. Detail: " + tail(text, 300)
	case strings.Contains(lower, "not found") || strings.Contains(lower, "pull access denied") || strings.Contains(lower, "repository does not exist"):
		return "the image or tag does not exist, or the registry requires login. Detail: " + tail(text, 300)
	case strings.Contains(lower, "no space left"):
		return "the host is out of disk space. Detail: " + tail(text, 300)
	}
	if text == "" {
		return "image pull failed"
	}
	return tail(text, 500)
}

func tail(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return "…" + value[len(value)-limit:]
}

// ValidPullReference accepts an image reference for docker pull; a missing
// tag means :latest.
func ValidPullReference(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", ErrInvalid
	}
	last := value[strings.LastIndex(value, "/")+1:]
	if !strings.Contains(last, ":") && !strings.Contains(value, "@sha256:") {
		value += ":latest"
	}
	if !safeManagedImageReference(value) {
		return "", fmt.Errorf("%w: invalid image reference", ErrInvalid)
	}
	return value, nil
}

// registryMirrorsScript reads daemon.json and the daemon's active mirrors.
const registryMirrorsScript = `LC_ALL=C; SUDO=""; [ "$(id -u)" = 0 ] || SUDO="sudo -n"
printf '__CONFIG__\n'; $SUDO cat ` + DaemonConfigPath + ` 2>/dev/null
printf '\n__ACTIVE__\n'; $SUDO docker info --format '{{json .RegistryConfig.Mirrors}}' 2>/dev/null
printf '\n__SYSCONFIG__\n'; grep -h -- '--registry-mirror' /etc/sysconfig/docker /etc/default/docker 2>/dev/null | head -n 1`

// ParseRegistryMirrorsOutput turns registryMirrorsScript output into a response.
func ParseRegistryMirrorsOutput(output string) protocol.DockerResponse {
	config, rest, _ := strings.Cut(strings.ReplaceAll(output, "\r", ""), "__ACTIVE__")
	config = strings.TrimPrefix(strings.TrimSpace(config), "__CONFIG__")
	active, sysconfig, _ := strings.Cut(rest, "__SYSCONFIG__")
	response := protocol.DockerResponse{Success: true, Mirrors: ConfiguredMirrors([]byte(config)), ActiveMirrors: ParseActiveMirrors(active)}
	if strings.TrimSpace(sysconfig) != "" {
		response.Output = "registry mirrors are also passed as daemon flags (/etc/sysconfig/docker); daemon.json mirrors conflict with them"
	}
	response.RestartRequired = !SameMirrors(response.Mirrors, response.ActiveMirrors)
	return response
}

// applyMirrorsScript installs new daemon.json content from stdin with a
// timestamped backup, reloads the daemon (SIGHUP) and optionally restarts it.
func applyMirrorsScript(restart bool) string {
	action := `$SUDO systemctl reload docker 2>/dev/null || $SUDO kill -HUP $(pidof dockerd dockerd-current 2>/dev/null) 2>/dev/null || true`
	if restart {
		action = `$SUDO systemctl restart docker`
	}
	return `LC_ALL=C; set -e; SUDO=""; [ "$(id -u)" = 0 ] || SUDO="sudo -n"
tmp=$(mktemp); trap 'rm -f "$tmp"' EXIT; cat > "$tmp"
$SUDO mkdir -p /etc/docker
if [ -f ` + DaemonConfigPath + ` ]; then $SUDO cp -p ` + DaemonConfigPath + ` ` + DaemonConfigPath + `.panel-$(date +%Y%m%d%H%M%S).bak; fi
$SUDO install -m 0644 "$tmp" ` + DaemonConfigPath + `
` + action + `
sleep 2
for i in 1 2 3 4 5 6 7 8 9 10; do $SUDO docker info >/dev/null 2>&1 && break; sleep 2; done`
}

// ErrDaemonConfig marks a daemon.json that cannot be merged safely.
var ErrDaemonConfig = errors.New("docker daemon configuration is invalid")

// SSH implementations. A root-owned broker, when installed, handles these
// first; otherwise the SSH identity's own privileges (root or sudo -n) apply.

func (e *SSHDockerExecutor) PullImage(ctx context.Context, ref string) (protocol.DockerResponse, error) {
	ref, err := ValidPullReference(ref)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "image_pull", ImageRef: ref, Confirm: true}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	client, err := e.connect(ctx)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	defer client.Close()
	output, err := client.RunInputWithTimeout(ctx, `SUDO=""; [ "$(id -u)" = 0 ] || docker info >/dev/null 2>&1 || SUDO="sudo -n"; $SUDO docker pull `+shellQuote(ref)+` 2>&1`, nil, ImagePullTimeout)
	if err != nil {
		version, _ := client.Run(ctx, `SUDO=""; [ "$(id -u)" = 0 ] || docker info >/dev/null 2>&1 || SUDO="sudo -n"; $SUDO docker version --format '{{.Server.Version}}' 2>/dev/null`)
		failure := PullFailure(output, version)
		return protocol.DockerResponse{Error: failure}, errors.New(failure)
	}
	return protocol.DockerResponse{Success: true, Output: boundOutput(output)}, nil
}

func (e *SSHDockerExecutor) RegistryMirrors(ctx context.Context) (protocol.DockerResponse, error) {
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "registry_mirrors"}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	output, err := e.run(ctx, registryMirrorsScript)
	if err != nil && strings.TrimSpace(output) == "" {
		return protocol.DockerResponse{}, err
	}
	return ParseRegistryMirrorsOutput(output), nil
}

func (e *SSHDockerExecutor) SetRegistryMirrors(ctx context.Context, mirrors []string, restart bool) (protocol.DockerResponse, error) {
	mirrors, err := NormalizeMirrors(mirrors)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	if response, handled, brokerErr := e.brokerRequest(ctx, protocol.DockerRequest{Action: "registry_mirrors_set", Mirrors: mirrors, Restart: restart, Confirm: true}); handled {
		return response, brokerErr
	} else if brokerErr != nil {
		return protocol.DockerResponse{}, brokerErr
	}
	client, err := e.connect(ctx)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	defer client.Close()
	current, err := client.Run(ctx, `SUDO=""; [ "$(id -u)" = 0 ] || SUDO="sudo -n"; if [ -f `+DaemonConfigPath+` ]; then $SUDO cat `+DaemonConfigPath+`; fi`)
	if err != nil {
		return protocol.DockerResponse{}, fmt.Errorf("read %s: %w", DaemonConfigPath, err)
	}
	content, err := MergeRegistryMirrors([]byte(current), mirrors)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	if output, err := client.RunInputWithTimeout(ctx, applyMirrorsScript(restart), content, 2*time.Minute); err != nil {
		return protocol.DockerResponse{}, fmt.Errorf("apply registry mirrors: %s", tail(strings.TrimSpace(output), 400))
	}
	output, err := client.Run(ctx, registryMirrorsScript)
	if err != nil && strings.TrimSpace(output) == "" {
		return protocol.DockerResponse{}, err
	}
	return ParseRegistryMirrorsOutput(output), nil
}

func (e *SSHDockerExecutor) connect(ctx context.Context) (interface {
	Run(context.Context, string) (string, error)
	RunInputWithTimeout(context.Context, string, []byte, time.Duration) (string, error)
	Close() error
}, error) {
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return nil, ErrSSHUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, e.User, e.HostID)
	if err != nil {
		return nil, err
	}
	return e.SSH.Connect(ctx, connection, e.HostKey)
}

// Agent implementations go through the Agent to the root-owned broker.

func (e *AgentDockerExecutor) PullImage(ctx context.Context, ref string) (protocol.DockerResponse, error) {
	ref, err := ValidPullReference(ref)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return e.request(ctx, protocol.DockerRequest{Action: "image_pull", ImageRef: ref, Confirm: true})
}

func (e *AgentDockerExecutor) RegistryMirrors(ctx context.Context) (protocol.DockerResponse, error) {
	return e.request(ctx, protocol.DockerRequest{Action: "registry_mirrors"})
}

func (e *AgentDockerExecutor) SetRegistryMirrors(ctx context.Context, mirrors []string, restart bool) (protocol.DockerResponse, error) {
	mirrors, err := NormalizeMirrors(mirrors)
	if err != nil {
		return protocol.DockerResponse{}, err
	}
	return e.request(ctx, protocol.DockerRequest{Action: "registry_mirrors_set", Mirrors: mirrors, Restart: restart, Confirm: true})
}

var _ RegistryExecutor = (*SSHDockerExecutor)(nil)
var _ RegistryExecutor = (*AgentDockerExecutor)(nil)

// RegistryActionTimeout is the time budget of the long-running registry
// actions; zero means the caller's default.
func RegistryActionTimeout(action string) time.Duration {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "image_pull":
		return ImagePullTimeout
	case "container_update":
		// A pull, then stopping, recreating and watching the container.
		return ImagePullTimeout + 2*time.Minute
	case "registry_mirrors_set", "image_updates":
		return 3 * time.Minute
	case "create", "compose_up", "compose_pull", "compose_restart":
		// These pull images, as slowly as the network and the image size make them.
		return ComposeActionTimeout
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(action)), "project_") {
		return ComposeActionTimeout
	}
	return 0
}
