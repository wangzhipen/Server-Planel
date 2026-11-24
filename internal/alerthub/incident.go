package alerthub

import (
	"context"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Several hosts that go offline within a minute usually share one cause:
// the network they sit on, an upstream router, or the panel's way to them.
// Their alerts are held for GroupHold; when two or more of a group fired in
// that time they become one incident, which is notified and analysed once,
// stands for them in the list, and resolves (with one message) when the
// last of them does.

// incidentJoinWindow is how long after an incident formed a new alert of
// its group joins it instead of starting over.
const incidentJoinWindow = 10 * time.Minute

type heldGroup struct {
	ids     []string
	signals map[string]Signal
	timer   *time.Timer
}

func (h *Hub) groupHold() time.Duration {
	if h.GroupHold > 0 {
		return h.GroupHold
	}
	return 45 * time.Second
}

// hold keeps a new alert of a group back until the group's hold ends.
func (h *Hub) hold(signal Signal, eventID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.groups == nil {
		h.groups = map[string]*heldGroup{}
	}
	group := h.groups[signal.Group]
	if group == nil {
		name := signal.Group
		group = &heldGroup{signals: map[string]Signal{}}
		group.timer = time.AfterFunc(h.groupHold(), func() { h.flushGroup(name) })
		h.groups[name] = group
	}
	group.ids = append(group.ids, eventID)
	group.signals[eventID] = signal
}

// isHeld reports whether an alert is waiting in a group's hold.
func (h *Hub) isHeld(eventID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, group := range h.groups {
		if _, ok := group.signals[eventID]; ok {
			return true
		}
	}
	return false
}

// flushGroup ends a group's hold: alerts that resolved meanwhile are
// dropped unheard, one alert goes out as itself, more become an incident.
func (h *Hub) flushGroup(name string) {
	h.mu.Lock()
	group := h.groups[name]
	delete(h.groups, name)
	h.mu.Unlock()
	if group == nil || h.Store == nil {
		return
	}
	group.timer.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := h.now()
	members, signals := []Event{}, []Signal{}
	for _, id := range group.ids {
		event, err := h.Store.GetEvent(ctx, id)
		if err != nil || event.State != Firing || event.Silenced != "" || event.NotifiedAt != nil {
			continue
		}
		members, signals = append(members, event), append(signals, group.signals[id])
	}
	switch len(members) {
	case 0:
		return
	case 1:
		event, signal := members[0], signals[0]
		signal.Link = h.link(event.ID)
		_, held := h.send(signal, now)
		event.NotifiedAt = &now
		if held {
			event.Suppressed = "storm"
		}
		h.save(ctx, event)
		if signal.Level != Info && !signal.NoAI && h.Analyze != nil {
			h.Analyze(signal)
		}
		return
	}
	incident := Event{ID: "incident-" + uuid.NewString(), Source: SourceIncident, Key: name + ":" + now.Format(time.RFC3339Nano), State: Firing, FirstAt: members[0].FirstAt, LastAt: now, NotifiedAt: &now}
	h.describeIncident(name, &incident, members)
	h.save(ctx, incident)
	for _, event := range members {
		event.IncidentID, event.NotifiedAt = incident.ID, &now
		h.save(ctx, event)
	}
	signal := Signal{Source: SourceIncident, Key: incident.Key, Level: incident.Level, Title: incident.Title, Text: incident.Text, Link: h.link(incident.ID)}
	if _, held := h.send(signal, now); held {
		incident.Suppressed = "storm"
		h.save(ctx, incident)
	}
	if h.Analyze != nil {
		h.Analyze(signal)
	}
}

// openIncident is the group's incident that formed within the join window
// and is still firing.
func (h *Hub) openIncident(ctx context.Context, group string, now time.Time) (Event, bool) {
	items, _, err := h.Store.ListEvents(ctx, Filter{Source: SourceIncident, State: Firing, Limit: 50})
	if err != nil {
		return Event{}, false
	}
	for _, item := range items {
		if strings.HasPrefix(item.Key, group+":") && now.Sub(item.FirstAt) < incidentJoinWindow {
			return item, true
		}
	}
	return Event{}, false
}

// joinIncident adds a late alert to an open incident without a message:
// the incident is already being dealt with.
func (h *Hub) joinIncident(ctx context.Context, group string, incident Event, event Event) {
	members, _, err := h.Store.ListEvents(ctx, Filter{IncidentID: incident.ID, Limit: 500})
	if err != nil {
		return
	}
	members = append(members, event)
	h.describeIncident(group, &incident, members)
	incident.LastAt = h.now()
	h.save(ctx, incident)
}

// memberResolved closes the incident once none of its alerts fires any
// more, with one recovery message for all of them.
func (h *Hub) memberResolved(ctx context.Context, incidentID string, now time.Time) {
	firing, _, err := h.Store.ListEvents(ctx, Filter{IncidentID: incidentID, State: Firing, Limit: 1})
	if err != nil || len(firing) > 0 {
		return
	}
	incident, err := h.Store.GetEvent(ctx, incidentID)
	if err != nil || incident.State != Firing {
		return
	}
	incident.State, incident.ResolvedAt, incident.LastAt = Resolved, &now, now
	h.save(ctx, incident)
	if incident.NotifiedAt != nil {
		h.send(Signal{Source: SourceIncident, Key: incident.Key, Level: Info, Resolved: true, Title: incident.Title + " · 已恢复 / resolved", Text: "事件中的告警都已恢复。\nEvery alert of this incident has resolved."}, now)
	}
}

// setMembers applies an acknowledgement or a manual close of an incident to
// its alerts.
func (h *Hub) setMembers(ctx context.Context, incidentID string, change func(*Event)) {
	members, _, err := h.Store.ListEvents(ctx, Filter{IncidentID: incidentID, Limit: 500})
	if err != nil {
		return
	}
	for _, member := range members {
		if member.State == Resolved {
			continue
		}
		change(&member)
		h.save(ctx, member)
	}
}

// SetRemediation records the fix run for an alert.
func (h *Hub) SetRemediation(ctx context.Context, id string, remediation Remediation) (Event, error) {
	if h == nil || h.Store == nil {
		return Event{}, ErrNotFound
	}
	event, err := h.Store.GetEvent(ctx, id)
	if err != nil {
		return Event{}, err
	}
	event.Remediation = &remediation
	return event, h.Store.SaveEvent(ctx, event)
}

// Notice sends a message that belongs to no alert (a fix that did not work).
func (h *Hub) Notice(level, title, text string) {
	if h == nil {
		return
	}
	h.send(Signal{Source: "remedy", Key: title, Level: normalizeLevel(level), Title: title, Text: text, Kind: "alert.firing"}, h.now())
}

// Silence kinds the panel manages.
const (
	KindMaintenance = "maintenance"
	KindChange      = "change"
)

// Maintain keeps a host's alerts quiet until until: a host put into
// maintenance, or a change that restarts things on it. An open silence of
// the same kind for the host is extended (never shortened) instead of a
// second one being made. Quiet alerts are still recorded.
func (h *Hub) Maintain(ctx context.Context, hostID, kind, name string, until time.Time, by string) (Silence, error) {
	if h == nil || h.Store == nil {
		return Silence{}, ErrNotFound
	}
	if hostID == "" || (kind != KindMaintenance && kind != KindChange) {
		return Silence{}, fmt.Errorf("%w: host and kind", ErrInvalid)
	}
	now := h.now()
	until = until.UTC()
	if !until.After(now) || until.Sub(now) > 7*24*time.Hour {
		return Silence{}, fmt.Errorf("%w: maintenance lasts up to 7 days", ErrInvalid)
	}
	if silence, ok := h.managedSilence(ctx, hostID, kind, now); ok {
		if silence.EndsAt == nil || silence.EndsAt.Before(until) {
			silence.EndsAt, silence.UpdatedAt = &until, now
			if kind == KindMaintenance {
				silence.Name = name
			}
			if err := h.Store.SaveSilence(ctx, silence); err != nil {
				return Silence{}, err
			}
		}
		silence.Active = silence.activeAt(now)
		return silence, nil
	}
	silence := Silence{ID: "silence-" + uuid.NewString()[:8], Name: name, HostIDs: []string{hostID}, StartsAt: &now, EndsAt: &until, Enabled: true, Kind: kind, CreatedBy: by, CreatedAt: now, UpdatedAt: now}
	if err := h.Store.SaveSilence(ctx, silence); err != nil {
		return Silence{}, err
	}
	silence.Active = true
	return silence, nil
}

// EndMaintenance ends a host's open silence of a kind after grace (a
// restarted Agent needs a moment to report in again).
func (h *Hub) EndMaintenance(ctx context.Context, hostID, kind string, grace time.Duration) error {
	if h == nil || h.Store == nil {
		return ErrNotFound
	}
	now := h.now()
	silence, ok := h.managedSilence(ctx, hostID, kind, now)
	if !ok {
		return nil
	}
	end := now.Add(grace)
	if silence.EndsAt != nil && silence.EndsAt.Before(end) {
		return nil
	}
	silence.EndsAt, silence.UpdatedAt = &end, now
	return h.Store.SaveSilence(ctx, silence)
}

func (h *Hub) managedSilence(ctx context.Context, hostID, kind string, now time.Time) (Silence, bool) {
	items, err := h.Store.ListSilences(ctx)
	if err != nil {
		return Silence{}, false
	}
	for _, item := range items {
		if item.Kind == kind && len(item.HostIDs) == 1 && item.HostIDs[0] == hostID && item.activeAt(now) {
			return item, true
		}
	}
	return Silence{}, false
}

// releaseEnded speaks up for a host whose maintenance or change just ended:
// alerts it kept quiet that still fire are notified now, as if they had
// just fired.
func (h *Hub) releaseEnded(ctx context.Context, now time.Time) {
	silences, err := h.Store.ListSilences(ctx)
	if err != nil {
		return
	}
	for _, silence := range silences {
		if silence.EndsAt == nil || silence.EndsAt.After(now) || now.Sub(*silence.EndsAt) > 10*time.Minute {
			continue
		}
		h.mu.Lock()
		if h.released == nil {
			h.released = map[string]bool{}
		}
		done := h.released[silence.ID]
		h.released[silence.ID] = true
		h.mu.Unlock()
		if done {
			continue
		}
		name := nonEmpty(silence.Name, silence.ID)
		filter := Filter{State: Firing, Limit: 500}
		if len(silence.HostIDs) == 1 {
			filter.HostID = silence.HostIDs[0]
		}
		events, _, err := h.Store.ListEvents(ctx, filter)
		if err != nil {
			continue
		}
		for _, event := range events {
			if (event.Silenced != name && event.Silenced != silence.ID) || event.NotifiedAt != nil || event.IncidentID != "" {
				continue
			}
			signal := Signal{Source: event.Source, Key: event.Key, Level: event.Level, Title: event.Title, Text: event.Text, HostID: event.HostID, Link: h.link(event.ID)}
			if h.silenceFor(ctx, signal, now) != "" {
				continue
			}
			event.Silenced = ""
			_, held := h.send(signal, now)
			event.NotifiedAt = &now
			if held {
				event.Suppressed = "storm"
			}
			h.save(ctx, event)
		}
	}
}

// purgeManagedSilences drops the panel's own silences a day after they
// ended; the ones people made stay until they delete them.
func (h *Hub) purgeManagedSilences(ctx context.Context, now time.Time) {
	items, err := h.Store.ListSilences(ctx)
	if err != nil {
		return
	}
	for _, item := range items {
		if item.Kind != "" && item.EndsAt != nil && item.EndsAt.Before(now.Add(-24*time.Hour)) {
			_ = h.Store.DeleteSilence(ctx, item.ID)
		}
	}
}

// Members lists an incident's alerts.
func (h *Hub) Members(ctx context.Context, incidentID string) []Event {
	if h == nil || h.Store == nil || incidentID == "" {
		return nil
	}
	members, _, err := h.Store.ListEvents(ctx, Filter{IncidentID: incidentID, Limit: 100})
	if err != nil {
		return nil
	}
	return members
}

func (h *Hub) save(ctx context.Context, event Event) {
	if err := h.Store.SaveEvent(ctx, event); err != nil {
		log.Printf("alert hub: save: %v", err)
	}
}

// describeIncident sets the incident's level, count, title and text from
// its alerts.
func (h *Hub) describeIncident(group string, incident *Event, members []Event) {
	incident.Level, incident.Count = Warning, len(members)
	names, addresses := []string{}, []string{}
	for _, member := range members {
		if rank(member.Level) > rank(incident.Level) {
			incident.Level = member.Level
		}
		name, address := member.HostID, ""
		if h.HostLabel != nil && member.HostID != "" {
			if label, addr := h.HostLabel(member.HostID); label != "" {
				name, address = label, addr
			}
		}
		if name == "" {
			name = member.Title
		}
		names, addresses = append(names, name), append(addresses, address)
	}
	shown := names
	if len(shown) > 5 {
		shown = append(append([]string{}, shown[:5]...), fmt.Sprintf("等 %d 台", len(names)))
	}
	if group != GroupHostDown {
		incident.Title = fmt.Sprintf("%d 条相关告警同时触发：%s / %d related alerts at once", len(members), strings.Join(shown, "、"), len(members))
		incident.Text = "这些告警在同一时间触发，可能是同一个原因。\nThese alerts fired together and may share one cause."
		return
	}
	cause, causeEnglish := "疑似网络、上游路由或面板到这些主机的连接出了问题", "likely the network, an upstream router or the panel's link to them"
	if subnet := commonSubnet(addresses); subnet != "" {
		cause, causeEnglish = fmt.Sprintf("它们在同一网段 %s，疑似这个网络或它的出口中断", subnet), fmt.Sprintf("they share the network %s, which is likely down", subnet)
	}
	incident.Title = fmt.Sprintf("%d 台主机同时离线：%s / %d hosts offline at once", len(members), strings.Join(shown, "、"), len(members))
	lines := []string{fmt.Sprintf("这些主机在 1 分钟内先后失联，%s。先检查网络，再逐台查看主机；网络恢复后它们会自动重新上线。", cause), ""}
	for index, name := range names {
		line := "• " + name
		if addresses[index] != "" {
			line += "（" + addresses[index] + "）"
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", fmt.Sprintf("These hosts lost contact within a minute; %s. Check the network first, then the hosts.", causeEnglish))
	incident.Text = strings.Join(lines, "\n")
}

// commonSubnet is the /24 every IPv4 address shares ("192.168.64.x"), if
// there are two or more and they all do.
func commonSubnet(addresses []string) string {
	prefix, count := "", 0
	for _, address := range addresses {
		host := address
		if split, _, err := net.SplitHostPort(address); err == nil {
			host = split
		}
		ip := net.ParseIP(strings.TrimSpace(host)).To4()
		if ip == nil {
			return ""
		}
		current := fmt.Sprintf("%d.%d.%d.x", ip[0], ip[1], ip[2])
		if prefix != "" && current != prefix {
			return ""
		}
		prefix, count = current, count+1
	}
	if count < 2 {
		return ""
	}
	return prefix
}
