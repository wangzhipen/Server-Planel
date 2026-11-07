package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Change is one difference between two inventory reports of a host in the
// parts that describe what the machine is (system, hardware, disks, network
// configuration, installed software), not what it is doing right now.
type Change struct {
	ID        string    `json:"id"`
	HostID    string    `json:"hostId"`
	Category  string    `json:"category"`
	Key       string    `json:"key"`
	Kind      string    `json:"kind"` // added, removed, changed
	Before    string    `json:"before,omitempty"`
	After     string    `json:"after,omitempty"`
	ChangedAt time.Time `json:"changedAt"`
}

// MaxChangesPerHost bounds the history kept for one host.
const MaxChangesPerHost = 1000

// maxChangesPerReport stops one strange report (an Agent upgrade that
// renames every key) from flooding the history.
const maxChangesPerReport = 200

var systemKeys = map[string]bool{"hostname": true, "os": true, "distribution": true, "distribution_version": true, "kernel": true, "arch": true}

// Interfaces and mounts that container runtimes create and remove all day.
var transientInterfacePrefixes = []string{"veth", "br-", "cali", "flannel", "cni", "vxlan", "tunl", "kube-", "cilium", "lxc", "virbr", "vnet", "tap", "docker_gwbridge"}
var transientMountPrefixes = []string{"/var/lib/docker", "/var/lib/containerd", "/var/lib/kubelet", "/run", "/snap", "/var/snap", "/var/lib/lxcfs"}
var transientFilesystems = map[string]bool{"overlay": true, "tmpfs": true, "squashfs": true, "nsfs": true, "devtmpfs": true, "fuse.lxcfs": true, "shm": true, "autofs": true}

func transientInterface(name string) bool {
	for _, prefix := range transientInterfacePrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func transientMount(mount string) bool {
	for _, prefix := range transientMountPrefixes {
		if mount == prefix || strings.HasPrefix(mount, prefix+"/") {
			return true
		}
	}
	return false
}

// stableValue returns the part of an item worth comparing and a short text
// for people, or ok=false for items that are not tracked.
func stableValue(item Item) (value string, ok bool) {
	switch item.Category {
	case "system":
		if systemKeys[item.Key] {
			return strings.TrimSpace(item.Value), true
		}
	case "cpu":
		if item.Key == "model" || item.Key == "cores" {
			return strings.TrimSpace(item.Value), true
		}
	case "memory":
		if item.Key == "total_bytes" || item.Key == "swap_total_bytes" {
			var bytes int64
			if _, err := fmt.Sscan(item.Value, &bytes); err != nil {
				return "", false
			}
			// Reported totals wobble by a few pages (balloon drivers, kdump); compare in 64 MiB steps.
			return formatBytes(roundTo(bytes, 64<<20)), true
		}
	case "disk":
		var disk struct {
			Device     string `json:"device"`
			Filesystem string `json:"filesystem"`
			Mount      string `json:"mount"`
			TotalBytes int64  `json:"totalBytes"`
		}
		if json.Unmarshal([]byte(item.Value), &disk) != nil || transientMount(item.Key) || transientFilesystems[disk.Filesystem] {
			return "", false
		}
		return fmt.Sprintf("%s %s %s", disk.Device, disk.Filesystem, formatBytes(roundTo(disk.TotalBytes, 1<<30))), true
	case "network":
		switch {
		case strings.HasPrefix(item.Key, "interface:"):
			name := strings.TrimPrefix(item.Key, "interface:")
			var iface struct {
				MAC       string   `json:"mac"`
				Addresses []string `json:"addresses"`
			}
			if transientInterface(name) || json.Unmarshal([]byte(item.Value), &iface) != nil {
				return "", false
			}
			addresses := append([]string(nil), iface.Addresses...)
			sort.Strings(addresses)
			text := strings.Join(addresses, ", ")
			if iface.MAC != "" {
				text = strings.TrimSpace(iface.MAC + " " + text)
			}
			return text, true
		case strings.HasPrefix(item.Key, "route:"):
			parts := strings.SplitN(strings.TrimPrefix(item.Key, "route:"), ":", 2)
			if len(parts) > 0 && transientInterface(parts[0]) {
				return "", false
			}
			return strings.TrimSpace(item.Value), true
		case strings.HasPrefix(item.Key, "dns:"):
			return strings.TrimSpace(item.Value), true
		}
	case "software":
		var software struct {
			Installed *bool  `json:"installed"`
			Version   string `json:"version"`
		}
		if json.Unmarshal([]byte(item.Value), &software) != nil {
			// Installed programs on Windows may report a plain version string.
			return strings.TrimSpace(item.Value), true
		}
		if software.Installed != nil && !*software.Installed {
			return "", false
		}
		version := strings.TrimSpace(software.Version)
		if version == "" {
			version = "installed"
		}
		return version, true
	case "package":
		if item.Key == "manager" {
			return strings.TrimSpace(item.Value), true
		}
	case "docker":
		if item.Key == "status" {
			return strings.TrimSpace(item.Value), true
		}
	}
	return "", false
}

func roundTo(value, step int64) int64 {
	if step <= 0 {
		return value
	}
	return (value + step/2) / step * step
}

func formatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	value, suffix := float64(bytes), []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	index := -1
	for value >= unit && index < len(suffix)-1 {
		value /= unit
		index++
	}
	if value >= 100 || value == float64(int64(value)) {
		return fmt.Sprintf("%.0f %s", value, suffix[index])
	}
	return fmt.Sprintf("%.1f %s", value, suffix[index])
}

// Diff compares two reports of the same host. A report missing a whole
// category (an older Agent, a probe that failed this time) does not count as
// everything in it being removed.
func Diff(previous, next []Item) []Change {
	before := stableIndex(previous)
	after := stableIndex(next)
	reported := map[string]bool{}
	for _, item := range next {
		reported[item.Category] = true
	}
	changes := []Change{}
	for identity, value := range after {
		category, key, _ := strings.Cut(identity, "\x00")
		old, existed := before[identity]
		switch {
		case !existed:
			changes = append(changes, Change{Category: category, Key: key, Kind: "added", After: value})
		case old != value:
			changes = append(changes, Change{Category: category, Key: key, Kind: "changed", Before: old, After: value})
		}
	}
	for identity, value := range before {
		category, key, _ := strings.Cut(identity, "\x00")
		if _, still := after[identity]; !still && reported[category] {
			changes = append(changes, Change{Category: category, Key: key, Kind: "removed", Before: value})
		}
	}
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Category != changes[j].Category {
			return changes[i].Category < changes[j].Category
		}
		return changes[i].Key < changes[j].Key
	})
	if len(changes) > maxChangesPerReport {
		changes = changes[:maxChangesPerReport]
	}
	return changes
}

func stableIndex(items []Item) map[string]string {
	index := make(map[string]string, len(items))
	for _, item := range items {
		if value, ok := stableValue(item); ok {
			index[item.Category+"\x00"+item.Key] = value
		}
	}
	return index
}

// ChangeLog keeps asset changes per host.
type ChangeLog interface {
	Record(context.Context, string, []Change, time.Time) error
	List(ctx context.Context, hostID string, limit int) ([]Change, error)
}

type SQLChangeLog struct {
	db    *sql.DB
	ready bool
}

func NewSQLChangeLog(db *sql.DB) *SQLChangeLog { return &SQLChangeLog{db: db} }

func (l *SQLChangeLog) ensure(ctx context.Context) error {
	if l.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS host_asset_changes (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, category TEXT NOT NULL, item_key TEXT NOT NULL, kind TEXT NOT NULL, before_value TEXT NOT NULL DEFAULT '', after_value TEXT NOT NULL DEFAULT '', changed_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS host_asset_changes_host ON host_asset_changes(host_id, changed_at)`,
	} {
		if _, err := l.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	l.ready = true
	return nil
}

func (l *SQLChangeLog) Record(ctx context.Context, hostID string, changes []Change, at time.Time) error {
	if l == nil || l.db == nil || len(changes) == 0 {
		return nil
	}
	if err := l.ensure(ctx); err != nil {
		return err
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stamp := at.UTC().Format(time.RFC3339Nano)
	for _, change := range changes {
		if _, err = tx.ExecContext(ctx, `INSERT INTO host_asset_changes (id,host_id,category,item_key,kind,before_value,after_value,changed_at) VALUES (?,?,?,?,?,?,?,?)`, uuid.NewString(), hostID, change.Category, clipText(change.Key, 256), change.Kind, clipText(change.Before, 2000), clipText(change.After, 2000), stamp); err != nil {
			return err
		}
	}
	// Keep the newest rows only.
	if _, err = tx.ExecContext(ctx, `DELETE FROM host_asset_changes WHERE host_id=? AND id NOT IN (SELECT id FROM host_asset_changes WHERE host_id=? ORDER BY changed_at DESC LIMIT ?)`, hostID, hostID, MaxChangesPerHost); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *SQLChangeLog) List(ctx context.Context, hostID string, limit int) ([]Change, error) {
	if l == nil || l.db == nil {
		return []Change{}, nil
	}
	if err := l.ensure(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > MaxChangesPerHost {
		limit = 200
	}
	rows, err := l.db.QueryContext(ctx, `SELECT id,host_id,category,item_key,kind,before_value,after_value,changed_at FROM host_asset_changes WHERE host_id=? ORDER BY changed_at DESC, category, item_key LIMIT ?`, hostID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	changes := []Change{}
	for rows.Next() {
		var change Change
		var stamp string
		if err = rows.Scan(&change.ID, &change.HostID, &change.Category, &change.Key, &change.Kind, &change.Before, &change.After, &stamp); err != nil {
			return nil, err
		}
		change.ChangedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		changes = append(changes, change)
	}
	return changes, rows.Err()
}

func clipText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && cut < len(value) && (value[cut]&0xC0) == 0x80 {
		cut--
	}
	return value[:cut]
}

// MemoryChangeLog is for tests and for running without a database.
type MemoryChangeLog struct{ rows map[string][]Change }

func NewMemoryChangeLog() *MemoryChangeLog { return &MemoryChangeLog{rows: map[string][]Change{}} }

func (l *MemoryChangeLog) Record(_ context.Context, hostID string, changes []Change, at time.Time) error {
	for _, change := range changes {
		change.ID, change.HostID, change.ChangedAt = uuid.NewString(), hostID, at
		l.rows[hostID] = append([]Change{change}, l.rows[hostID]...)
	}
	if len(l.rows[hostID]) > MaxChangesPerHost {
		l.rows[hostID] = l.rows[hostID][:MaxChangesPerHost]
	}
	return nil
}

func (l *MemoryChangeLog) List(_ context.Context, hostID string, limit int) ([]Change, error) {
	rows := l.rows[hostID]
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return append([]Change{}, rows...), nil
}

// ErrNoChangeLog is returned when history is asked for but not kept.
var ErrNoChangeLog = errors.New("asset change history is not available")

// WithChangeLog makes Replace record what changed since the last report.
func (s *Service) WithChangeLog(log ChangeLog) *Service {
	s.changes = log
	return s
}

func (s *Service) Changes(ctx context.Context, hostID string, limit int) ([]Change, error) {
	if s == nil || s.changes == nil {
		return nil, ErrNoChangeLog
	}
	if strings.TrimSpace(hostID) == "" {
		return nil, ErrInvalid
	}
	return s.changes.List(ctx, hostID, limit)
}
