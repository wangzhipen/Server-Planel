// Package changelog is what changed in each release, in Chinese and English,
// for the panel, the Agent and the Windows client. It is built into the
// panel and served to the client's updater and the Agent upgrade screen.
package changelog

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strconv"
)

//go:embed changelog.json
var raw []byte

// Item is one change. Area is panel, agent or client. Path, for a panel
// change, is the in-panel address where the feature lives ("/websites"); the
// panel's what's-new dialog links to it.
type Item struct {
	Area string `json:"area"`
	Path string `json:"path,omitempty"`
	ZH   string `json:"zh"`
	EN   string `json:"en"`
}

// Entry is one release, newest first in the file.
type Entry struct {
	Release int    `json:"release"`
	Date    string `json:"date"`
	Items   []Item `json:"items"`
}

var entries = func() []Entry {
	var list []Entry
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil
	}
	return list
}()

// JSON is the file as served.
func JSON() []byte { return raw }

// Entries returns every release.
func Entries() []Entry { return entries }

// Since returns the releases after from up to and including to (0: no upper
// bound) that changed the given areas, newest first, with only those items.
func Since(from, to int, areas ...string) []Entry {
	want := map[string]bool{}
	for _, area := range areas {
		want[area] = true
	}
	result := []Entry{}
	for _, entry := range entries {
		if entry.Release <= from || (to > 0 && entry.Release > to) {
			continue
		}
		items := []Item{}
		for _, item := range entry.Items {
			if len(want) == 0 || want[item.Area] {
				items = append(items, item)
			}
		}
		if len(items) > 0 {
			result = append(result, Entry{Release: entry.Release, Date: entry.Date, Items: items})
		}
	}
	return result
}

var (
	panelRelease  = regexp.MustCompile(`-r(\d+)`)
	clientRelease = regexp.MustCompile(`^\d+\.\d+\.(\d+)$`)
)

// ReleaseOf reads the release number from a version: "2.0.325" (client) or
// "v1.1.0-16fd5c87-r325" (panel and Agent). 0 when there is none.
func ReleaseOf(version string) int {
	match := panelRelease.FindStringSubmatch(version)
	if match == nil {
		match = clientRelease.FindStringSubmatch(version)
	}
	if match == nil {
		return 0
	}
	value, _ := strconv.Atoi(match[1])
	return value
}
