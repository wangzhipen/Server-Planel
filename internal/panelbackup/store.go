package panelbackup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// DefaultDir is where deploy/panel-backup.sh writes bundles.
const DefaultDir = "/var/lib/server-panel/panel-backups"

// TimerUnit is installed by upgrade.sh; its presence means daily backups run.
const TimerUnit = "/etc/systemd/system/server-panel-backup.timer"

var bundleName = regexp.MustCompile(`^panel-backup-[0-9]{8}T[0-9]{6}Z\.tar\.gz$`)

// filesName is a bundle of the data files that are not in the daily ones:
// session recordings and the backups stored on the panel server.
var filesName = regexp.MustCompile(`^panel-files-[0-9]{8}T[0-9]{6}Z\.tar\.gz$`)

var ErrNotFound = errors.New("备份不存在")

// Bundle is one backup on disk.
type Bundle struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
	Version   string    `json:"version,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	Reason    string    `json:"reason,omitempty"`
}

// Status is the outcome of the most recent run (last.json).
type Status struct {
	OK      bool   `json:"ok"`
	Time    string `json:"time"`
	Reason  string `json:"reason"`
	File    string `json:"file"`
	Message string `json:"message"`
}

type Store struct {
	Dir string
}

func (s Store) dir() string {
	if strings.TrimSpace(s.Dir) == "" {
		return DefaultDir
	}
	return s.Dir
}

// List returns the bundles, newest first.
func (s Store) List() ([]Bundle, error) { return s.list(bundleName) }

// Files returns the bundles of recordings and stored backups, newest first.
func (s Store) Files() ([]Bundle, error) { return s.list(filesName) }

// FilesStatus is the outcome of the last of those, or false before the first.
func (s Store) FilesStatus() (Status, bool) { return s.status("files.json") }

func (s Store) list(names *regexp.Regexp) ([]Bundle, error) {
	entries, err := os.ReadDir(s.dir())
	if errors.Is(err, os.ErrNotExist) {
		return []Bundle{}, nil
	}
	if err != nil {
		return nil, err
	}
	bundles := []Bundle{}
	for _, entry := range entries {
		if !names.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		bundle := Bundle{Name: entry.Name(), Size: info.Size(), CreatedAt: info.ModTime().UTC()}
		if raw, err := os.ReadFile(filepath.Join(s.dir(), entry.Name()+".json")); err == nil {
			var meta Bundle
			if json.Unmarshal(raw, &meta) == nil {
				bundle.Version, bundle.SHA256, bundle.Reason = meta.Version, meta.SHA256, meta.Reason
				if !meta.CreatedAt.IsZero() {
					bundle.CreatedAt = meta.CreatedAt
				}
			}
		}
		bundles = append(bundles, bundle)
	}
	sort.Slice(bundles, func(i, j int) bool { return bundles[i].CreatedAt.After(bundles[j].CreatedAt) })
	return bundles, nil
}

// Last returns the most recent run's outcome, or false when none ran yet.
func (s Store) Last() (Status, bool) { return s.status("last.json") }

// Drill returns the most recent restore drill (a weekly trial restore of a
// scheduled bundle), or false when none ran yet.
func (s Store) Drill() (Status, bool) { return s.status("drill.json") }

func (s Store) status(name string) (Status, bool) {
	raw, err := os.ReadFile(filepath.Join(s.dir(), name))
	if err != nil {
		return Status{}, false
	}
	var status Status
	if json.Unmarshal(raw, &status) != nil {
		return Status{}, false
	}
	return status, true
}

// Pending reports whether a requested backup has not started or finished yet.
func (s Store) Pending() bool {
	_, err := os.Stat(filepath.Join(s.dir(), ".request"))
	return err == nil
}

// Request asks the root backup unit (via its path unit) to run now.
func (s Store) Request() error {
	if err := os.MkdirAll(s.dir(), 0o750); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir(), ".request"), []byte("manual\n"), 0o640)
}

// Path resolves a bundle name to its file, refusing anything else.
func (s Store) Path(name string) (string, error) {
	if !bundleName.MatchString(name) && !filesName.MatchString(name) {
		return "", ErrNotFound
	}
	path := filepath.Join(s.dir(), name)
	if _, err := os.Stat(path); err != nil {
		return "", ErrNotFound
	}
	return path, nil
}

// Unchanged reports whether a bundle still has this digest (by its sidecar).
func (s Store) Unchanged(name, sum string) bool {
	raw, err := os.ReadFile(filepath.Join(s.dir(), name+".json"))
	if err != nil || sum == "" {
		return false
	}
	var meta Bundle
	return json.Unmarshal(raw, &meta) == nil && meta.SHA256 == sum
}

// Scheduled reports whether the daily timer is installed.
func Scheduled() bool {
	_, err := os.Stat(TimerUnit)
	return err == nil
}
