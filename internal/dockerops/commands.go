// Package dockerops adds Docker management the Agent protocol does not
// carry: volumes, network attachment, live resource limits, a cleanup
// wizard, the event stream and browsing files inside containers. It runs
// the docker CLI through the panel's host command channel, so it needs no
// Agent upgrade; it works on Linux hosts only.
package dockerops

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalid     = errors.New("invalid docker request")
	ErrUnsupported = errors.New("this needs a Linux host with Docker")
)

var quote = shellquote.Quote

// prelude picks plain docker, or sudo when the account is not in the
// docker group.
const prelude = `D=docker; if [ "$(id -u)" != 0 ] && ! docker info >/dev/null 2>&1; then D="sudo -n docker"; fi; command -v docker >/dev/null 2>&1 || { echo 'docker is not installed' >&2; exit 127; }; `

var (
	namePattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	containerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	driverPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:/-]{0,63}$`)
	restartPattern   = regexp.MustCompile(`^(no|always|unless-stopped|on-failure(:[0-9]{1,3})?)$`)
)

func checkName(kind, value string, pattern *regexp.Regexp) error {
	if !pattern.MatchString(value) {
		return fmt.Errorf("%w: %s %q", ErrInvalid, kind, value)
	}
	return nil
}

// Volume is a Docker volume and the containers that mount it.
type Volume struct {
	Name       string   `json:"name"`
	Driver     string   `json:"driver"`
	Mountpoint string   `json:"mountpoint"`
	CreatedAt  string   `json:"createdAt"`
	Size       string   `json:"size"`
	UsedBy     []string `json:"usedBy"`
}

// VolumesCommand prints one JSON line per volume after "SPVOL", the
// containers using each after "SPUSE", and sizes after "SPDF".
func VolumesCommand() string {
	return prelude + `$D volume ls -q | while IFS= read -r v; do printf 'SPVOL '; $D volume inspect --format '{{json .}}' "$v"; done; ` +
		`$D ps -a --format '{{.Names}}|{{.Mounts}}' | sed 's/^/SPUSE /'; ` +
		`$D system df -v --format '{{range .Volumes}}SPDF {{.Name}} {{.Size}}{{"\n"}}{{end}}' 2>/dev/null; true`
}

func ParseVolumes(output string) []Volume {
	volumes := []Volume{}
	index := map[string]int{}
	usage := map[string][]string{}
	sizes := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "SPVOL "):
			var raw struct {
				Name, Driver, Mountpoint, CreatedAt string
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "SPVOL ")), &raw) == nil && raw.Name != "" {
				index[raw.Name] = len(volumes)
				volumes = append(volumes, Volume{Name: raw.Name, Driver: raw.Driver, Mountpoint: raw.Mountpoint, CreatedAt: raw.CreatedAt, UsedBy: []string{}})
			}
		case strings.HasPrefix(line, "SPUSE "):
			name, mounts, ok := strings.Cut(strings.TrimPrefix(line, "SPUSE "), "|")
			if !ok {
				continue
			}
			for _, mount := range strings.Split(mounts, ",") {
				if mount = strings.TrimSpace(mount); mount != "" {
					usage[mount] = append(usage[mount], name)
				}
			}
		case strings.HasPrefix(line, "SPDF "):
			fields := strings.Fields(strings.TrimPrefix(line, "SPDF "))
			if len(fields) == 2 {
				sizes[fields[0]] = fields[1]
			}
		}
	}
	for name, at := range index {
		volumes[at].Size = sizes[name]
		if users := usage[name]; len(users) > 0 {
			volumes[at].UsedBy = users
		} else if len(name) > 12 {
			// docker ps shortens long anonymous volume names.
			for mount, users := range usage {
				if strings.HasSuffix(mount, "…") && strings.HasPrefix(name, strings.TrimSuffix(mount, "…")) {
					volumes[at].UsedBy = append(volumes[at].UsedBy, users...)
				}
			}
		}
	}
	return volumes
}

func VolumeCreateCommand(name, driver string) (string, error) {
	if err := checkName("volume", name, namePattern); err != nil {
		return "", err
	}
	if driver == "" {
		driver = "local"
	}
	if err := checkName("driver", driver, driverPattern); err != nil {
		return "", err
	}
	return prelude + "$D volume create --driver " + quote(driver) + " " + quote(name), nil
}

func VolumeRemoveCommand(name string) (string, error) {
	if err := checkName("volume", name, namePattern); err != nil {
		return "", err
	}
	return prelude + "$D volume rm -- " + quote(name), nil
}

// NetworkAttachCommand connects or disconnects a container.
func NetworkAttachCommand(connect bool, network, container string) (string, error) {
	if err := checkName("network", network, namePattern); err != nil {
		return "", err
	}
	if err := checkName("container", container, containerPattern); err != nil {
		return "", err
	}
	verb := "disconnect"
	if connect {
		verb = "connect"
	}
	return prelude + "$D network " + verb + " -- " + quote(network) + " " + quote(container), nil
}

// Limits are the settings docker update changes on a running container.
type Limits struct {
	CPUs          float64 `json:"cpus"`      // 0 leaves it, -1 removes the limit
	MemoryMiB     int     `json:"memoryMiB"` // 0 leaves it; Docker cannot drop a memory limit
	RestartPolicy string  `json:"restartPolicy"`
}

func UpdateCommand(container string, limits Limits) (string, error) {
	if err := checkName("container", container, containerPattern); err != nil {
		return "", err
	}
	args := []string{}
	switch {
	case limits.CPUs == -1:
		args = append(args, "--cpus 0")
	case limits.CPUs > 0 && limits.CPUs <= 256:
		args = append(args, "--cpus "+strconv.FormatFloat(limits.CPUs, 'f', -1, 64))
	case limits.CPUs != 0:
		return "", fmt.Errorf("%w: cpus", ErrInvalid)
	}
	switch {
	case limits.MemoryMiB >= 6 && limits.MemoryMiB <= 4<<20:
		value := strconv.Itoa(limits.MemoryMiB) + "m"
		args = append(args, "--memory "+value+" --memory-swap "+strconv.Itoa(limits.MemoryMiB*2)+"m")
	case limits.MemoryMiB != 0:
		return "", fmt.Errorf("%w: memory must be at least 6 MiB", ErrInvalid)
	}
	if limits.RestartPolicy != "" {
		if !restartPattern.MatchString(limits.RestartPolicy) {
			return "", fmt.Errorf("%w: restart policy", ErrInvalid)
		}
		args = append(args, "--restart "+limits.RestartPolicy)
	}
	if len(args) == 0 {
		return "", fmt.Errorf("%w: nothing to change", ErrInvalid)
	}
	return prelude + "$D update " + strings.Join(args, " ") + " -- " + quote(container), nil
}

// LimitsCommand prints a container's current limits.
func LimitsCommand(container string) (string, error) {
	if err := checkName("container", container, containerPattern); err != nil {
		return "", err
	}
	return prelude + `$D inspect --format '{{.HostConfig.NanoCpus}} {{.HostConfig.Memory}} {{.HostConfig.RestartPolicy.Name}} {{.HostConfig.RestartPolicy.MaximumRetryCount}}' -- ` + quote(container), nil
}

func ParseLimits(output string) (Limits, error) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	// The restart policy name is empty for "no", so split on single spaces.
	fields := strings.Split(strings.TrimSpace(lines[len(lines)-1]), " ")
	if len(fields) != 4 {
		return Limits{}, errors.New("cannot read the container settings")
	}
	nano, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return Limits{}, errors.New("cannot read the container settings")
	}
	memory, _ := strconv.ParseInt(fields[1], 10, 64)
	policy := fields[2]
	if policy == "" {
		policy = "no"
	}
	if policy == "on-failure" && fields[3] != "0" {
		policy += ":" + fields[3]
	}
	return Limits{CPUs: float64(nano) / 1e9, MemoryMiB: int(memory >> 20), RestartPolicy: policy}, nil
}

// Cleanup is what the cleanup wizard can free.
type Cleanup struct {
	Usage      []DiskUsage `json:"usage"`
	Images     []Item      `json:"images"`
	Containers []Item      `json:"containers"`
	Volumes    []Item      `json:"volumes"`
}

type DiskUsage struct {
	Type        string `json:"type"`
	Total       string `json:"total"`
	Active      string `json:"active"`
	Size        string `json:"size"`
	Reclaimable string `json:"reclaimable"`
}

type Item struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   string `json:"size,omitempty"`
	Status string `json:"status,omitempty"`
}

func CleanupPreviewCommand() string {
	return prelude + `$D system df --format 'SPDF {{json .}}'; ` +
		`$D images -f dangling=true --format 'SPIMG {{.ID}}|{{.Repository}}:{{.Tag}}|{{.Size}}|{{.CreatedSince}}'; ` +
		`$D ps -a -f status=exited -f status=created -f status=dead --format 'SPCTR {{.ID}}|{{.Names}}|{{.Size}}|{{.Status}}'; ` +
		`$D volume ls -q -f dangling=true | sed 's/^/SPVOLD /'; true`
}

func ParseCleanup(output string) Cleanup {
	out := Cleanup{Usage: []DiskUsage{}, Images: []Item{}, Containers: []Item{}, Volumes: []Item{}}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "SPDF "):
			var raw struct{ Type, TotalCount, Active, Size, Reclaimable string }
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "SPDF ")), &raw) == nil {
				out.Usage = append(out.Usage, DiskUsage{Type: raw.Type, Total: raw.TotalCount, Active: raw.Active, Size: raw.Size, Reclaimable: raw.Reclaimable})
			}
		case strings.HasPrefix(line, "SPIMG "):
			parts := strings.SplitN(strings.TrimPrefix(line, "SPIMG "), "|", 4)
			if len(parts) == 4 {
				out.Images = append(out.Images, Item{ID: parts[0], Name: parts[1], Size: parts[2], Status: parts[3]})
			}
		case strings.HasPrefix(line, "SPCTR "):
			parts := strings.SplitN(strings.TrimPrefix(line, "SPCTR "), "|", 4)
			if len(parts) == 4 {
				out.Containers = append(out.Containers, Item{ID: parts[0], Name: parts[1], Size: parts[2], Status: parts[3]})
			}
		case strings.HasPrefix(line, "SPVOLD "):
			name := strings.TrimSpace(strings.TrimPrefix(line, "SPVOLD "))
			out.Volumes = append(out.Volumes, Item{ID: name, Name: name})
		}
	}
	return out
}

// PruneCommand frees the chosen kinds: containers (stopped), images
// (dangling, or every unused one with allImages), volumes (unused) and
// cache (build cache).
func PruneCommand(kinds []string, allImages bool) (string, error) {
	parts := []string{}
	seen := map[string]bool{}
	for _, kind := range kinds {
		if seen[kind] {
			continue
		}
		seen[kind] = true
		switch kind {
		case "containers":
			parts = append(parts, `echo "== containers"; $D container prune -f`)
		case "images":
			flag := ""
			if allImages {
				flag = " -a"
			}
			parts = append(parts, `echo "== images"; $D image prune -f`+flag)
		case "volumes":
			// Docker 23+ prunes only anonymous volumes unless -a is given;
			// older releases reject -a. Try both.
			parts = append(parts, `echo "== volumes"; $D volume prune -f -a 2>/dev/null || $D volume prune -f`)
		case "cache":
			parts = append(parts, `echo "== cache"; $D builder prune -f`)
		default:
			return "", fmt.Errorf("%w: cleanup kind %q", ErrInvalid, kind)
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("%w: pick what to clean", ErrInvalid)
	}
	return prelude + strings.Join(parts, "; "), nil
}

var reclaimedPattern = regexp.MustCompile(`(?i)total reclaimed space:\s*([0-9.]+\s*[kmgt]?i?b)`)

// Reclaimed sums the space each prune reported.
func Reclaimed(output string) []string {
	out := []string{}
	for _, match := range reclaimedPattern.FindAllStringSubmatch(output, -1) {
		out = append(out, match[1])
	}
	return out
}

// Event is one Docker engine event.
type Event struct {
	Time   time.Time         `json:"time"`
	Type   string            `json:"type"`
	Action string            `json:"action"`
	Name   string            `json:"name"`
	ID     string            `json:"id"`
	Attrs  map[string]string `json:"attrs,omitempty"`
}

const maxEvents = 500

func EventsCommand(since, until time.Time) string {
	return prelude + fmt.Sprintf(`$D events --since %d --until %d --format '{{json .}}' | tail -n %d`, since.Unix(), until.Unix(), maxEvents)
}

func ParseEvents(output string) []Event {
	events := []Event{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var raw struct {
			Type     string `json:"Type"`
			Action   string `json:"Action"`
			TimeNano int64  `json:"timeNano"`
			Actor    struct {
				ID         string            `json:"ID"`
				Attributes map[string]string `json:"Attributes"`
			} `json:"Actor"`
		}
		if json.Unmarshal([]byte(line), &raw) != nil || raw.Action == "" {
			continue
		}
		// exec_start: bash ... carries the command after the colon.
		action, _, _ := strings.Cut(raw.Action, ":")
		event := Event{Time: time.Unix(0, raw.TimeNano).UTC(), Type: raw.Type, Action: strings.TrimSpace(action), ID: raw.Actor.ID, Attrs: map[string]string{}}
		event.Name = raw.Actor.Attributes["name"]
		for _, key := range []string{"image", "exitCode", "signal", "container", "driver", "type"} {
			if value := raw.Actor.Attributes[key]; value != "" {
				event.Attrs[key] = value
			}
		}
		if event.Name == "" && len(event.ID) > 12 && raw.Type != "image" {
			event.Name = event.ID[:12]
		} else if event.Name == "" {
			event.Name = event.ID
		}
		events = append(events, event)
	}
	return events
}

// ContainerEntry is a path inside a container.
type ContainerEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Dir      bool   `json:"dir"`
	Link     string `json:"link,omitempty"`
	Size     int64  `json:"size"`
	Mode     string `json:"mode"`
	Owner    string `json:"owner"`
	Modified string `json:"modified"`
}

func cleanContainerPath(value string) (string, error) {
	if value == "" {
		value = "/"
	}
	if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\x00\r\n") || len(value) > 2048 {
		return "", fmt.Errorf("%w: path %q", ErrInvalid, value)
	}
	return path.Clean(value), nil
}

// ListCommand lists a folder inside a container with the image's own ls
// (GNU or BusyBox print the same long format).
func ListCommand(container, dir string) (string, string, error) {
	if err := checkName("container", container, containerPattern); err != nil {
		return "", "", err
	}
	dir, err := cleanContainerPath(dir)
	if err != nil {
		return "", "", err
	}
	return prelude + "$D exec " + quote(container) + " ls -lA -- " + quote(dir+"/"), dir, nil
}

var lsLine = regexp.MustCompile(`^([bcdlps-][rwxsStT-]{9}[.+@]?)\s+\d+\s+(\S+)\s+(\S+)\s+(\d+)(?:,\s*\d+)?\s+(\w{3}\s+\d{1,2}\s+(?:\d{4}|\d{1,2}:\d{2}))\s(.+)$`)

func ParseList(dir, output string) []ContainerEntry {
	entries := []ContainerEntry{}
	for _, line := range strings.Split(output, "\n") {
		match := lsLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if match == nil {
			continue
		}
		name := match[6]
		link := ""
		if match[1][0] == 'l' {
			if before, after, ok := strings.Cut(name, " -> "); ok {
				name, link = before, after
			}
		}
		if name == "." || name == ".." {
			continue
		}
		size, _ := strconv.ParseInt(match[4], 10, 64)
		entries = append(entries, ContainerEntry{Name: name, Path: path.Join(dir, name), Dir: match[1][0] == 'd', Link: link, Size: size, Mode: match[1][:10], Owner: match[2] + ":" + match[3], Modified: strings.Join(strings.Fields(match[5]), " ")})
	}
	return entries
}

// MaxReadBytes is how much of a file the container viewer shows.
const MaxReadBytes = 256 << 10

func ReadCommand(container, file string) (string, error) {
	if err := checkName("container", container, containerPattern); err != nil {
		return "", err
	}
	file, err := cleanContainerPath(file)
	if err != nil || file == "/" {
		return "", fmt.Errorf("%w: file", ErrInvalid)
	}
	return prelude + "$D exec " + quote(container) + " head -c " + strconv.Itoa(MaxReadBytes+1) + " -- " + quote(file), nil
}

// CopyOutCommand copies a path out of a container into a folder on the
// host and prints that folder.
func CopyOutCommand(container, source, stamp string) (string, string, error) {
	if err := checkName("container", container, containerPattern); err != nil {
		return "", "", err
	}
	source, err := cleanContainerPath(source)
	if err != nil || source == "/" {
		return "", "", fmt.Errorf("%w: path", ErrInvalid)
	}
	target := "/var/lib/server-panel/tmp/container-files/" + container + "-" + stamp
	return prelude + "umask 077 && mkdir -p -m 700 -- /var/lib/server-panel/tmp/container-files " + quote(target) + " && $D cp -- " + quote(container+":"+source) + " " + quote(target+"/") + " && echo SPCOPY " + quote(target), target, nil
}
