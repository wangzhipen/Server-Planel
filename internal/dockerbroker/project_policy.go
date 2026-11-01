package dockerbroker

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/goccy/go-yaml"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Project policy approves images, not host privilege. Every project retains a
// hard resource ceiling and cannot request host namespaces, devices or mounts.
type ProjectPolicy struct {
	Images    []string `json:"images"`
	PortMin   int      `json:"portMin"`
	PortMax   int      `json:"portMax"`
	CPUMilli  int      `json:"cpuMilli"`
	MemoryMiB int      `json:"memoryMiB"`
}

func DefaultProjectPolicy() ProjectPolicy {
	return ProjectPolicy{Images: []string{"alpine:3.20", "busybox:1.36"}, PortMin: 10240, PortMax: 60000, CPUMilli: 500, MemoryMiB: 256}
}

var imageRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,254}$`)
var projectPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func (p ProjectPolicy) Validate() error {
	if len(p.Images) < 1 || len(p.Images) > 32 || p.PortMin < 1024 || p.PortMax > 65535 || p.PortMax < p.PortMin || p.CPUMilli < 50 || p.CPUMilli > 2000 || p.MemoryMiB < 32 || p.MemoryMiB > 1024 {
		return ErrDenied
	}
	seen := map[string]bool{}
	for _, image := range p.Images {
		if !imageRefPattern.MatchString(image) || seen[image] || strings.Contains(image, "..") || (!strings.Contains(image, ":") && !strings.Contains(image, "@sha256:")) {
			return ErrDenied
		}
		seen[image] = true
	}
	return nil
}
func DecodeProjectPolicy(data string) (ProjectPolicy, error) {
	var p ProjectPolicy
	d := json.NewDecoder(strings.NewReader(data))
	d.DisallowUnknownFields()
	if len(data) > 8192 || d.Decode(&p) != nil || p.Validate() != nil {
		return p, ErrDenied
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return p, ErrDenied
	}
	return p, nil
}
func ProjectRuntimeName(owner, name string) (string, error) {
	if len(owner) < 1 || len(owner) > 128 || !projectPattern.MatchString(name) {
		return "", ErrDenied
	}
	sum := sha256.Sum256([]byte(owner))
	return "sp-" + hex.EncodeToString(sum[:])[:12] + "-" + name, nil
}
func ValidateProjectEnvelope(r protocol.DockerRequest) error {
	switch r.Action {
	case "project_policy_get":
		return nil
	case "project_policy_set":
		if !r.Confirm {
			return ErrDenied
		}
		_, err := DecodeProjectPolicy(r.BrokerPolicy)
		return err
	case "project_save", "project_read", "project_exists", "project_validate", "project_up", "project_ps", "project_logs", "project_stop", "project_restart", "project_down", "project_delete", "project_uninstall":
		if _, err := ProjectRuntimeName(r.ProjectOwner, r.ProjectName); err != nil {
			return err
		}
		if r.ComposeFile != "" {
			return ErrDenied
		}
		if (r.Action == "project_save" || r.Action == "project_up" || r.Action == "project_stop" || r.Action == "project_restart" || r.Action == "project_down" || r.Action == "project_delete" || r.Action == "project_uninstall") && !r.Confirm {
			return ErrDenied
		}
		if r.DeleteData && r.Action != "project_uninstall" {
			return ErrDenied
		}
		if len(r.ComposeContent) > 32768 || len(r.ProjectFiles) > 16 {
			return ErrDenied
		}
		return nil
	default:
		return ErrDenied
	}
}

// CanonicalizeProject removes caller ownership declarations, pins all runtime
// boundaries and rewrites the only supported mount to the protected project
// data directory. It never evaluates Compose substitutions or shell text.
func CanonicalizeProject(data []byte, runtimeName, directory string, p ProjectPolicy) ([]byte, error) {
	return canonicalizeProjectWithFiles(data, runtimeName, directory, directory+"/files", p)
}

var projectEnvironmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// projectDenialMessage names the rule a Compose file broke. The wording is on
// the panel's allow-list of broker messages.
func projectDenialMessage(err error) string {
	text := err.Error()
	switch {
	case strings.Contains(text, "image is not approved"):
		return "The image is not on this host's approved list"
	case strings.Contains(text, "resource limit"):
		return "Each service must set cpus and mem_limit within this host's limits"
	case strings.Contains(text, "published port"):
		return "Published ports must name the address, like 127.0.0.1:18080:80, and stay within this host's allowed range"
	case strings.Contains(text, "unsupported field"):
		return "The Compose file uses a field the panel does not allow"
	}
	return "Project configuration exceeds the approved image, resource, port or mount policy"
}

func canonicalizeProjectWithFiles(data []byte, runtimeName, directory, filesDirectory string, p ProjectPolicy) ([]byte, error) {
	if len(data) < 1 || len(data) > 32768 || p.Validate() != nil {
		return nil, ErrDenied
	}
	var doc map[string]any
	if yaml.Unmarshal(data, &doc) != nil {
		return nil, ErrDenied
	}
	for key := range doc {
		if key != "services" && key != "name" {
			return nil, fmt.Errorf("unsupported field: %w", ErrDenied)
		}
	}
	services, ok := composeMap(doc["services"])
	if !ok || len(services) == 0 || len(services) > 4 {
		return nil, ErrDenied
	}
	approved := map[string]bool{}
	for _, im := range p.Images {
		approved[im] = true
	}
	usedPorts := map[int]bool{}
	var totalCPU, totalMem int
	for name, value := range services {
		if !composeServicePattern.MatchString(name) {
			return nil, ErrDenied
		}
		service, ok := composeMap(value)
		if !ok {
			return nil, ErrDenied
		}
		for key := range service {
			switch key {
			case "image", "command", "ports", "volumes", "tmpfs", "cpus", "mem_limit", "pids_limit", "read_only", "restart", "user", "environment":
			default:
				return nil, fmt.Errorf("unsupported field: %w", ErrDenied)
			}
		}
		image, ok := service["image"].(string)
		if !ok || !approved[image] {
			return nil, fmt.Errorf("image is not approved: %w", ErrDenied)
		}
		nginxReadOnlyTmpfsProfile := false
		if value, exists := service["tmpfs"]; exists {
			// Nginx's read-only-root profile needs only its runtime PID directory
			// and bounded cache directory writable. Keep both exact, small, and
			// image-scoped; do not turn tmpfs into a general-purpose escape hatch.
			list, ok := value.([]any)
			if image != "public.ecr.aws/nginx/nginx:1.27.1" || !ok || len(list) != 2 ||
				list[0] != "/run:rw,nosuid,nodev,noexec,size=1m" ||
				list[1] != "/var/cache/nginx:rw,nosuid,nodev,noexec,size=16m" {
				return nil, fmt.Errorf("unsupported project tmpfs profile: %w", ErrDenied)
			}
			service["tmpfs"] = []any{
				"/run:rw,nosuid,nodev,noexec,size=1m",
				"/var/cache/nginx:rw,nosuid,nodev,noexec,size=16m",
			}
			nginxReadOnlyTmpfsProfile = true
		}
		cpu, ok := composeNumber(service["cpus"])
		if !ok || cpu < 0.05 || cpu > float64(p.CPUMilli)/1000 {
			return nil, fmt.Errorf("resource limit: %w", ErrDenied)
		}
		totalCPU += int(cpu*1000 + 0.5)
		mem, ok := composeMemoryMiB(service["mem_limit"])
		if !ok || mem < 32 || mem > p.MemoryMiB {
			return nil, fmt.Errorf("resource limit: %w", ErrDenied)
		}
		totalMem += mem
		if value, exists := service["environment"]; exists {
			entries, ok := composeMap(value)
			if !ok || len(entries) > 64 {
				return nil, fmt.Errorf("invalid project environment: %w", ErrDenied)
			}
			literal := make(map[string]any, len(entries))
			total := 0
			for key, value := range entries {
				text, ok := value.(string)
				if !ok || !projectEnvironmentName.MatchString(key) || len(text) > 4096 || strings.ContainsAny(text, "\x00\r\n") {
					return nil, fmt.Errorf("invalid project environment: %w", ErrDenied)
				}
				total += len(key) + len(text)
				if total > 16384 {
					return nil, fmt.Errorf("project environment exceeds size limit: %w", ErrDenied)
				}
				// Compose evaluates values using its own host environment. Escape
				// every dollar so the container receives only the submitted literal.
				literal[key] = strings.ReplaceAll(text, "$", "$$")
			}
			service["environment"] = literal
		}
		if command, exists := service["command"]; exists {
			raw, err := json.Marshal(command)
			if err != nil || len(raw) > 2048 || strings.Contains(string(raw), "$") {
				return nil, ErrDenied
			}
			switch c := command.(type) {
			case string:
				if strings.ContainsAny(c, "\x00\r") {
					return nil, ErrDenied
				}
			case []any:
				for _, v := range c {
					if _, ok := v.(string); !ok {
						return nil, ErrDenied
					}
				}
			default:
				return nil, ErrDenied
			}
		}
		if user, exists := service["user"]; exists {
			identity, ok := user.(string)
			if !ok || !regexp.MustCompile(`^[1-9][0-9]{0,5}:[1-9][0-9]{0,5}$`).MatchString(identity) {
				return nil, ErrDenied
			}
		}
		if ports, exists := service["ports"]; exists {
			list, ok := ports.([]any)
			if !ok || len(list) > 4 {
				return nil, ErrDenied
			}
			for _, v := range list {
				port, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf("published port: %w", ErrDenied)
				}
				parts := strings.Split(port, ":")
				if len(parts) != 3 || (parts[0] != "127.0.0.1" && parts[0] != "0.0.0.0") {
					return nil, fmt.Errorf("published port: %w", ErrDenied)
				}
				host, e := strconv.Atoi(parts[1])
				guest, e2 := strconv.Atoi(parts[2])
				if e != nil || e2 != nil || host < p.PortMin || host > p.PortMax || guest < 1 || guest > 65535 || usedPorts[host] {
					return nil, fmt.Errorf("published port: %w", ErrDenied)
				}
				usedPorts[host] = true
			}
		}
		if volumes, exists := service["volumes"]; exists {
			list, ok := volumes.([]any)
			if !ok || len(list) < 1 || len(list) > 2 {
				return nil, ErrDenied
			}
			normalized := make([]any, 0, len(list))
			targets := map[string]bool{}
			for _, value := range list {
				mount, ok := value.(string)
				if !ok {
					return nil, ErrDenied
				}
				parts := strings.Split(mount, ":")
				if len(parts) < 2 || len(parts) > 3 || (parts[0] != "./data" && parts[0] != "./files") || !regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9/_.-]{0,127}$`).MatchString(parts[1]) || (strings.Contains(parts[1], "..") || path.Clean(parts[1]) != parts[1]) || (len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw") || targets[parts[1]] {
					return nil, ErrDenied
				}
				targets[parts[1]] = true
				if parts[1] == "/proc" || strings.HasPrefix(parts[1], "/proc/") || parts[1] == "/sys" || strings.HasPrefix(parts[1], "/sys/") || parts[1] == "/dev" || strings.HasPrefix(parts[1], "/dev/") {
					return nil, ErrDenied
				}
				if parts[0] == "./files" {
					if len(parts) != 3 || parts[2] != "ro" {
						return nil, ErrDenied
					}
					parts[0] = filesDirectory
				} else {
					parts[0] = directory + "/data"
				}
				normalized = append(normalized, strings.Join(parts, ":"))
			}
			service["volumes"] = normalized

		}
		restart, exists := service["restart"]
		if exists && restart != "no" && restart != "unless-stopped" {
			return nil, ErrDenied
		}
		service["labels"] = map[string]any{ManagedLabel: ManagedValue, OwnerLabel: OwnerValue, "com.server-panel.project": runtimeName}
		service["cap_drop"] = []any{"ALL"}
		if nginxReadOnlyTmpfsProfile {
			// The official Nginx master prepares the bounded cache as worker UID
			// 101, then drops workers to GID and UID 101. Keep the root filesystem
			// read-only, retain the full capability drop, and restore only the
			// capabilities required by this exact image-scoped profile.
			service["cap_add"] = []any{"CHOWN", "SETGID", "SETUID"}
		}
		// Use the Engine spelling supported by both older and current daemons.
		// Adding :true is rejected by Docker 1.13 even though the restriction
		// itself is available; keep it enforced rather than dropping the option.
		service["security_opt"] = []any{"no-new-privileges"}
		service["pids_limit"] = 128
		if _, ok := service["read_only"]; !ok {
			service["read_only"] = true
		} else if readOnly, ok := service["read_only"].(bool); !ok || !readOnly {
			return nil, ErrDenied
		}
	}
	if totalCPU > p.CPUMilli || totalMem > p.MemoryMiB {
		return nil, fmt.Errorf("project total resources exceed policy: %w", ErrDenied)
	}
	doc["name"] = runtimeName
	return json.Marshal(doc)
}
