// Package panelrelease shows the panel releases kept on this server and asks
// the root rollback unit (deploy/panel-rollback.sh) to go back to the one
// before the current. The panel never switches releases itself: it runs
// unprivileged and only writes a request file.
package panelrelease

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var (
	ErrUnavailable = errors.New("rollback is not installed on this server")
	ErrBusy        = errors.New("a rollback is already in progress")
	ErrNoPrevious  = errors.New("no earlier release is kept on this server")
)

// Store reads the release layout. The zero value uses the installed paths.
type Store struct {
	Base string // /opt/server-panel
	Dir  string // /var/lib/server-panel/upgrade
	// resolve follows the "current" link (tests replace it).
	resolve func(string) (string, error)
}

func (s Store) base() string {
	if s.Base != "" {
		return s.Base
	}
	return "/opt/server-panel"
}

func (s Store) dir() string {
	if s.Dir != "" {
		return s.Dir
	}
	return "/var/lib/server-panel/upgrade"
}

type Release struct {
	Name        string    `json:"name"`
	Current     bool      `json:"current"`
	InstalledAt time.Time `json:"installedAt"`
}

// Status is the last rollback the helper reported.
type Status struct {
	State     string    `json:"state"` // running | succeeded | failed
	Message   string    `json:"message,omitempty"`
	RestoreDB bool      `json:"restoreDb"`
	From      string    `json:"from,omitempty"`
	To        string    `json:"to,omitempty"`
	At        time.Time `json:"at"`
}

type Info struct {
	Current  string    `json:"current"`
	Previous string    `json:"previous,omitempty"`
	Releases []Release `json:"releases"`
	// Available: the rollback unit is installed (by upgrade.sh).
	Available bool    `json:"available"`
	Pending   bool    `json:"pending"`
	Last      *Status `json:"last,omitempty"`
}

func (s Store) Info() Info {
	info := Info{Releases: []Release{}}
	resolve := s.resolve
	if resolve == nil {
		resolve = filepath.EvalSymlinks
	}
	target, err := resolve(filepath.Join(s.base(), "current"))
	if err == nil {
		info.Current = filepath.Base(target)
		// The releases directory may be configured elsewhere; it is wherever
		// the current release lives.
		entries, _ := os.ReadDir(filepath.Dir(target))
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(target), entry.Name(), "server-panel")); err != nil {
				continue
			}
			stat, err := entry.Info()
			if err != nil {
				continue
			}
			info.Releases = append(info.Releases, Release{Name: entry.Name(), Current: entry.Name() == info.Current, InstalledAt: stat.ModTime()})
		}
	}
	sort.Slice(info.Releases, func(i, j int) bool { return info.Releases[i].InstalledAt.After(info.Releases[j].InstalledAt) })
	// The release installed just before the current one: what the helper
	// goes back to unless an earlier rollback used that step up.
	for index, release := range info.Releases {
		if release.Current && index+1 < len(info.Releases) {
			info.Previous = info.Releases[index+1].Name
		}
	}
	if len(info.Releases) > 10 {
		info.Releases = info.Releases[:10]
	}
	_, err = os.Stat(filepath.Join(s.base(), "libexec", "panel-rollback.sh"))
	info.Available = err == nil
	_, err = os.Stat(filepath.Join(s.dir(), "rollback.request"))
	info.Pending = err == nil
	if data, err := os.ReadFile(filepath.Join(s.dir(), "rollback-status.json")); err == nil {
		var status Status
		if json.Unmarshal(data, &status) == nil {
			info.Last = &status
		}
	}
	return info
}

// RequestRollback asks the root unit to go back one release; restoreDB also
// restores the database dump taken before the last upgrade (changes made
// since are lost).
func (s Store) RequestRollback(restoreDB bool, user string, now time.Time) error {
	info := s.Info()
	switch {
	case !info.Available:
		return ErrUnavailable
	case info.Pending || info.Last != nil && info.Last.State == "running" && now.Sub(info.Last.At) < 30*time.Minute:
		return ErrBusy
	case info.Previous == "":
		return ErrNoPrevious
	}
	data, _ := json.Marshal(map[string]any{"restoreDb": restoreDB, "user": user, "at": now.UTC()})
	temporary := filepath.Join(s.dir(), ".rollback.request.tmp")
	if err := os.WriteFile(temporary, data, 0o640); err != nil {
		return err
	}
	return os.Rename(temporary, filepath.Join(s.dir(), "rollback.request"))
}
