// Package docker stores the server-panel Docker snapshot and validates the
// closed Docker operation vocabulary shared by Panel and Linux Agent.
package docker

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	pathpkg "path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/google/uuid"
)

var (
	ErrInvalid     = errors.New("docker request is invalid")
	ErrUnavailable = errors.New("docker service is unavailable")
	ErrNotFound    = errors.New("docker snapshot is unavailable")
)

const (
	Capability                = "docker_management"
	MaxLogLines               = 5000
	MaxLogBytes               = 512 << 10
	AcceptanceContainerPrefix = "server-panel-acceptance-"
	AcceptanceCommandProfile  = "acceptance-hold"
	ManagedCommandProfile     = "managed-default"
	MinAcceptanceCPUMilli     = 10
	MaxAcceptanceCPUMilli     = 1000
	MinAcceptanceMemoryMiB    = 16
	MaxAcceptanceMemoryMiB    = 512
)

var DefaultComposeRoots = []string{"/opt/server-panel/compose", "/etc/server-panel/compose"}

type Host struct {
	ID             string    `json:"id"`
	HostID         string    `json:"hostId"`
	DockerVersion  string    `json:"dockerVersion"`
	ComposeVersion string    `json:"composeVersion"`
	AccessMode     string    `json:"accessMode"`
	Status         string    `json:"status"`
	Installed      bool      `json:"installed"`
	Running        bool      `json:"running"`
	WriteReady     bool      `json:"writeReady"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

type Container struct {
	ID          string    `json:"id"`
	HostID      string    `json:"hostId"`
	ContainerID string    `json:"containerId"`
	Name        string    `json:"name"`
	Image       string    `json:"image"`
	Status      string    `json:"status"`
	Managed     bool      `json:"managed"`
	Ports       string    `json:"ports"`
	CreatedAt   time.Time `json:"createdAt"`
	StartedAt   string    `json:"startedAt,omitempty"`
	FinishedAt  string    `json:"finishedAt,omitempty"`
}

type Image struct {
	ID         string    `json:"id"`
	HostID     string    `json:"hostId"`
	ImageID    string    `json:"imageId"`
	Repository string    `json:"repository"`
	Tag        string    `json:"tag"`
	Size       string    `json:"size"`
	CreatedAt  time.Time `json:"createdAt"`
}

type Snapshot struct {
	Host       Host
	Containers []Container
	Images     []Image
}

type Store interface {
	Replace(context.Context, string, Host, []Container, []Image) error
	Snapshot(context.Context, string) (Snapshot, error)
}

type Service struct {
	Store Store
	Now   func() time.Time
}

func NewService(store Store) *Service { return &Service{Store: store, Now: time.Now} }

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// mergeImageTags folds rows that share an image ID (one image, several tags)
// into one row: the snapshot keeps UNIQUE(host_id, image_id), and a single
// re-tagged image previously failed the whole Docker refresh.
func mergeImageTags(images []Image) []Image {
	merged := make([]Image, 0, len(images))
	index := map[string]int{}
	for _, item := range images {
		id := strings.TrimSpace(item.ImageID)
		position, seen := index[id]
		if !seen || id == "" {
			index[id] = len(merged)
			merged = append(merged, item)
			continue
		}
		reference := strings.TrimSpace(item.Repository) + ":" + strings.TrimSpace(item.Tag)
		combined := merged[position].Tag + ", " + reference
		if len(combined) <= 256 {
			merged[position].Tag = combined
		}
	}
	return merged
}

func (s *Service) Replace(ctx context.Context, hostID string, host Host, containers []Container, images []Image) error {
	if s == nil || s.Store == nil || strings.TrimSpace(hostID) == "" || len(containers) > 5000 || len(images) > 5000 {
		return ErrInvalid
	}
	host.HostID = hostID
	host.Status = strings.TrimSpace(host.Status)
	host.DockerVersion = strings.TrimSpace(host.DockerVersion)
	host.ComposeVersion = strings.TrimSpace(host.ComposeVersion)
	host.AccessMode = strings.ToLower(strings.TrimSpace(host.AccessMode))
	if host.AccessMode == "" {
		// V5.1 upgrades existing Agent snapshots written before dual access mode.
		host.AccessMode = "agent"
	}
	if host.AccessMode != "agent" && host.AccessMode != "ssh" {
		return ErrInvalid
	}
	if host.Status == "" || len(host.Status) > 32 || len(host.DockerVersion) > 128 || len(host.ComposeVersion) > 128 {
		return ErrInvalid
	}
	host.ID = uuid.NewString()
	host.UpdatedAt = s.now()
	for i := range containers {
		containers[i].HostID = hostID
		containers[i].ContainerID = strings.TrimSpace(containers[i].ContainerID)
		containers[i].Name = strings.TrimSpace(containers[i].Name)
		containers[i].Image = strings.TrimSpace(containers[i].Image)
		containers[i].Status = strings.TrimSpace(containers[i].Status)
		containers[i].Ports = strings.TrimSpace(containers[i].Ports)
		if containers[i].ContainerID == "" || len(containers[i].ContainerID) > 128 || len(containers[i].Name) > 256 || len(containers[i].Image) > 512 || len(containers[i].Status) > 512 || len(containers[i].Ports) > 4096 {
			return ErrInvalid
		}
		containers[i].ID = uuid.NewString()
		if containers[i].CreatedAt.IsZero() {
			containers[i].CreatedAt = host.UpdatedAt
		}
	}
	images = mergeImageTags(images)
	for i := range images {
		images[i].HostID = hostID
		images[i].ImageID = strings.TrimSpace(images[i].ImageID)
		images[i].Repository = strings.TrimSpace(images[i].Repository)
		images[i].Tag = strings.TrimSpace(images[i].Tag)
		images[i].Size = strings.TrimSpace(images[i].Size)
		if images[i].ImageID == "" || len(images[i].ImageID) > 128 || len(images[i].Repository) > 512 || len(images[i].Tag) > 256 || len(images[i].Size) > 128 {
			return ErrInvalid
		}
		images[i].ID = uuid.NewString()
		if images[i].CreatedAt.IsZero() {
			images[i].CreatedAt = host.UpdatedAt
		}
	}
	return s.Store.Replace(ctx, hostID, host, containers, images)
}

func (s *Service) Snapshot(ctx context.Context, hostID string) (Snapshot, error) {
	if s == nil || s.Store == nil || strings.TrimSpace(hostID) == "" {
		return Snapshot{}, ErrInvalid
	}
	return s.Store.Snapshot(ctx, hostID)
}

// ValidateRequest is the only Docker command vocabulary accepted by Panel or
// Agent. It never accepts a shell command or executable path.
func ValidateRequest(request protocol.DockerRequest) error {
	return ValidateRequestWithRoots(request, nil)
}

func ValidateRequestWithRoots(request protocol.DockerRequest, composeRoots []string) error {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "" {
		return ErrInvalid
	}
	if strings.HasPrefix(action, "project_") {
		return validateProjectRequest(request)
	}
	if request.Tail < 0 || request.Tail > MaxLogLines {
		return ErrInvalid
	}
	if request.ContainerID != "" && !safeIdentifier(request.ContainerID) {
		return ErrInvalid
	}
	if request.ContainerName != "" && !safeIdentifier(request.ContainerName) {
		return ErrInvalid
	}
	if action == "create" && request.CommandProfile == CustomCommandProfile {
		if request.ContainerID != "" || request.ComposeFile != "" {
			return ErrInvalid
		}
		return ValidateCustomCreate(request)
	}
	imageValid := safeImageReference(request.ImageRef)
	if action == "create" && request.CommandProfile == ManagedCommandProfile || action == "image_pull" {
		imageValid = safeManagedImageReference(request.ImageRef)
	}
	if request.ImageRef != "" && !imageValid {
		return ErrInvalid
	}
	if request.ImageID != "" && !safeImageIdentifier(request.ImageID) {
		return ErrInvalid
	}
	if request.VolumeName != "" && !safeIdentifier(request.VolumeName) {
		return ErrInvalid
	}
	if request.NetworkID != "" && !safeIdentifier(request.NetworkID) {
		return ErrInvalid
	}
	if request.NetworkName != "" && !safeIdentifier(request.NetworkName) {
		return ErrInvalid
	}
	if request.NetworkDriver != "" && !safeNetworkDriver(request.NetworkDriver) {
		return ErrInvalid
	}
	if request.ComposeFile != "" && !safeComposePath(request.ComposeFile) {
		return ErrInvalid
	}
	switch action {
	case "status", "containers", "images", "volumes", "networks":
		return nil
	case "events":
		if !validEventsWindow(request) {
			return ErrInvalid
		}
		return nil
	case "network_inspect":
		if request.NetworkID == "" && request.NetworkName == "" {
			return ErrInvalid
		}
		return nil
	case "network_create":
		if !request.Confirm || request.NetworkName == "" {
			return errors.New("docker network creation confirmation or name is invalid")
		}
		return nil
	case "network_remove":
		if !request.Confirm || (request.NetworkID == "" && request.NetworkName == "") {
			return errors.New("docker network removal confirmation or network id is invalid")
		}
		return nil
	case "compose_install":
		if !request.Confirm {
			return errors.New("docker compose installation confirmation is required")
		}
		return nil
	case "compose_uninstall":
		if !request.Confirm {
			return errors.New("docker compose removal confirmation is required")
		}
		return nil
	case "compose_ls":
		return nil
	case "compose_validate", "compose_ps", "compose_services":
		if request.ComposeFile == "" || !composePathAllowed(request.ComposeFile, composeRoots) {
			return ErrInvalid
		}
		return nil
	case "logs":
		if request.EventsSince != 0 && !validEventsWindow(request) {
			return ErrInvalid
		}
		return requireContainer(request)
	case "inspect", RecoveryInspectAction:
		return requireContainer(request)
	case "create":
		if request.CommandProfile == ManagedCommandProfile {
			return ValidateManagedCreate(request)
		}
		return validateAcceptanceCreate(request)
	case "start", "stop", "restart":
		if !request.Confirm {
			return errors.New("docker container action confirmation is required")
		}
		return requireContainer(request)
	case "remove":
		if !request.Confirm {
			return errors.New("docker remove confirmation is required")
		}
		return requireContainer(request)
	case "image_remove":
		if !request.Confirm || !safeImageIdentifier(request.ImageID) {
			return errors.New("docker image removal confirmation or image id is invalid")
		}
		return nil
	case "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
		if !request.Confirm || request.ComposeFile == "" || !composePathAllowed(request.ComposeFile, composeRoots) {
			return ErrInvalid
		}
		return nil
	case "image_pull":
		if !request.Confirm || request.ImageRef == "" {
			return errors.New("docker image pull confirmation or image reference is invalid")
		}
		return nil
	case "registry_mirrors", "image_updates":
		return nil
	case "container_update":
		if !request.Confirm {
			return errors.New("container update confirmation is required")
		}
		return requireContainer(request)
	case "registry_mirrors_set":
		if !request.Confirm {
			return errors.New("registry mirror change confirmation is required")
		}
		if _, err := NormalizeMirrors(request.Mirrors); err != nil {
			return err
		}
		return nil
	case "health_http":
		return validateHTTPHealthRequest(request)
	case "health_tcp":
		return validateTCPHealthRequest(request)
	default:
		return ErrInvalid
	}
}

// validateAcceptanceCreate deliberately supports a single, disposable
// container profile. It has no bind, device, network, capability, privileged,
// environment or arbitrary-command fields, so those dangerous Docker options
// cannot cross either the V8 API or Agent protocol.
func validateAcceptanceCreate(request protocol.DockerRequest) error {
	if len(request.Command) != 0 || len(request.Ports) != 0 || request.DataTarget != "" {
		return ErrInvalid
	}
	if !request.Confirm || !strings.HasPrefix(request.ContainerName, AcceptanceContainerPrefix) || !safeIdentifier(request.ContainerName) || !safeImageReference(request.ImageRef) || request.CommandProfile != AcceptanceCommandProfile {
		return ErrInvalid
	}
	if request.CPUMilli < MinAcceptanceCPUMilli || request.CPUMilli > MaxAcceptanceCPUMilli || request.MemoryMiB < MinAcceptanceMemoryMiB || request.MemoryMiB > MaxAcceptanceMemoryMiB {
		return ErrInvalid
	}
	return nil
}

func ValidateManagedCreate(request protocol.DockerRequest) error {
	if !request.Confirm || request.CommandProfile != ManagedCommandProfile || len(request.ContainerName) > 32 || !safeIdentifier(request.ContainerName) || request.ContainerName[0] < 'a' || request.ContainerName[0] > 'z' || strings.ToLower(request.ContainerName) != request.ContainerName || strings.ContainsAny(request.ContainerName, "_.") || !safeManagedImageReference(request.ImageRef) || len(request.ProjectOwner) == 0 || len(request.ProjectOwner) > 128 {
		return ErrInvalid
	}
	if request.CPUMilli < 50 || request.CPUMilli > 2000 || request.MemoryMiB < 32 || request.MemoryMiB > 1024 || len(request.Command) > 32 || len(request.Ports) > 4 {
		return ErrInvalid
	}
	total := 0
	for _, arg := range request.Command {
		total += len(arg)
		if len(arg) > 1024 || strings.ContainsRune(arg, '\x00') {
			return ErrInvalid
		}
	}
	if total > 2048 {
		return ErrInvalid
	}
	if request.DataTarget != "" && request.DataTarget != "/data" && request.DataTarget != "/srv" && request.DataTarget != "/app/data" && request.DataTarget != "/usr/share/nginx/html" {
		return ErrInvalid
	}
	return nil
}

func validateHTTPHealthRequest(request protocol.DockerRequest) error {
	parsed, err := url.Parse(strings.TrimSpace(request.HealthURL))
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.Hostname() == "" || parsed.Fragment != "" {
		return ErrInvalid
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return ErrInvalid
	}
	method := strings.ToUpper(strings.TrimSpace(request.HealthMethod))
	if method == "" {
		method = "GET"
	}
	if method != "GET" && method != "HEAD" || request.ExpectedStatus < 100 || request.ExpectedStatus > 599 {
		return ErrInvalid
	}
	if request.HealthTimeout < 0 || request.HealthTimeout > 60 {
		return ErrInvalid
	}
	return nil
}

func validateTCPHealthRequest(request protocol.DockerRequest) error {
	parsed, err := url.Parse(strings.TrimSpace(request.HealthURL))
	if err != nil || parsed.Scheme != "tcp" || parsed.User != nil || parsed.Hostname() == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrInvalid
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return ErrInvalid
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port < 1 || port > 65535 || request.HealthTimeout < 0 || request.HealthTimeout > 60 {
		return ErrInvalid
	}
	return nil
}

func composePathAllowed(value string, roots []string) bool {
	clean := pathpkg.Clean(strings.TrimSpace(value))
	if !pathpkg.IsAbs(clean) {
		return false
	}
	if len(roots) == 0 {
		roots = DefaultComposeRoots
	}
	for _, root := range roots {
		root = pathpkg.Clean(strings.TrimSpace(root))
		if root == "" || !pathpkg.IsAbs(root) {
			continue
		}
		root = strings.TrimRight(root, "/")
		if clean == root || strings.HasPrefix(clean, root+"/") {
			return true
		}
	}
	return GeneralComposePath(clean)
}

func requireContainer(request protocol.DockerRequest) error {
	if !safeIdentifier(request.ContainerID) {
		return ErrInvalid
	}
	return nil
}

func safeIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char == '-' || char == '_' || char == '.' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func safeNetworkDriver(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "bridge", "host", "none", "overlay", "macvlan", "ipvlan":
		return true
	default:
		return false
	}
}

func safeImageIdentifier(value string) bool {
	if safeIdentifier(value) {
		return true
	}
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char == ':' || char == '-' || char == '_' || char == '.' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

var managedImagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,254}$`)

// Syntax is checked here; the broker separately requires the administrator's
// exact image approval. Never reuse the legacy acceptance image allowlist for
// normal managed containers.
func safeManagedImageReference(value string) bool {
	return managedImagePattern.MatchString(value) && !strings.Contains(value, "..") && !strings.Contains(value, "://") && (strings.Contains(value, ":") || strings.Contains(value, "@sha256:"))
}

func safeImageReference(value string) bool {
	// The acceptance profile may only use a small set of official, reviewed images.
	// A closed image set prevents registry credential URLs, mutable arbitrary
	// registries and unreviewed images from becoming a host-write primitive.
	// Redis is included because the disposable lb01 fixture already carries
	// redis:7-alpine locally and needs no registry pull during acceptance.
	value = strings.ToLower(strings.TrimSpace(value))
	// web01's isolated Agent fixture has this reviewed official image from the
	// configured mirror cached locally; keep the mirror and tag exact so the
	// Agent broker never gains a generic third-party registry rule.
	if value == "docker.m.daocloud.io/library/nginx:1.13.12-alpine" {
		return true
	}
	for _, prefix := range []string{"alpine:", "busybox:", "redis:", "docker.io/library/alpine:", "docker.io/library/busybox:", "docker.io/library/redis:"} {
		if strings.HasPrefix(value, prefix) {
			tag := strings.TrimPrefix(value, prefix)
			return tag != "" && safeImageIdentifier(tag)
		}
	}
	return false
}

func safeComposePath(value string) bool {
	if len(value) == 0 || len(value) > 256 || strings.Contains(value, "..") || strings.IndexByte(value, 0) >= 0 {
		return false
	}
	for _, char := range value {
		if char < 0x20 || char == ';' || char == '|' || char == '&' || char == '`' || char == '$' {
			return false
		}
	}
	return true
}

type SQLiteStore struct{ DB *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db} }

func (s *SQLiteStore) Replace(ctx context.Context, hostID string, host Host, containers []Container, images []Image) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM docker_containers WHERE host_id=?`, hostID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM docker_images WHERE host_id=?`, hostID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO docker_hosts (id,host_id,docker_version,compose_version,access_mode,installed,running,status,updated_at) VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT(host_id) DO UPDATE SET docker_version=excluded.docker_version,compose_version=excluded.compose_version,access_mode=excluded.access_mode,installed=excluded.installed,running=excluded.running,status=excluded.status,updated_at=excluded.updated_at`, host.ID, hostID, host.DockerVersion, host.ComposeVersion, host.AccessMode, host.Installed, host.Running, host.Status, host.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
		return err
	}
	for _, item := range containers {
		if _, err = tx.ExecContext(ctx, `INSERT INTO docker_containers (id,host_id,container_id,name,image,status,ports,created_at) VALUES (?,?,?,?,?,?,?,?)`, item.ID, hostID, item.ContainerID, item.Name, item.Image, item.Status, item.Ports, item.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	for _, item := range images {
		if _, err = tx.ExecContext(ctx, `INSERT INTO docker_images (id,host_id,image_id,repository,tag,size,created_at) VALUES (?,?,?,?,?,?,?)`, item.ID, hostID, item.ImageID, item.Repository, item.Tag, item.Size, item.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLiteStore) Snapshot(ctx context.Context, hostID string) (Snapshot, error) {
	var snapshot Snapshot
	var installed, running int
	var stamp string
	err := s.DB.QueryRowContext(ctx, `SELECT id,host_id,docker_version,compose_version,access_mode,installed,running,status,updated_at FROM docker_hosts WHERE host_id=?`, hostID).Scan(&snapshot.Host.ID, &snapshot.Host.HostID, &snapshot.Host.DockerVersion, &snapshot.Host.ComposeVersion, &snapshot.Host.AccessMode, &installed, &running, &snapshot.Host.Status, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Host.Installed, snapshot.Host.Running = installed != 0, running != 0
	snapshot.Host.UpdatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
	rows, err := s.DB.QueryContext(ctx, `SELECT id,host_id,container_id,name,image,status,ports,created_at FROM docker_containers WHERE host_id=? ORDER BY name,container_id`, hostID)
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Container
		var created string
		if err = rows.Scan(&item.ID, &item.HostID, &item.ContainerID, &item.Name, &item.Image, &item.Status, &item.Ports, &created); err != nil {
			return Snapshot{}, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		snapshot.Containers = append(snapshot.Containers, item)
	}
	if err = rows.Err(); err != nil {
		return Snapshot{}, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT id,host_id,image_id,repository,tag,size,created_at FROM docker_images WHERE host_id=? ORDER BY repository,tag`, hostID)
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Image
		var created string
		if err = rows.Scan(&item.ID, &item.HostID, &item.ImageID, &item.Repository, &item.Tag, &item.Size, &created); err != nil {
			return Snapshot{}, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		snapshot.Images = append(snapshot.Images, item)
	}
	return snapshot, rows.Err()
}

type MemoryStore struct{ snapshots map[string]Snapshot }

func NewMemoryStore() *MemoryStore { return &MemoryStore{snapshots: map[string]Snapshot{}} }

func (s *MemoryStore) Replace(_ context.Context, hostID string, host Host, containers []Container, images []Image) error {
	s.snapshots[hostID] = Snapshot{Host: host, Containers: append([]Container(nil), containers...), Images: append([]Image(nil), images...)}
	return nil
}

func (s *MemoryStore) Snapshot(_ context.Context, hostID string) (Snapshot, error) {
	snapshot, ok := s.snapshots[hostID]
	if !ok {
		return Snapshot{}, ErrNotFound
	}
	snapshot.Containers = append([]Container(nil), snapshot.Containers...)
	snapshot.Images = append([]Image(nil), snapshot.Images...)
	return snapshot, nil
}

// MaxEventsWindow is the longest span one "events" read may cover.
const MaxEventsWindow = 24 * 60 * 60

// EventsArgs reads container, volume and image events between two Unix
// times as JSON lines (log audit). It never follows the stream.
func EventsArgs(since, until int64) []string {
	return []string{"events", "--since", strconv.FormatInt(since, 10), "--until", strconv.FormatInt(until, 10), "--format", "{{json .}}", "--filter", "type=container", "--filter", "type=volume", "--filter", "type=image"}
}

// LogsArgs reads a container's log. With a window (log collection, LA3) it
// reads only the lines between two Unix times, with their timestamps;
// otherwise the last tail lines.
func LogsArgs(ref string, tail int, since, until int64) []string {
	if tail <= 0 {
		tail = 200
	}
	if since > 0 {
		return []string{"logs", "--timestamps", "--since", strconv.FormatInt(since, 10), "--until", strconv.FormatInt(until, 10), "--tail", strconv.Itoa(tail), ref}
	}
	return []string{"logs", "--tail", strconv.Itoa(tail), ref}
}

func validEventsWindow(request protocol.DockerRequest) bool {
	return request.EventsSince > 0 && request.EventsUntil > request.EventsSince && request.EventsUntil-request.EventsSince <= MaxEventsWindow
}
