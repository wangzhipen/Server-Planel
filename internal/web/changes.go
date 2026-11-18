package web

import (
	"context"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/changetrack"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/security"
)

// wireChangeTracking makes new asset and state changes say who made them
// (design C): the panel (with the audit record), the system, or someone
// outside the panel.
func wireChangeTracking(services *Services) {
	if services.Inventory == nil {
		return
	}
	if services.ChangeRules == nil && services.Database != nil {
		services.ChangeRules = changetrack.NewSQLRuleStore(services.Database)
	}
	rules, recorder, pilot := services.ChangeRules, services.Audit, services.Autopilot
	services.Inventory.WithAttributor(func(ctx context.Context, hostID string, changes []inventory.Change, items []inventory.Item, at time.Time) []inventory.Change {
		events := []audit.Event{}
		if recorder != nil {
			list, err := recorder.List(ctx, audit.Filter{HostID: hostID, Since: at.Add(-changetrack.WindowBefore), Until: at.Add(changetrack.WindowAfter), IncludeSystem: true, Limit: 500})
			if err != nil {
				log.Printf("changes: audit for %s: %v", hostID, err)
			}
			events = list
		}
		ignore := []changetrack.IgnoreRule{}
		if rules != nil {
			if list, err := rules.Rules(ctx, hostID); err == nil {
				ignore = list
			}
		}
		profile := ""
		if pilot != nil {
			profile = pilot.Settings(ctx).Profile
		}
		for index := range changes {
			changes[index].HostID = hostID
		}
		attributed := changetrack.Attribute(changes, items, events, ignore, profile, at)
		// What the host's own logs say about outside changes (log audit LA2).
		if logs := services.LogAudit; logs != nil {
			found, attributions, err := logs.Evidence(ctx, hostID, at.Add(-changetrack.WindowBefore), at.Add(changetrack.WindowAfter))
			if err != nil {
				log.Printf("changes: host logs for %s: %v", hostID, err)
			}
			evidence := make([]changetrack.HostEvidence, 0, len(found))
			for _, event := range found {
				attribution := attributions[event.ID]
				evidence = append(evidence, changetrack.HostEvidence{ID: event.ID, Kind: event.Kind, Actor: event.Actor, Origin: event.Origin, Target: event.Target, At: event.At, AttrKind: attribution.Kind, UserID: attribution.UserID})
			}
			attributed = changetrack.Corroborate(attributed, evidence, at)
		}
		return attributed
	})
}

// reportOutsideChange files a security event for changes nobody owns up to;
// the security center suggests what to do (login records, rotate keys,
// isolate), and nothing runs by itself.
func reportOutsideChange(center *security.Service) func(ctx context.Context, host hosts.Host, changes []inventory.Change, by hosts.User) (string, error) {
	return func(ctx context.Context, host hosts.Host, changes []inventory.Change, by hosts.User) (string, error) {
		if center == nil || len(changes) == 0 {
			return "", nil
		}
		first := changes[0]
		name := host.Name
		if name == "" {
			name = host.ID
		}
		keys := []string{}
		for _, change := range changes {
			keys = append(keys, change.Category+" "+change.Key)
		}
		evidence := map[string]string{"changeId": first.ID, "category": first.Category, "key": first.Key, "foundAt": first.ChangedAt.UTC().Format(time.RFC3339), "deniedBy": by.ID}
		if first.Hint != "" {
			evidence["loggedIn"] = first.Hint
		}
		event, _, err := center.Record(ctx, security.Event{
			Rule: "change.outside.denied", Severity: security.High, Category: security.CategorySystem, HostID: host.ID,
			Title:       "面板外的改动没有人认领 / Change made outside the panel that nobody owns: " + name,
			Detail:      strings.Join(keys, "\n") + "\n\n查看登录记录，必要时轮换密钥或隔离主机。 / Check the login records; rotate keys or isolate the host if needed.",
			Fingerprint: "change.outside.denied|" + host.ID + "|" + first.ID,
			Evidence:    evidence,
		})
		return event.ID, err
	}
}

// changeItems are the duty card's outside changes: sensitive ones nobody
// answered (needs your decision), the rest for a day (watching). Changes of
// one kind found together are one item.
func changeItems(ctx context.Context, log inventory.ChangeLog, name func(string) string, now time.Time) ([]duty.Item, error) {
	pending, err := log.Pending(ctx, now.Add(-7*24*time.Hour))
	if err != nil {
		return nil, err
	}
	type group struct {
		first inventory.Change
		ids   []string
		count int
	}
	groups := map[string]*group{}
	order := []string{}
	for _, change := range pending {
		if !change.Sensitive && now.Sub(change.ChangedAt) > 24*time.Hour {
			continue
		}
		key := change.HostID + "|" + change.Category + "|" + strconv.FormatBool(change.Sensitive) + "|" + change.ChangedAt.UTC().Format(time.RFC3339Nano)
		if groups[key] == nil {
			groups[key] = &group{first: change}
			order = append(order, key)
		}
		groups[key].ids = append(groups[key].ids, change.ID)
		groups[key].count++
	}
	sort.Strings(order)
	out := []duty.Item{}
	for _, key := range order {
		item := groups[key]
		change := item.first
		what := change.Category + " " + change.Key
		if item.count > 1 {
			what += " +" + strconv.Itoa(item.count-1)
		}
		params := map[string]string{"what": what, "host": name(change.HostID), "category": change.Category, "key": change.Key, "kind": change.Kind, "hint": change.Hint, "count": strconv.Itoa(item.count)}
		ref := duty.Ref{Type: "change", ID: change.ID, HostID: change.HostID, Path: "/hosts?hostId=" + url.QueryEscape(change.HostID) + "&detail=assets"}
		if change.Sensitive {
			row := duty.New(duty.GroupDecide, duty.KindChangeSensitive, "change:"+change.ID, params)
			row.Level, row.Ref, row.At = "warning", ref, change.ChangedAt
			row.Actions = []string{duty.ActionConfirm, duty.ActionReject}
			out = append(out, row)
			continue
		}
		row := duty.New(duty.GroupWatching, duty.KindChangeOutside, "change:"+change.ID, params)
		row.Ref, row.At = ref, change.ChangedAt
		out = append(out, row)
	}
	return out, nil
}

// StoredChanges is the AI's recent_changes view of the recorded changes on
// a host the user can see, newest first, with who made each one.
func (s *Server) StoredChanges(ctx context.Context, userID, role, hostID string, since time.Time) ([]map[string]any, error) {
	if s == nil || s.services.Inventory == nil {
		return nil, inventory.ErrNoChangeLog
	}
	if s.services.Hosts != nil {
		if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: userID, Role: role}, hostID); err != nil {
			return nil, err
		}
	}
	changes, err := s.services.Inventory.QueryChanges(ctx, inventory.ChangeQuery{HostID: hostID, Since: since, Limit: 80})
	if err != nil {
		return nil, err
	}
	return changeRows(changes), nil
}

func changeRows(changes []inventory.Change) []map[string]any {
	rows := make([]map[string]any, 0, len(changes))
	for _, change := range changes {
		row := map[string]any{"at": change.ChangedAt.UTC().Format(time.RFC3339), "category": change.Category, "key": change.Key, "kind": change.Kind, "before": clipChange(change.Before), "after": clipChange(change.After), "source": change.Source}
		for name, value := range map[string]string{"actor": change.ActorKind, "auditId": change.AuditID, "ackState": change.AckState, "ackNote": change.AckNote, "loggedIn": change.Hint} {
			if value != "" {
				row[name] = value
			}
		}
		if change.Sensitive {
			row["sensitive"] = true
		}
		rows = append(rows, row)
	}
	return rows
}

func clipChange(value string) string {
	if len(value) > 160 {
		return value[:160] + "…"
	}
	return value
}
