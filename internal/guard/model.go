// Package guard keeps guarded directories recoverable when something outside
// the panel deletes them (log audit design LA8, section 10.3/10.4): hourly
// local snapshots on the host (rsync --link-dest, so unchanged files share
// their blocks), a five-minute count that notices bulk deletes, and, when
// turned on, auditd watches that say which process and login deleted them.
//
// Everything runs from the panel through the host's Agent shell (POSIX sh,
// Linux). Snapshots live on the host under StoreRoot.
package guard

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"sort"
	"strings"
	"time"
)

const (
	// StoreRoot is where a host keeps its snapshots.
	StoreRoot = "/var/lib/server-panel/guard"
	// StampLayout names a snapshot by its UTC minute.
	StampLayout = "20060102T1504Z"
	// TextLimit is the largest file a text-only directory keeps.
	TextLimit = "1m"

	// A bulk delete: this many files or bytes gone between two checks.
	BulkFiles = 100
	BulkBytes = 100 << 20

	CheckEvery    = 5 * time.Minute
	SnapshotEvery = time.Hour
	MaxDirs       = 16
)

var (
	ErrInvalid     = errors.New("invalid guarded directory")
	ErrUnavailable = errors.New("directory guard is unavailable")
)

// Dir is one guarded directory of a host.
type Dir struct {
	HostID string `json:"hostId"`
	Path   string `json:"path"`
	// TextOnly keeps files up to TextLimit only (/etc).
	TextOnly bool `json:"textOnly"`
	// Default marks a directory the panel found itself.
	Default      bool      `json:"default"`
	CreatedAt    time.Time `json:"createdAt"`
	LastSnapshot time.Time `json:"lastSnapshot,omitempty"`
	LastCheck    time.Time `json:"lastCheck,omitempty"`
	Files        int64     `json:"files"`
	Bytes        int64     `json:"bytes"`
	Error        string    `json:"error,omitempty"`
}

// Host is a host's guard settings.
type Host struct {
	HostID string `json:"hostId"`
	// Enabled turns snapshots and checks on; a host gets its defaults (and
	// Enabled) the first time the panel looks at it.
	Enabled    bool      `json:"enabled"`
	Auditd     bool      `json:"auditd"`
	Discovered bool      `json:"discovered"`
	UpdatedAt  time.Time `json:"updatedAt"`
	// AuditdError says why auditd watches are not in place.
	AuditdError string `json:"auditdError,omitempty"`
}

// Snapshot is one kept snapshot of a directory.
type Snapshot struct {
	HostID string    `json:"hostId"`
	Path   string    `json:"path"`
	Stamp  string    `json:"stamp"`
	At     time.Time `json:"at"`
	Files  int64     `json:"files"`
	Bytes  int64     `json:"bytes"`
}

// Count is one check of a directory.
type Count struct {
	Files int64
	Bytes int64
	At    time.Time
}

// BulkDelete is what a check found gone.
type BulkDelete struct {
	HostID string
	Path   string
	Files  int64
	Bytes  int64
	Since  time.Time
	At     time.Time
	// Sample lists deleted paths found in the latest snapshot (relative).
	Sample []string
	// Snapshot is the latest snapshot before the delete ("" without one).
	Snapshot string
	// Actors are what auditd saw deleting in the window.
	Actors []Actor
}

// Actor is one process auditd saw writing or deleting in a guarded
// directory.
type Actor struct {
	// Auid is the login account (kept through sudo); UID who ran it.
	Auid  string `json:"auid"`
	UID   string `json:"uid"`
	Comm  string `json:"comm"`
	Exe   string `json:"exe"`
	Count int    `json:"count"`
}

// IsBulk reports whether going from previous to current is a bulk delete.
func IsBulk(previous, current Count) bool {
	if previous.At.IsZero() || current.At.Sub(previous.At) > 2*CheckEvery+time.Minute {
		return false
	}
	return previous.Files-current.Files >= BulkFiles || previous.Bytes-current.Bytes >= BulkBytes
}

// StoreDir is a directory's snapshot folder on the host.
func StoreDir(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return StoreRoot + "/" + hex.EncodeToString(sum[:])[:16]
}

var denied = []string{"/", "/proc", "/sys", "/dev", "/run", "/boot", "/tmp", "/var/lib/server-panel", "/var/lib/docker", "/var/lib/containerd", "/var/lib/mysql", "/var/lib/postgresql"}

// ValidPath reports whether dir may be guarded: absolute, clean, not a
// system or database data directory and not holding the snapshots.
func ValidPath(dir string) bool {
	if dir == "" || len(dir) > 300 || !strings.HasPrefix(dir, "/") || path.Clean(dir) != dir || strings.ContainsAny(dir, "\x00\n\r'\"`$\\") {
		return false
	}
	for _, item := range denied {
		if dir == item || (item != "/" && strings.HasPrefix(dir, item+"/")) {
			return false
		}
	}
	return !strings.HasPrefix(StoreRoot+"/", dir+"/")
}

// ParseStamp reads a snapshot name.
func ParseStamp(stamp string) (time.Time, bool) {
	at, err := time.Parse(StampLayout, stamp)
	return at.UTC(), err == nil
}

// Keep picks the snapshots to keep (design 10.3): every one from the last
// 24 hours, the first of each day for 7 days, always the newest.
func Keep(stamps []string, now time.Time) map[string]bool {
	type item struct {
		stamp string
		at    time.Time
	}
	items := []item{}
	for _, stamp := range stamps {
		if at, ok := ParseStamp(stamp); ok {
			items = append(items, item{stamp, at})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	keep := map[string]bool{}
	days := map[string]bool{}
	for _, entry := range items {
		age := now.Sub(entry.at)
		switch {
		case age <= 24*time.Hour:
			keep[entry.stamp] = true
		case age <= 7*24*time.Hour:
			day := entry.at.Format(time.DateOnly)
			if !days[day] {
				days[day] = true
				keep[entry.stamp] = true
			}
		}
	}
	if len(items) > 0 {
		keep[items[len(items)-1].stamp] = true
	}
	return keep
}

// Before returns the newest snapshot taken before at ("" when none).
func Before(snapshots []Snapshot, at time.Time) (Snapshot, bool) {
	var best Snapshot
	found := false
	for _, item := range snapshots {
		if item.At.Before(at) && (!found || item.At.After(best.At)) {
			best, found = item, true
		}
	}
	return best, found
}
