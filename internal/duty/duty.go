// Package duty is the panel on duty (design D): what needs the user to
// decide, what the panel handled for them and what it is watching, worked
// out from the panel's own records each time it is asked (no copy of the
// facts is kept), plus a daily handover of the same lists.
package duty

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Groups.
const (
	GroupDecide   = "decide"
	GroupHandled  = "handled"
	GroupWatching = "watching"
)

// Groups in the order the card shows them.
var Groups = []string{GroupDecide, GroupHandled, GroupWatching}

// Actors.
const (
	ActorPerson = "person"
	ActorAI     = "ai"
	ActorPolicy = "policy"
	ActorSystem = "system"
)

// Actions an item offers besides opening it.
const (
	ActionOpen    = "open"
	ActionUndo    = "undo"
	ActionSnooze  = "snooze"
	ActionDismiss = "dismiss"
	ActionConfirm = "confirm" // "that was me" (outside changes)
	ActionReject  = "reject"  // "that was not me"
)

// Ref is what an item is about: the object, its host and where it opens.
type Ref struct {
	Type   string `json:"type"`
	ID     string `json:"id,omitempty"`
	HostID string `json:"hostId,omitempty"`
	Path   string `json:"path,omitempty"`
}

// Item is one line on the card. Kind and Params are the facts; the page
// words them (Title is a plain-text fallback, also used by the handover).
type Item struct {
	Key     string            `json:"key"`
	Group   string            `json:"group"`
	Kind    string            `json:"kind"`
	Level   string            `json:"level,omitempty"` // critical | warning | info
	Title   string            `json:"title"`
	Params  map[string]string `json:"params,omitempty"`
	Ref     Ref               `json:"ref"`
	Actor   string            `json:"actor"`
	At      time.Time         `json:"at"`
	Actions []string          `json:"actions"`
	// Undo is the request that undoes a handled item, when it has one.
	Undo *Undo `json:"undo,omitempty"`
	// NoStreak: the item does not break the days-without-you count (a
	// step-up suggestion is not something going wrong).
	NoStreak bool `json:"-"`
	// AdminOnly items are not shown to members.
	AdminOnly bool `json:"-"`
}

// Undo is the existing request that undoes an item.
type Undo struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// Viewer is who asks: items on hosts they cannot reach are left out, and a
// read-only account cannot act on any.
type Viewer struct {
	UserID   string
	Role     string
	CanHost  func(hostID string) bool
	ReadOnly bool
}

func (v Viewer) admin() bool { return v.Role == "admin" }

// Source reads one kind of fact. It returns items of any group; a source
// that cannot be read returns an error and is reported as unread.
type Source struct {
	Name string
	Read func(ctx context.Context, now time.Time) ([]Item, error)
}

// ViewerSource reads facts that belong to the person asking (the AI
// changes waiting for them, the changes the AI made for them). It is read
// on every request and is not cached.
type ViewerSource struct {
	Name string
	Read func(ctx context.Context, viewer Viewer, now time.Time) ([]Item, error)
}

// GroupView is one group on the card.
type GroupView struct {
	Group string `json:"group"`
	Items []Item `json:"items"`
	// Total is how many there are; More how many are not listed.
	Total int `json:"total"`
	More  int `json:"more"`
}

// Feed is the whole card.
type Feed struct {
	Groups []GroupView `json:"groups"`
	// Streak is how many days in a row nothing new needed the user (0:
	// something did today, or the count has not started).
	Streak int `json:"streak"`
	// DefaultOpen is the group the card opens with (the usage profile's).
	DefaultOpen string `json:"defaultOpen"`
	// Unread names the sources that could not be read: their state is
	// unknown, which is not the same as fine.
	Unread      []string  `json:"unread"`
	GeneratedAt time.Time `json:"generatedAt"`
	ReadOnly    bool      `json:"readOnly"`
}

// MaxPerGroup bounds each group; the rest are counted.
const MaxPerGroup = 50

// cacheFor keeps one computation for a burst of requests.
const cacheFor = 15 * time.Second

// SnoozeFor is how long "later" hides an item.
const SnoozeFor = 24 * time.Hour

var (
	ErrInvalid  = errors.New("invalid duty item")
	ErrReadOnly = errors.New("a read-only account cannot change duty items")
)

type Service struct {
	Sources       []Source
	ViewerSources []ViewerSource
	State         StateStore
	// Profile is the usage profile (personal, studio, business).
	Profile  func(ctx context.Context) string
	Now      func() time.Time
	Location *time.Location

	mu       sync.Mutex
	cached   []Item
	unread   []string
	cachedAt time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) location() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.Local
}

// Invalidate drops the cached computation (after an event the card should
// show at once).
func (s *Service) Invalidate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cachedAt = time.Time{}
	s.mu.Unlock()
}

// all reads every source (cached for 15 seconds).
func (s *Service) all(ctx context.Context) ([]Item, []string) {
	now := s.now()
	s.mu.Lock()
	if !s.cachedAt.IsZero() && now.Sub(s.cachedAt) < cacheFor {
		items, unread := s.cached, s.unread
		s.mu.Unlock()
		return items, unread
	}
	s.mu.Unlock()
	items, unread := []Item{}, []string{}
	type result struct {
		name  string
		items []Item
		err   error
	}
	results := make(chan result, len(s.Sources))
	pending := make(map[string]bool, len(s.Sources))
	for _, source := range s.Sources {
		pending[source.Name] = true
		go func(source Source) {
			defer func() {
				if recovered := recover(); recovered != nil {
					results <- result{name: source.Name, err: errors.New("source failed")}
				}
			}()
			readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			list, err := source.Read(readCtx, now)
			results <- result{name: source.Name, items: list, err: err}
		}(source)
	}
	deadline := time.NewTimer(9 * time.Second)
	defer deadline.Stop()
collect:
	for range s.Sources {
		select {
		case item := <-results:
			delete(pending, item.name)
			if item.err != nil {
				unread = append(unread, item.name)
				continue
			}
			items = append(items, item.items...)
		case <-deadline.C:
			break collect
		case <-ctx.Done():
			break collect
		}
	}
	for name := range pending {
		unread = append(unread, name)
	}
	sort.Strings(unread)
	items = normalize(items)
	s.mu.Lock()
	s.cached, s.unread, s.cachedAt = items, unread, now
	s.mu.Unlock()
	return items, unread
}

// normalize fills defaults, drops duplicate keys and sorts: the most
// pressing first in "decide", the newest first elsewhere.
func normalize(items []Item) []Item {
	seen := map[string]bool{}
	out := []Item{}
	for _, item := range items {
		item.Key = cleanKey(item.Key)
		if item.Key == "" || seen[item.Key] {
			continue
		}
		seen[item.Key] = true
		if item.Actor == "" {
			item.Actor = ActorSystem
		}
		if item.Actions == nil {
			item.Actions = []string{}
		}
		if item.Params == nil {
			item.Params = map[string]string{}
		}
		out = append(out, item)
	}
	rank := map[string]int{"critical": 0, "warning": 1, "info": 2, "": 2}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Group == GroupDecide && out[j].Group == GroupDecide && rank[out[i].Level] != rank[out[j].Level] {
			return rank[out[i].Level] < rank[out[j].Level]
		}
		return out[i].At.After(out[j].At)
	})
	return out
}

// cleanKey keeps a key usable in a URL path segment.
func cleanKey(key string) string {
	key = strings.TrimSpace(key)
	key = strings.NewReplacer("/", "_", "?", "_", "#", "_", "%", "_", " ", "_").Replace(key)
	if len(key) > 300 {
		key = key[:300]
	}
	return key
}

// Feed is the card for one viewer.
func (s *Service) Feed(ctx context.Context, viewer Viewer) (Feed, error) {
	items, unread := s.all(ctx)
	mine, unreadMine := s.mine(ctx, viewer)
	if len(mine) > 0 {
		items = normalize(append(append([]Item{}, items...), mine...))
	}
	unread = append(append([]string{}, unread...), unreadMine...)
	now := s.now()
	states := map[string]State{}
	if s.State != nil {
		list, err := s.State.States(ctx)
		if err != nil {
			return Feed{}, err
		}
		for _, item := range list {
			states[item.Key] = item
		}
	}
	feed := Feed{Groups: []GroupView{}, Unread: unread, GeneratedAt: now, ReadOnly: viewer.ReadOnly}
	byGroup := map[string][]Item{}
	for _, item := range items {
		if item.AdminOnly && !viewer.admin() {
			continue
		}
		if item.Ref.HostID != "" && viewer.CanHost != nil && !viewer.CanHost(item.Ref.HostID) {
			continue
		}
		if state, ok := states[item.Key]; ok && (state.Dismissed || state.SnoozedUntil.After(now)) {
			continue
		}
		if viewer.ReadOnly {
			item.Actions, item.Undo = []string{ActionOpen}, nil
		}
		byGroup[item.Group] = append(byGroup[item.Group], item)
	}
	for _, group := range Groups {
		list := byGroup[group]
		view := GroupView{Group: group, Items: list, Total: len(list)}
		if view.Items == nil {
			view.Items = []Item{}
		}
		if len(list) > MaxPerGroup {
			view.Items, view.More = list[:MaxPerGroup], len(list)-MaxPerGroup
		}
		feed.Groups = append(feed.Groups, view)
	}
	profile := ""
	if s.Profile != nil {
		profile = s.Profile(ctx)
	}
	// Personal use opens on what the panel handled, unless something waits
	// on a decision: that is never hidden behind a tab.
	feed.DefaultOpen = GroupDecide
	if (profile == "" || profile == "personal") && !feed.waiting() {
		feed.DefaultOpen = GroupHandled
	}
	if s.State != nil {
		feed.Streak = s.streak(ctx, now)
	}
	return feed, nil
}

// mine reads the viewer's own items.
func (s *Service) mine(ctx context.Context, viewer Viewer) ([]Item, []string) {
	items, unread := []Item{}, []string{}
	if viewer.UserID == "" {
		return items, unread
	}
	now := s.now()
	for _, source := range s.ViewerSources {
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		list, err := source.Read(readCtx, viewer, now)
		cancel()
		if err != nil {
			unread = append(unread, source.Name)
			continue
		}
		items = append(items, list...)
	}
	return items, unread
}

// Item finds one item the viewer could see by key (for actions on it),
// before host filtering.
func (s *Service) Item(ctx context.Context, viewer Viewer, key string) (Item, bool) {
	items, _ := s.all(ctx)
	mine, _ := s.mine(ctx, viewer)
	for _, item := range normalize(append(append([]Item{}, items...), mine...)) {
		if item.Key == key {
			return item, true
		}
	}
	return Item{}, false
}

// Snooze hides an item for a day, for everyone.
func (s *Service) Snooze(ctx context.Context, viewer Viewer, key, reason string) (State, error) {
	return s.setState(ctx, viewer, key, reason, false)
}

// Dismiss hides an item for good, for everyone, and records who did it. A
// later event of the same kind has another key and shows again.
func (s *Service) Dismiss(ctx context.Context, viewer Viewer, key, reason string) (State, error) {
	return s.setState(ctx, viewer, key, reason, true)
}

func (s *Service) setState(ctx context.Context, viewer Viewer, key, reason string, dismiss bool) (State, error) {
	if viewer.ReadOnly {
		return State{}, ErrReadOnly
	}
	if s.State == nil {
		return State{}, errors.New("duty state is unavailable")
	}
	key = cleanKey(key)
	item, ok := s.Item(ctx, viewer, key)
	if !ok {
		return State{}, ErrInvalid
	}
	if item.AdminOnly && !viewer.admin() || item.Ref.HostID != "" && viewer.CanHost != nil && !viewer.CanHost(item.Ref.HostID) {
		return State{}, ErrInvalid
	}
	now := s.now()
	state := State{Key: key, Dismissed: dismiss, Reason: clip(strings.TrimSpace(reason), 500), By: viewer.UserID, At: now}
	if !dismiss {
		state.SnoozedUntil = now.Add(SnoozeFor)
	}
	if err := s.State.SaveState(ctx, state); err != nil {
		return State{}, err
	}
	return state, nil
}

// Observe records which "decide" items are new (for the days-without-you
// count). The panel calls it on a timer, with every item in view.
func (s *Service) Observe(ctx context.Context) {
	if s == nil || s.State == nil {
		return
	}
	items, _ := s.all(ctx)
	now := s.now()
	keys := []string{}
	for _, item := range items {
		if item.Group == GroupDecide && !item.NoStreak {
			keys = append(keys, item.Key)
		}
	}
	_ = s.State.Seen(ctx, keys, now)
}

// streak counts the whole days since the last day something new needed
// the user (today included when nothing did today).
func (s *Service) streak(ctx context.Context, now time.Time) int {
	last, started, err := s.State.LastSeen(ctx)
	if err != nil || started.IsZero() {
		return 0
	}
	location := s.location()
	day := func(at time.Time) time.Time {
		local := at.In(location)
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	}
	today := day(now)
	from := day(started)
	if !last.IsZero() {
		from = day(last).AddDate(0, 0, 1)
	}
	if from.After(today) {
		return 0
	}
	days := 0
	for cursor := from; !cursor.After(today); cursor = cursor.AddDate(0, 0, 1) {
		days++
		if days > 3650 {
			break
		}
	}
	return days
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && (value[cut]&0xC0) == 0x80 {
		cut--
	}
	return value[:cut]
}

// waiting reports whether anything needs a decision.
func (feed Feed) waiting() bool {
	for _, group := range feed.Groups {
		if group.Group == GroupDecide && group.Total > 0 {
			return true
		}
	}
	return false
}
