package api

import (
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

// assetSubject names an inventory entry briefly: "kernel", "disk /data",
// "eth0", "nginx".
func assetSubject(change inventory.Change) string {
	key := change.Key
	switch change.Category {
	case "system":
		return strings.ReplaceAll(key, "_", " ")
	case "cpu":
		return "CPU " + key
	case "memory":
		if key == "swap_total_bytes" {
			return "swap"
		}
		return "memory"
	case "disk":
		return "disk " + key
	case "network":
		for _, prefix := range []string{"interface:", "route:", "dns:"} {
			if strings.HasPrefix(key, prefix) {
				name := strings.TrimPrefix(key, prefix)
				if prefix == "interface:" {
					return name
				}
				return strings.TrimSuffix(prefix, ":") + " " + name
			}
		}
	}
	return key
}

// assetTitle is one line for a timeline: "资产变更 / Asset change: kernel 6.8.0-40 → 6.8.0-45".
func assetTitle(change inventory.Change) string {
	subject := assetSubject(change)
	switch change.Kind {
	case "added":
		return "新增资产 / Asset added: " + clipText(subject+" "+change.After, 200)
	case "removed":
		return "资产移除 / Asset removed: " + clipText(subject+" "+change.Before, 200)
	}
	return "资产变更 / Asset change: " + clipText(subject+" "+change.Before+" → "+change.After, 200)
}

// assetItems turns the asset changes between from and to into timeline entries.
func assetItems(changes []inventory.Change, from, to time.Time, hostID string) []TimelineItem {
	items := []TimelineItem{}
	for _, change := range changes {
		if change.ChangedAt.Before(from) || change.ChangedAt.After(to) {
			continue
		}
		detail := "Agent"
		if change.Source == "outside" {
			detail = "Agent · 面板外的改动 / made outside the panel"
		}
		items = append(items, TimelineItem{At: change.ChangedAt, Kind: "change", Title: assetTitle(change), Detail: detail, HostID: hostID})
	}
	return items
}
