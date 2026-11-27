package inventory

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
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
	// Source is who made it (design C): "panel" (an operation in the audit
	// log of that host and time), "system" (automatic updates, certificate
	// renewal) or "outside" (neither). Empty for changes recorded before.
	Source    string `json:"source,omitempty"`
	ActorKind string `json:"actorKind,omitempty"` // person | ai | policy
	ActorID   string `json:"actorId,omitempty"`
	AuditID   string `json:"auditId,omitempty"`
	// Sensitive outside changes wait for someone to say whose they were.
	Sensitive bool       `json:"sensitive,omitempty"`
	AckState  string     `json:"ackState,omitempty"` // "" | mine | not_mine | ignored
	AckBy     string     `json:"ackBy,omitempty"`
	AckAt     *time.Time `json:"ackAt,omitempty"`
	AckNote   string     `json:"ackNote,omitempty"`
	// Hint names who was logged in when an outside change was found: a
	// clue, not a finding.
	Hint string `json:"hint,omitempty"`
	// HostEventID is the host audit event that says who made the change, when
	// the host's own logs have one (log audit LA2).
	HostEventID string `json:"hostEventId,omitempty"`
}

// MaxChangesPerHost bounds the history kept for one host.
const MaxChangesPerHost = 3000

// ChangeRetention is how long changes are kept.
const ChangeRetention = 180 * 24 * time.Hour

// StateCategory holds the Agent's state fingerprint (see
// agentclient.Fingerprinter): one row per kind, a JSON object of entries.
const StateCategory = "state"

// StateKinds are the fingerprint's kinds, compared entry by entry.
var StateKinds = map[string]bool{"config": true, "listen": true, "unit": true, "firewall": true, "container": true, "account": true, "cron": true}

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
		if item.Category == StateCategory && StateKinds[item.Key] {
			reported[item.Key] = true
		}
	}
	// The first fingerprint of a kind (a new or upgraded Agent) is the
	// baseline: its entries are not "added".
	baseline := map[string]bool{}
	for kind := range StateKinds {
		baseline[kind] = true
	}
	for _, item := range previous {
		if item.Category == StateCategory {
			delete(baseline, item.Key)
		}
	}
	changes := []Change{}
	for identity, value := range after {
		category, key, _ := strings.Cut(identity, "\x00")
		if baseline[category] {
			continue
		}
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

// StableIndex is a report as category and key (NUL-separated) to the compared value.
func StableIndex(items []Item) map[string]string { return stableIndex(items) }

func stableIndex(items []Item) map[string]string {
	index := make(map[string]string, len(items))
	for _, item := range items {
		if item.Category == StateCategory {
			for key, value := range stateEntries(item) {
				index[item.Key+"\x00"+key] = value
			}
			continue
		}
		if value, ok := stableValue(item); ok {
			index[item.Category+"\x00"+item.Key] = value
		}
	}
	return index
}

func isTransientUnitKey(name string) bool {
	switch name {
	case "systemd-hostnamed.service",
		"systemd-timedated.service",
		"systemd-fsckd.service",
		"systemd-localed.service",
		"systemd-logind.service",
		"systemd-udevd.service",
		"systemd-resolved.service",
		"phpsessionclean.service",
		"dpkg-db-backup.service",
		"logrotate.service",
		"man-db.service",
		"fstrim.service":
		return true
	}
	return strings.HasPrefix(name, "server-panel-agent-upgrade") ||
		strings.HasPrefix(name, "sp-market-") ||
		strings.HasPrefix(name, "sp-exec-") ||
		strings.HasPrefix(name, "systemd-tmpfiles-") ||
		strings.HasPrefix(name, "user@")
}

// normalizePortKey converts legacy 32-hex IPv6 socket keys like
// "tcp/[00000000000000000000ffff7f000001]:8080" into readable "tcp/127.0.0.1:8080".
func normalizePortKey(key string) string {
	start := strings.IndexByte(key, '[')
	end := strings.IndexByte(key, ']')
	if start < 0 || end <= start+1 || end-start-1 != 32 {
		return key
	}
	raw, err := hex.DecodeString(key[start+1 : end])
	if err != nil || len(raw) != 16 {
		return key
	}
	var ip16 [16]byte
	copy(ip16[:], raw)
	addr := netip.AddrFrom16(ip16).Unmap()
	if addr.Is4() {
		return key[:start] + addr.String() + key[end+1:]
	}
	return key[:start+1] + addr.String() + key[end:]
}

// stateEntries expands one fingerprint row. A configuration file compares
// by content hash and size (its time alone changing is not a change).
func stateEntries(item Item) map[string]string {
	if !StateKinds[item.Key] {
		return nil
	}
	entries := map[string]string{}
	if json.Unmarshal([]byte(item.Value), &entries) != nil {
		return nil
	}
	out := make(map[string]string, len(entries))
	for key, value := range entries {
		if strings.HasPrefix(key, "_") {
			continue
		}
		if item.Key == "unit" && isTransientUnitKey(key) {
			continue
		}
		if item.Key == "port" {
			key = normalizePortKey(key)
		}
		if item.Key == "config" {
			if fields := strings.Fields(value); len(fields) == 3 && fields[0] != "-" {
				value = fields[0] + " " + fields[1]
			}
		}
		out[key] = value
	}
	return out
}

// StateEntries is the fingerprint of one kind in a stored inventory.
func StateEntries(items []Item, kind string) (map[string]string, bool) {
	for _, item := range items {
		if item.Category == StateCategory && item.Key == kind {
			return stateEntries(item), true
		}
	}
	return nil, false
}
