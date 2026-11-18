package changetrack

import (
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

// HostEvidence is a host audit event (log audit) seen as the cause of a
// change: the host's own logs saying who did it and from where.
type HostEvidence struct {
	ID     string
	Kind   string
	Actor  string
	Origin string
	Target string
	At     time.Time
	// Attribution of the event: "panel" (a panel command), "session" (a
	// panel terminal session), "system" or "outside"; UserID is the panel
	// user for the first two.
	AttrKind string
	UserID   string
}

// evidenceKinds are the host event kinds that can explain a change of each
// category.
var evidenceKinds = map[string][]string{
	"account":   {"account_created", "account_deleted", "account_changed", "group_changed"},
	"unit":      {"service_installed"},
	"cron":      {"task_created"},
	"software":  {"package_changed"},
	"package":   {"package_changed"},
	"container": {"container_lifecycle", "container_exec"},
	"docker":    {"container_lifecycle", "volume_removed", "image_removed"},
}

// Corroborate fills in, for changes Attribute left as outside, what the
// host's own logs say: the event that made the change, who and from where
// (as a hint). When the event was a panel command or happened in a panel
// terminal session, the change was the panel's after all.
func Corroborate(changes []inventory.Change, evidence []HostEvidence, at time.Time) []inventory.Change {
	if len(evidence) == 0 {
		return changes
	}
	for index, change := range changes {
		if change.Source != SourceOutside || change.HostEventID != "" {
			continue
		}
		best, ok := matchEvidence(change, evidence, at)
		if !ok {
			continue
		}
		change.HostEventID = best.ID
		switch best.AttrKind {
		case "panel", "session":
			change.Source, change.ActorKind, change.ActorID = SourcePanel, ActorPerson, best.UserID
			change.Sensitive, change.Hint, change.AckState = false, "", ""
		default:
			change.Hint = evidenceHint(best)
		}
		changes[index] = change
	}
	return changes
}

func matchEvidence(change inventory.Change, evidence []HostEvidence, at time.Time) (HostEvidence, bool) {
	kinds := evidenceKinds[change.Category]
	if len(kinds) == 0 {
		return HostEvidence{}, false
	}
	object := strings.ToLower(changeObject(change))
	var best HostEvidence
	found := false
	for _, item := range evidence {
		if item.At.Before(at.Add(-WindowBefore)) || item.At.After(at.Add(WindowAfter)) || !contains(kinds, item.Kind) {
			continue
		}
		// The event must name what changed: the user, the unit, the
		// package, the container.
		target := strings.ToLower(item.Target)
		if len(object) < 2 || len(target) < 2 || !(strings.Contains(object, target) || strings.Contains(target, object)) {
			continue
		}
		if !found || item.At.After(best.At) {
			best, found = item, true
		}
	}
	return best, found
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// evidenceHint says who did it, in the host's own words: "root (from
// 203.0.113.9) · account_created backup".
func evidenceHint(item HostEvidence) string {
	who := item.Actor
	if who == "" {
		who = "?"
	}
	if item.Origin != "" {
		who += " (" + item.Origin + ")"
	}
	return "主机日志 / host log: " + who + " · " + item.Kind + " " + item.Target
}
