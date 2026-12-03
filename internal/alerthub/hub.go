package alerthub

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Message is what the hub hands to the notification channels.
type Message struct {
	Kind     string
	Level    string
	Title    string
	Text     string
	Channels []string
	Done     func(channel, name string, err error)
	// Source and Link come from the signal, for channels that lay the
	// alert out (mail explains it by source and links back).
	Source string
	Link   string
	// EventID is the alert centre event the message is about.
	EventID string
}

// Hub routes every alert. All hooks are optional.
type Hub struct {
	Store Store
	// Send delivers a message to the channels and returns how many it
	// went to.
	Send func(Message) int
	// Analyze starts the automatic AI analysis of a firing alert.
	Analyze func(Signal)
	// HostDown reports whether a host is currently unreachable.
	HostDown func(hostID string) bool
	// Ignore drops every alert of a host that must never raise one (a
	// restore drill's throwaway machine).
	Ignore func(hostID string) bool
	// HostLabel names a host and its address for incident titles.
	HostLabel func(hostID string) (name, address string)
	// GroupHold is how long a new alert of a Group waits for others of its
	// group before it is notified (default 45 seconds).
	GroupHold time.Duration
	// Escalation is where unacknowledged alerts go after a while; checked
	// every minute.
	Escalation func(context.Context) Escalation
	// Quiet reports whether an alert of this level stays unsent now (quiet
	// hours); it is recorded and goes into the daily brief.
	Quiet func(level string, now time.Time) bool
	// OnFiring hears every new alert that fires and is not silenced or held
	// back (automatic fixes start here).
	OnFiring func(Event)
	// PolicyStore persists configurable routing, inhibition, flap, on-call, and inbound webhook policies.
	PolicyStore PolicyKV
	// OnChange is called whenever an alert is created, resolved, acknowledged,
	// or closed so real-time subscribers (SSE) can refresh immediately.
	OnChange func(kind string, event Event)
	// Link is where an alert opens in the panel ("" when the panel does not
	// know its address); messages carry it so a phone can open the alert.
	Link func(eventID string) string
	Now  func() time.Time
	// GroupWindow merges repeats of the same alert (default 10 minutes).
	GroupWindow time.Duration
	// StormLimit is how many messages a minute go out one by one; the rest
	// of that minute is sent as one digest (default 8).
	StormLimit int

	mu       sync.Mutex
	keyLocks map[string]*sync.Mutex
	sentAt   []time.Time
	held     []Signal
	flusher  *time.Timer
	groups   map[string]*heldGroup
	released map[string]bool
	flaps    map[string][]time.Time
}

func (h *Hub) lockKey(key string) func() {
	h.mu.Lock()
	if h.keyLocks == nil {
		h.keyLocks = map[string]*sync.Mutex{}
	}
	kl, ok := h.keyLocks[key]
	if !ok {
		kl = &sync.Mutex{}
		h.keyLocks[key] = kl
	}
	h.mu.Unlock()
	kl.Lock()
	return kl.Unlock
}

func (h *Hub) notifyChange(kind string, event Event) {
	if h.OnChange != nil {
		go h.OnChange(kind, event)
	}
}

// Decision says what happened to a signal.
type Decision struct {
	EventID    string `json:"eventId,omitempty"`
	Sent       int    `json:"sent"`
	Silenced   string `json:"silenced,omitempty"`
	Suppressed string `json:"suppressed,omitempty"`
	Grouped    bool   `json:"grouped,omitempty"`
}

func (h *Hub) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h *Hub) link(eventID string) string {
	if h.Link == nil {
		return ""
	}
	return h.Link(eventID)
}

func (h *Hub) groupWindow() time.Duration {
	if h.GroupWindow > 0 {
		return h.GroupWindow
	}
	return 10 * time.Minute
}

func (h *Hub) stormLimit() int {
	if h.StormLimit > 0 {
		return h.StormLimit
	}
	return 8
}

func normalizeLevel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "critical", "danger", "error", "high":
		return Critical
	case "info", "success", "recovery", "resolved", "low":
		return Info
	default:
		return Warning
	}
}

func rank(level string) int {
	switch level {
	case Critical:
		return 3
	case Warning:
		return 2
	default:
		return 1
	}
}

// Fire records a signal and decides whether it reaches anyone.
func (h *Hub) Fire(ctx context.Context, signal Signal) Decision {
	if h == nil {
		return Decision{}
	}
	signal.Source = strings.TrimSpace(signal.Source)
	if signal.Key == "" {
		signal.Key = signal.Title
	}
	rawLevel := strings.ToLower(signal.Level)
	if rawLevel == "recovery" || rawLevel == "resolved" {
		signal.Resolved = true
	}
	if signal.HostID != "" && h.Ignore != nil && h.Ignore(signal.HostID) {
		return Decision{}
	}
	signal.Level = normalizeLevel(signal.Level)
	now := h.now()
	if h.Store == nil {
		return Decision{Sent: h.deliver(signal, now)}
	}
	unlock := h.lockKey(signal.Source + "\x00" + signal.Key)
	defer unlock()
	active, found, err := h.Store.Active(ctx, signal.Source, signal.Key)
	if err != nil {
		log.Printf("alert hub: %v", err)
	}
	silence := h.silenceFor(ctx, signal, now)

	if signal.Resolved {
		decision := Decision{Silenced: silence}
		if !found && err == nil {
			// Nothing open under this key (already closed, or never
			// recorded): a "resolved" message would answer no alert.
			return decision
		}
		if found {
			active.State, active.ResolvedAt, active.LastAt = Resolved, &now, now
			_ = h.Store.SaveEvent(ctx, active)
			h.notifyChange("alert.resolved", active)
			decision.EventID = active.ID
			// An incident's alert: the incident says when all are over.
			if active.IncidentID != "" {
				h.memberResolved(ctx, active.IncidentID, now)
				return decision
			}
			// Only a person who heard about the alert hears it resolved.
			if active.NotifiedAt == nil {
				return decision
			}
		}
		if silence == "" {
			decision.Sent = h.deliver(signal, now)
		}
		return decision
	}

	event := active
	escalated := false
	if found {
		escalated = rank(signal.Level) > rank(active.Level)
		event.Count++
		event.LastAt, event.Text = now, signal.Text
		if escalated || signal.Title != "" {
			event.Title = nonEmpty(signal.Title, event.Title)
		}
		if escalated {
			event.Level = signal.Level
		}
	} else {
		state := Firing
		if signal.Level == Info {
			state = Notice
		}
		event = Event{ID: "alert-" + uuid.NewString(), Source: signal.Source, Key: signal.Key, Level: signal.Level, Title: signal.Title, Text: signal.Text, HostID: signal.HostID, State: state, Count: 1, FirstAt: now, LastAt: now}
	}
	decision := Decision{EventID: event.ID, Silenced: silence}
	event.Silenced, event.Suppressed = silence, ""
	switch {
	case silence != "":
	case signal.HostID != "" && !signal.HostDown && h.HostDown != nil && h.HostDown(signal.HostID):
		event.Suppressed, decision.Suppressed = "host_offline", "host_offline"
	case func() bool {
		if rule := h.matchInhibit(ctx, signal); rule != "" {
			event.Suppressed, decision.Suppressed = "inhibited:"+rule, "inhibited:"+rule
			return true
		}
		return false
	}():
	case !found && signal.Level != Info && h.isFlapping(ctx, signal.Source, signal.Key, now):
		event.Suppressed, decision.Suppressed = "flapping", "flapping"
	case event.IncidentID != "":
		// A repeat of an incident's alert: the incident speaks for it.
		decision.Grouped = true
	case signal.Group != "" && signal.Level != Info && (!found || h.isHeld(event.ID)):
		decision.Grouped = true
		if found {
			break
		}
		if incident, ok := h.openIncident(ctx, signal.Group, now); ok {
			event.IncidentID, event.NotifiedAt = incident.ID, &now
			h.joinIncident(ctx, signal.Group, incident, event)
			break
		}
		// Saved below before the hold can end.
		defer h.hold(signal, event.ID)
	case found && !escalated && event.NotifiedAt != nil && ((event.State == Firing && !signal.Repeat) || now.Sub(*event.NotifiedAt) < h.groupWindow()):
		decision.Grouped = true
	case event.AckAt != nil && !escalated:
		decision.Grouped = true
	case !found && len(signal.Channels) == 0 && h.Quiet != nil && h.Quiet(signal.Level, now):
		event.Suppressed, decision.Suppressed = "quiet", "quiet"
	default:
		if len(signal.Channels) == 0 {
			if routed := h.matchRoutes(ctx, signal); len(routed) > 0 {
				signal.Channels = routed
			}
		}
		signal.Link, signal.EventID = h.link(event.ID), event.ID
		tracked, results := trackDelivery(signal)
		sent, held := h.send(tracked, now)
		decision.Sent = sent
		if held {
			event.Suppressed, decision.Suppressed = "storm", "storm"
		}
		event.NotifiedAt = &now
		if sent > 0 {
			// Saved below before the outcome can change the record.
			eventID := event.ID
			defer func() { go h.followDelivery(eventID, signal, results, sent, 0) }()
		}
		if signal.Level != Info && !signal.NoAI && h.Analyze != nil {
			h.Analyze(signal)
		}
	}
	if err := h.Store.SaveEvent(ctx, event); err != nil {
		log.Printf("alert hub: save: %v", err)
	} else {
		h.notifyChange("alert.firing", event)
	}
	if !found && event.State == Firing && silence == "" && event.Suppressed != "host_offline" && h.OnFiring != nil {
		go h.OnFiring(event)
	}
	return decision
}

// Remind re-sends a firing alert (the host rules' reminder schedule) unless
// it is silenced, acknowledged or its host is offline.
func (h *Hub) Remind(ctx context.Context, signal Signal) int {
	if h == nil || signal.HostID != "" && h.Ignore != nil && h.Ignore(signal.HostID) {
		return 0
	}
	signal.Level = normalizeLevel(signal.Level)
	now := h.now()
	if h.Store != nil {
		if active, found, _ := h.Store.Active(ctx, signal.Source, signal.Key); found && (active.AckAt != nil || active.Suppressed == "host_offline" || active.IncidentID != "") {
			// Held only because its host was offline, and the host is back
			// (A-04): fire it again so the hold ends and the user is told.
			// It used to stay "held: host offline" for good, since only a
			// new signal re-evaluates the hold and reminders skipped it.
			if active.Suppressed == "host_offline" && active.AckAt == nil && active.IncidentID == "" && signal.HostID != "" && h.HostDown != nil && !h.HostDown(signal.HostID) {
				return h.Fire(ctx, signal).Sent
			}
			return 0
		}
	}
	if h.silenceFor(ctx, signal, now) != "" {
		return 0
	}
	if signal.HostID != "" && !signal.HostDown && h.HostDown != nil && h.HostDown(signal.HostID) {
		return 0
	}
	sent, _ := h.send(signal, now)
	return sent
}

func nonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func (h *Hub) silenceFor(ctx context.Context, signal Signal, now time.Time) string {
	if h.Store == nil {
		return ""
	}
	silences, err := h.Store.ListSilences(ctx)
	if err != nil {
		return ""
	}
	for _, silence := range silences {
		if silence.activeAt(now) && silence.matches(signal) {
			return nonEmpty(silence.Name, silence.ID)
		}
	}
	return ""
}

func (h *Hub) deliver(signal Signal, now time.Time) int {
	sent, _ := h.send(signal, now)
	return sent
}

func messageOf(signal Signal) Message {
	kind := signal.Kind
	if kind == "" {
		kind = "alert.firing"
		if signal.Resolved {
			kind = "alert.resolved"
		}
	}
	level := signal.Level
	if signal.Resolved {
		level = "resolved"
	}
	text := signal.Text
	if signal.Link != "" && !signal.Resolved {
		text += "\n\n打开处理 / Open: " + signal.Link
	}
	return Message{Kind: kind, Level: level, Title: signal.Title, Text: text, Channels: signal.Channels, Done: signal.Done, Source: signal.Source, Link: signal.Link, EventID: signal.EventID}
}

// send delivers at once, or holds the signal for the minute's digest when
// too many went out in the last minute. held reports the latter.
func (h *Hub) send(signal Signal, now time.Time) (int, bool) {
	if h.Send == nil {
		return 0, false
	}
	h.mu.Lock()
	recent := h.sentAt[:0]
	for _, at := range h.sentAt {
		if now.Sub(at) < time.Minute {
			recent = append(recent, at)
		}
	}
	h.sentAt = recent
	// A probe that names its channels, or a resolution, is not held: they
	// are rare and the user asked for them specifically.
	if len(h.sentAt) >= h.stormLimit() && len(signal.Channels) == 0 && !signal.Resolved {
		h.held = append(h.held, signal)
		if h.flusher == nil {
			h.flusher = time.AfterFunc(time.Minute, h.flush)
		}
		h.mu.Unlock()
		return 0, true
	}
	h.sentAt = append(h.sentAt, now)
	h.mu.Unlock()
	return h.Send(messageOf(signal)), false
}

// deliveryRetries are the waits before sending again an alert that no channel
// accepted. A channel that is down for a moment must not lose the only message
// about a problem: without this it counts as told and later repeats are merged.
var deliveryRetries = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// deliveryWait bounds how long the channels' answers are awaited (each send has
// its own timeout); no answer counts as delivered.
const deliveryWait = 2 * time.Minute

func trackDelivery(signal Signal) (Signal, chan error) {
	results := make(chan error, 32)
	done := signal.Done
	signal.Done = func(channel, name string, err error) {
		if done != nil {
			done(channel, name, err)
		}
		select {
		case results <- err:
		default:
		}
	}
	return signal, results
}

// followDelivery waits for the channels' answers; if none accepted the alert
// it is marked not notified, so a repeat sends it again, and retried.
func (h *Hub) followDelivery(eventID string, signal Signal, results chan error, sent, attempt int) {
	timeout := time.After(deliveryWait)
	for received := 0; received < sent; received++ {
		select {
		case err := <-results:
			if err == nil {
				if attempt > 0 {
					h.markDelivered(eventID)
				}
				return
			}
		case <-timeout:
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	unlock := h.lockKey(signal.Source + "\x00" + signal.Key)
	event, err := h.Store.GetEvent(ctx, eventID)
	if err != nil {
		unlock()
		return
	}
	event.NotifiedAt = nil
	if attempt >= len(deliveryRetries) {
		event.Suppressed = "undelivered"
		log.Printf("alert hub: %q was not delivered to any channel", signal.Title)
	}
	if err := h.Store.SaveEvent(ctx, event); err != nil {
		log.Printf("alert hub: save: %v", err)
	}
	unlock()
	if attempt >= len(deliveryRetries) {
		return
	}
	time.Sleep(deliveryRetries[attempt])
	current, err := h.Store.GetEvent(context.Background(), eventID)
	// Over, acknowledged, or told by a repeat in the meantime.
	if err != nil || current.State != Firing || current.AckAt != nil || current.NotifiedAt != nil || h.Send == nil {
		return
	}
	tracked, retried := trackDelivery(signal)
	if count := h.Send(messageOf(tracked)); count > 0 {
		h.followDelivery(eventID, signal, retried, count, attempt+1)
	}
}

func (h *Hub) markDelivered(eventID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	event, err := h.Store.GetEvent(ctx, eventID)
	if err != nil || event.NotifiedAt != nil {
		return
	}
	now := h.now()
	event.NotifiedAt = &now
	if err := h.Store.SaveEvent(ctx, event); err != nil {
		log.Printf("alert hub: save: %v", err)
	} else {
		h.notifyChange("alert.firing", event)
	}
}

// recoverHeld sends what a restart took from the minute's digest: held alerts
// are kept in memory. Recent ones only, as older ones were sent before.
func (h *Hub) recoverHeld(ctx context.Context) {
	events, _, err := h.Store.ListEvents(ctx, Filter{State: Firing, Limit: 500})
	if err != nil {
		log.Printf("alert hub: held alerts: %v", err)
		return
	}
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, event := range events {
		if now.Sub(event.LastAt) > 10*time.Minute {
			continue
		}
		isStorm := event.Suppressed == "storm"
		isOrphanHeld := event.NotifiedAt == nil && event.Silenced == "" && event.Suppressed == "" && event.IncidentID == ""
		if !isStorm && !isOrphanHeld {
			continue
		}
		event.Suppressed = ""
		if isOrphanHeld {
			event.NotifiedAt = &now
		}
		if err := h.Store.SaveEvent(ctx, event); err != nil {
			log.Printf("alert hub: save: %v", err)
			continue
		}
		h.held = append(h.held, Signal{Source: event.Source, Key: event.Key, Level: event.Level, Title: event.Title, Text: event.Text, HostID: event.HostID, Link: h.link(event.ID), EventID: event.ID})
	}
	if len(h.held) > 0 && h.flusher == nil {
		h.flusher = time.AfterFunc(time.Minute, h.flush)
	}
}

var digestLine = regexp.MustCompile(`\s+`)

func (h *Hub) flush() {
	h.mu.Lock()
	held := h.held
	h.held, h.flusher = nil, nil
	h.mu.Unlock()
	if len(held) == 0 || h.Send == nil {
		return
	}
	level := Warning
	var lines []string
	for index, signal := range held {
		if signal.Level == Critical {
			level = Critical
		}
		if index < 20 {
			lines = append(lines, fmt.Sprintf("• [%s] %s", signal.Source, digestLine.ReplaceAllString(signal.Title, " ")))
		}
	}
	if len(held) > 20 {
		lines = append(lines, fmt.Sprintf("… %d more / 另有 %d 条", len(held)-20, len(held)-20))
	}
	title := fmt.Sprintf("%d 条告警（合并发送） / %d alerts (grouped)", len(held), len(held))
	h.Send(Message{Kind: "alert.firing", Level: level, Title: title, Text: strings.Join(lines, "\n") + "\n详情见告警中心 / See the alert center for details."})
}

// ---- reading and managing ----

func (h *Hub) List(ctx context.Context, filter Filter) ([]Event, int, error) {
	if h == nil || h.Store == nil {
		return []Event{}, 0, nil
	}
	return h.Store.ListEvents(ctx, filter)
}

// Get reads one alert.
func (h *Hub) Get(ctx context.Context, id string) (Event, error) {
	if h == nil || h.Store == nil {
		return Event{}, ErrNotFound
	}
	return h.Store.GetEvent(ctx, id)
}

// Acknowledge stops reminders and repeats for an alert until it resolves
// or gets worse; one that stays unresolved for days is brought up again
// (remindAcknowledged).
func (h *Hub) Acknowledge(ctx context.Context, id, user string) (Event, error) {
	if h == nil || h.Store == nil {
		return Event{}, ErrNotFound
	}
	event, err := h.Store.GetEvent(ctx, id)
	if err != nil {
		return Event{}, err
	}
	now := h.now()
	event.AckBy, event.AckAt = user, &now
	if event.Source == SourceIncident {
		h.setMembers(ctx, event.ID, func(member *Event) { member.AckBy, member.AckAt = user, &now })
	}
	return event, h.Store.SaveEvent(ctx, event)
}

// Close marks an alert resolved by hand (a source that never reports the
// recovery, or a notice that was dealt with).
func (h *Hub) Close(ctx context.Context, id string) (Event, error) {
	if h == nil || h.Store == nil {
		return Event{}, ErrNotFound
	}
	event, err := h.Store.GetEvent(ctx, id)
	if err != nil {
		return Event{}, err
	}
	now := h.now()
	event.State, event.ResolvedAt = Resolved, &now
	if err := h.Store.SaveEvent(ctx, event); err != nil {
		return event, err
	}
	switch {
	case event.Source == SourceIncident:
		h.setMembers(ctx, event.ID, func(member *Event) { member.State, member.ResolvedAt = Resolved, &now })
	case event.IncidentID != "":
		h.memberResolved(ctx, event.IncidentID, now)
	}
	return event, nil
}

func (h *Hub) Summary(ctx context.Context) Summary {
	summary := Summary{BySource: map[string]int{}}
	if h == nil || h.Store == nil {
		return summary
	}
	items, _, err := h.Store.ListEvents(ctx, Filter{State: Firing, Limit: 500})
	if err != nil {
		return summary
	}
	for _, event := range items {
		if event.IncidentID != "" {
			// Counted once, as its incident.
			continue
		}
		summary.Firing++
		summary.BySource[event.Source]++
		switch event.Level {
		case Critical:
			summary.Critical++
		case Warning:
			summary.Warning++
		}
		if event.AckAt == nil {
			summary.Unacknowledged++
		}
		if event.Silenced != "" {
			summary.Silenced++
		}
	}
	silences, _ := h.Silences(ctx)
	for _, silence := range silences {
		if silence.Active {
			summary.ActiveSilences++
		}
	}
	return summary
}

func (h *Hub) Silences(ctx context.Context) ([]Silence, error) {
	if h == nil || h.Store == nil {
		return []Silence{}, nil
	}
	items, err := h.Store.ListSilences(ctx)
	if err != nil {
		return nil, err
	}
	now := h.now()
	for index := range items {
		items[index].Active = items[index].activeAt(now)
	}
	return items, nil
}

// SaveSilence creates or changes a silence. A one-off silence needs an end;
// a recurring one needs at least one window.
func (h *Hub) SaveSilence(ctx context.Context, input Silence, user string) (Silence, error) {
	if h == nil || h.Store == nil {
		return Silence{}, ErrNotFound
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len([]rune(input.Name)) > 80 {
		return Silence{}, fmt.Errorf("%w: name (1-80 characters)", ErrInvalid)
	}
	windows, err := normalizeWindows(input.Windows)
	if err != nil {
		return Silence{}, err
	}
	input.Windows = windows
	if input.EndsAt == nil && len(input.Windows) == 0 {
		return Silence{}, fmt.Errorf("%w: a silence needs an end time or a maintenance window", ErrInvalid)
	}
	if input.EndsAt != nil && input.StartsAt != nil && !input.EndsAt.After(*input.StartsAt) {
		return Silence{}, fmt.Errorf("%w: the end must be after the start", ErrInvalid)
	}
	if len(input.Match) > 200 || len(input.Sources) > 10 || len(input.HostIDs) > 200 {
		return Silence{}, fmt.Errorf("%w: too many conditions", ErrInvalid)
	}
	now := h.now()
	if input.ID != "" {
		existing, err := h.Store.ListSilences(ctx)
		if err != nil {
			return Silence{}, err
		}
		found := false
		for _, item := range existing {
			if item.ID == input.ID {
				input.CreatedAt, input.CreatedBy, found = item.CreatedAt, item.CreatedBy, true
			}
		}
		if !found {
			return Silence{}, ErrNotFound
		}
	} else {
		input.ID, input.CreatedAt, input.CreatedBy = "silence-"+uuid.NewString()[:8], now, user
	}
	input.UpdatedAt = now
	if err := h.Store.SaveSilence(ctx, input); err != nil {
		return Silence{}, err
	}
	input.Active = input.activeAt(now)
	return input, nil
}

func (h *Hub) DeleteSilence(ctx context.Context, id string) error {
	if h == nil || h.Store == nil {
		return ErrNotFound
	}
	return h.Store.DeleteSilence(ctx, id)
}

// Start purges old entries once a day: resolved alerts after 90 days,
// notices after 30.
func (h *Hub) Start(ctx context.Context) {
	if h == nil || h.Store == nil {
		return
	}
	h.recoverHeld(ctx)
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.releaseEnded(ctx, h.now())
				h.escalate(ctx, h.now())
				h.remindAcknowledged(ctx, h.now())
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			now := h.now()
			if _, err := h.Store.PurgeEvents(ctx, now.AddDate(0, 0, -90), now.AddDate(0, 0, -30)); err != nil {
				log.Printf("alert hub purge: %v", err)
			}
			h.purgeManagedSilences(ctx, now)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// CloseQuiet resolves the warnings of one-off sources (an attack seen, a
// report sent: nothing ever tells they are over) that have not repeated since
// before. Critical alerts stay until someone deals with them.
func (h *Hub) CloseQuiet(ctx context.Context, before time.Time, sources ...string) (int, error) {
	if h == nil || h.Store == nil {
		return 0, nil
	}
	now, resolved := h.now(), 0
	for _, source := range sources {
		items, _, err := h.Store.ListEvents(ctx, Filter{Source: source, State: Firing, Limit: 500})
		if err != nil {
			return resolved, err
		}
		for _, event := range items {
			if event.Level == "critical" || !event.LastAt.Before(before) {
				continue
			}
			event.State, event.ResolvedAt, event.LastAt = Resolved, &now, now
			if err := h.Store.SaveEvent(ctx, event); err != nil {
				return resolved, err
			}
			resolved++
		}
	}
	return resolved, nil
}

// Reconcile resolves open alerts that can no longer close by themselves:
// older copies of an alert that is open more than once (left when the store
// could not find the open one), and alerts of a source whose own state says
// they are over (stillFiring answers for each source it knows; a source it
// does not know is left alone). It returns how many it resolved.
//
// The checks describe the sources at snapshot time: an alert fired or
// repeated since then is newer than the check and is left open.
func (h *Hub) Reconcile(ctx context.Context, snapshot time.Time, stillFiring map[string]func(key string) bool) (int, error) {
	if h == nil || h.Store == nil {
		return 0, nil
	}
	items, _, err := h.Store.ListEvents(ctx, Filter{State: Firing, Limit: 500})
	if err != nil {
		return 0, err
	}
	now := h.now()
	newest := map[string]Event{}
	for _, event := range items {
		group := event.Source + "\x00" + event.Key
		if current, ok := newest[group]; !ok || event.LastAt.After(current.LastAt) {
			newest[group] = event
		}
	}
	withMembers := map[string]bool{}
	for _, event := range items {
		if event.IncidentID != "" {
			withMembers[event.IncidentID] = true
		}
	}
	resolved := 0
	for _, event := range items {
		duplicate := newest[event.Source+"\x00"+event.Key].ID != event.ID
		over := false
		if check, ok := stillFiring[event.Source]; ok && check != nil && event.LastAt.Before(snapshot) {
			over = !check(event.Key)
		}
		if event.Source == SourceIncident && event.LastAt.Before(snapshot) {
			// An incident none of whose alerts fires any more.
			over = !withMembers[event.ID]
		}
		if !duplicate && !over {
			continue
		}
		event.State, event.ResolvedAt, event.LastAt = Resolved, &now, now
		if err := h.Store.SaveEvent(ctx, event); err != nil {
			return resolved, err
		}
		resolved++
	}
	return resolved, nil
}
