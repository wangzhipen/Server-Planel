package remedy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

// The trust ladder (design T): each category climbs suggest → dry run →
// automatic on its track record. The panel only suggests a step up, with
// the evidence, and an administrator takes it; a step down the panel takes
// by itself the moment an automatic fix does not work.

// LadderSettings are the thresholds of the step-up suggestions. Zero values
// take the defaults of the panel's usage profile (DefaultLadder).
type LadderSettings struct {
	// Suggest shows step-up suggestions (off by default for a company).
	Suggest *bool `json:"suggest,omitempty"`
	// suggest → dry run: ManualRuns manual fixes in ManualDays, all verified.
	ManualRuns int `json:"manualRuns,omitempty"`
	ManualDays int `json:"manualDays,omitempty"`
	// dry run → automatic: DryRuns dry runs over at least DryRunDays days
	// that agreed with the manual fix that followed at least Agreement
	// percent of the time, or ManualStreak manual fixes in a row verified.
	DryRuns      int `json:"dryRuns,omitempty"`
	DryRunDays   int `json:"dryRunDays,omitempty"`
	Agreement    int `json:"agreement,omitempty"`
	ManualStreak int `json:"manualStreak,omitempty"`
	// A host joins an automatic category after HostStreak manual fixes in
	// a row on it were verified.
	HostStreak int `json:"hostStreak,omitempty"`
}

// Usage profiles: the defaults for individuals, small studios and small
// companies (the interface is the same for all three).
const (
	ProfilePersonal = "personal"
	ProfileStudio   = "studio"
	ProfileBusiness = "business"
)

// DefaultLadder is the profile's thresholds.
func DefaultLadder(profile string) LadderSettings {
	suggest := profile != ProfileBusiness
	value := LadderSettings{Suggest: &suggest, ManualRuns: 3, ManualDays: 30, DryRuns: 5, DryRunDays: 7, Agreement: 80, ManualStreak: 5, HostStreak: 3}
	if profile == ProfileBusiness {
		value.DryRuns, value.DryRunDays = 10, 14
	}
	return value
}

// WithDefaults fills the thresholds left at zero from the profile and
// bounds the rest.
func (l LadderSettings) WithDefaults(profile string) LadderSettings {
	base := DefaultLadder(profile)
	if l.Suggest == nil {
		l.Suggest = base.Suggest
	}
	pick := func(value, fallback, low, high int) int {
		if value < low || value > high {
			return fallback
		}
		return value
	}
	l.ManualRuns = pick(l.ManualRuns, base.ManualRuns, 1, 50)
	l.ManualDays = pick(l.ManualDays, base.ManualDays, 1, 90)
	l.DryRuns = pick(l.DryRuns, base.DryRuns, 1, 100)
	l.DryRunDays = pick(l.DryRunDays, base.DryRunDays, 1, 90)
	l.Agreement = pick(l.Agreement, base.Agreement, 50, 100)
	l.ManualStreak = pick(l.ManualStreak, base.ManualStreak, 1, 50)
	l.HostStreak = pick(l.HostStreak, base.HostStreak, 1, 50)
	return l
}

// HostsFor is where a category may run by itself: its own hosts once it
// was stepped up with a host list, the shared list otherwise.
func (a Autonomy) HostsFor(category string) []string {
	if hosts, ok := a.CategoryHosts[category]; ok {
		return hosts
	}
	return a.Hosts
}

func modeRank(mode string) int {
	switch mode {
	case ModeAuto:
		return 2
	case ModeDryRun:
		return 1
	}
	return 0
}

// Reasons of a ladder change (the page words them).
const (
	ReasonPromote       = "promote"
	ReasonManual        = "manual"
	ReasonSettings      = "settings"
	ReasonAutoFailed    = "auto_failed"
	ReasonAutoUnresolve = "auto_unresolved"
	ReasonAutoUndone    = "auto_undone"
	ReasonRepeated      = "repeated"
)

// PolicyActor is who the panel's own ladder changes are recorded as.
const PolicyActor = "policy"

// trackWindow is how far back the track record goes.
const trackWindow = 90 * 24 * time.Hour

// Suggestion is a step up the record supports.
type Suggestion struct {
	To string `json:"to"`
	// Rule: "manual" (suggest → dry run), "dryrun" or "streak" (→ automatic),
	// "host" (another host for an automatic category).
	Rule string `json:"rule"`
	// Hosts the step applies to (the category's hosts after it).
	Hosts []string `json:"hosts"`
	// AddHosts are the hosts a "host" suggestion adds.
	AddHosts []string `json:"addHosts,omitempty"`
	// Evidence: how many fixes, verified, the slowest recovery in minutes,
	// the period in days and the agreement in percent.
	Count      int `json:"count"`
	Verified   int `json:"verified"`
	MaxMinutes int `json:"maxMinutes"`
	Days       int `json:"days"`
	Agreement  int `json:"agreement,omitempty"`
}

// Breakdown is the record of one runbook or host in a category.
type Breakdown struct {
	ID       string `json:"id"`
	Runs     int    `json:"runs"`
	Verified int    `json:"verified"`
	Problems int    `json:"problems"`
}

// CategoryTrack is a category's record over the last 90 days.
type CategoryTrack struct {
	Category      string       `json:"category"`
	Mode          string       `json:"mode"`
	Risk          string       `json:"risk"`
	Hosts         []string     `json:"hosts"`
	Runs          int          `json:"runs"`
	Verified      int          `json:"verified"`
	Unresolved    int          `json:"unresolved"`
	Failed        int          `json:"failed"`
	Undone        int          `json:"undone"`
	Cancelled     int          `json:"cancelled"`
	MedianMinutes float64      `json:"medianMinutes"`
	DryRuns       int          `json:"dryRuns"`
	Followed      int          `json:"followed"`
	Agreement     int          `json:"agreement"` // percent; -1 when no dry run was followed
	Suggestion    *Suggestion  `json:"suggestion,omitempty"`
	Demoted       *LadderEntry `json:"demoted,omitempty"`
	Runbooks      []Breakdown  `json:"runbooks"`
	ByHost        []Breakdown  `json:"byHost"`
}

// TrackView is the record of every category, and with a category its runs
// and ladder changes.
type TrackView struct {
	Categories []CategoryTrack `json:"categories"`
	Runs       []Run           `json:"runs,omitempty"`
	Ladder     []LadderEntry   `json:"ladder,omitempty"`
}

func finished(run Run) bool {
	return run.Outcome != OutcomeRunning && run.Outcome != OutcomeSkipped && run.Outcome != OutcomeDryRun
}

func problem(outcome string) bool {
	return outcome == OutcomeFailed || outcome == OutcomeUnresolved || outcome == OutcomeUndone
}

func minutes(run Run) float64 {
	if run.FinishedAt == nil {
		return 0
	}
	return run.FinishedAt.Sub(run.StartedAt).Minutes()
}

// Track reads the record of every category (and with category, its runs
// and ladder changes). Suggestions are left out when withSuggestions is
// false (they are for administrators).
func (s *Service) Track(ctx context.Context, category string, withSuggestions bool) (TrackView, error) {
	if s == nil || s.Record == nil {
		return TrackView{}, ErrNoTrack
	}
	now := s.now()
	runs, err := s.Record.Runs(ctx, now.Add(-trackWindow), "", "")
	if err != nil {
		return TrackView{}, err
	}
	ladder, err := s.Record.Ladder(ctx, "", 500)
	if err != nil {
		return TrackView{}, err
	}
	settings := Autonomy{}
	if s.Autonomy != nil {
		settings = s.Autonomy(ctx)
	}
	view := TrackView{Categories: []CategoryTrack{}}
	for _, item := range Categories {
		if category != "" && item != category {
			continue
		}
		mine := []Run{}
		for _, run := range runs {
			if run.Category == item {
				mine = append(mine, run)
			}
		}
		changes := []LadderEntry{}
		for _, entry := range ladder {
			if entry.Category == item {
				changes = append(changes, entry)
			}
		}
		track := summarize(item, mine, settings)
		if len(changes) > 0 && changes[0].By == PolicyActor && modeRank(changes[0].To) < modeRank(changes[0].From) && track.Mode == changes[0].To {
			entry := changes[0]
			track.Demoted = &entry
		}
		if withSuggestions && track.Risk == "L2" && settings.Ladder.WithDefaults(settings.Profile).Suggest != nil && *settings.Ladder.WithDefaults(settings.Profile).Suggest {
			track.Suggestion = suggest(item, mine, changes, settings, now)
		}
		view.Categories = append(view.Categories, track)
		if category != "" {
			if len(mine) > 200 {
				mine = mine[:200]
			}
			view.Runs, view.Ladder = mine, changes
		}
	}
	return view, nil
}

func summarize(category string, runs []Run, settings Autonomy) CategoryTrack {
	track := CategoryTrack{Category: category, Mode: settings.Actions[category], Risk: riskOf(category), Hosts: append([]string{}, settings.HostsFor(category)...), Agreement: -1, Runbooks: []Breakdown{}, ByHost: []Breakdown{}}
	if track.Mode == "" {
		track.Mode = ModeSuggest
	}
	durations := []float64{}
	books, hostsSeen := map[string]*Breakdown{}, map[string]*Breakdown{}
	agreed := 0
	for _, run := range runs {
		if run.Mode == RunDryRun {
			track.DryRuns++
			if run.FollowedBy != "" {
				track.Followed++
				if run.FollowedBy == OutcomeVerified {
					agreed++
				}
			}
			continue
		}
		if !finished(run) {
			continue
		}
		track.Runs++
		switch run.Outcome {
		case OutcomeVerified:
			track.Verified++
			durations = append(durations, minutes(run))
		case OutcomeUnresolved:
			track.Unresolved++
		case OutcomeFailed:
			track.Failed++
		case OutcomeUndone:
			track.Undone++
		case OutcomeCancelled:
			track.Cancelled++
		}
		tally(books, run.RunbookID, run.Outcome)
		tally(hostsSeen, run.HostID, run.Outcome)
	}
	if track.Followed > 0 {
		track.Agreement = agreed * 100 / track.Followed
	}
	if len(durations) > 0 {
		sort.Float64s(durations)
		middle := len(durations) / 2
		median := durations[middle]
		if len(durations)%2 == 0 {
			median = (durations[middle-1] + durations[middle]) / 2
		}
		track.MedianMinutes = float64(int(median*10+0.5)) / 10
	}
	track.Runbooks, track.ByHost = rowsOf(books), rowsOf(hostsSeen)
	return track
}

func tally(index map[string]*Breakdown, key, outcome string) {
	row := index[key]
	if row == nil {
		row = &Breakdown{ID: key}
		index[key] = row
	}
	row.Runs++
	if outcome == OutcomeVerified {
		row.Verified++
	}
	if problem(outcome) {
		row.Problems++
	}
}

func rowsOf(index map[string]*Breakdown) []Breakdown {
	rows := []Breakdown{}
	for _, row := range index {
		rows = append(rows, *row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Runs != rows[j].Runs {
			return rows[i].Runs > rows[j].Runs
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

// suggest is the step up the record supports now, if any. Counting starts
// again after the category was last stepped down.
func suggest(category string, runs []Run, changes []LadderEntry, settings Autonomy, now time.Time) *Suggestion {
	ladder := settings.Ladder.WithDefaults(settings.Profile)
	since := now.Add(-trackWindow)
	for _, entry := range changes {
		if modeRank(entry.To) < modeRank(entry.From) {
			if entry.At.After(since) {
				since = entry.At
			}
			break
		}
	}
	manual := []Run{} // newest first
	dry := []Run{}
	for _, run := range runs {
		if !run.StartedAt.After(since) {
			continue
		}
		switch {
		case run.Mode == RunManual && finished(run):
			manual = append(manual, run)
		case run.Mode == RunDryRun:
			dry = append(dry, run)
		}
	}
	mode := settings.Actions[category]
	switch mode {
	case ModeAuto:
		current := map[string]bool{}
		for _, id := range settings.HostsFor(category) {
			current[id] = true
		}
		byHost := map[string][]Run{}
		order := []string{}
		for _, run := range manual {
			if run.HostID == "" || current[run.HostID] {
				continue
			}
			if _, ok := byHost[run.HostID]; !ok {
				order = append(order, run.HostID)
			}
			byHost[run.HostID] = append(byHost[run.HostID], run)
		}
		add := []string{}
		var evidence []Run
		for _, hostID := range order {
			list := byHost[hostID]
			if len(list) >= ladder.HostStreak && allVerified(list[:ladder.HostStreak]) {
				add = append(add, hostID)
				evidence = append(evidence, list[:ladder.HostStreak]...)
			}
		}
		if len(add) == 0 {
			return nil
		}
		sort.Strings(add)
		hosts := append(append([]string{}, settings.HostsFor(category)...), add...)
		sort.Strings(hosts)
		return evidenceOf(&Suggestion{To: ModeAuto, Rule: "host", Hosts: hosts, AddHosts: add}, evidence, now)
	case ModeDryRun:
		hosts := recordHosts(manual, dry)
		if len(dry) >= ladder.DryRuns {
			span := dry[0].StartedAt.Sub(dry[len(dry)-1].StartedAt)
			followed, agreed := 0, 0
			for _, run := range dry {
				if run.FollowedBy != "" {
					followed++
					if run.FollowedBy == OutcomeVerified {
						agreed++
					}
				}
			}
			clean := true
			for _, run := range manual {
				if problem(run.Outcome) {
					clean = false
				}
			}
			if clean && followed > 0 && span >= time.Duration(ladder.DryRunDays)*24*time.Hour && agreed*100/followed >= ladder.Agreement {
				out := evidenceOf(&Suggestion{To: ModeAuto, Rule: "dryrun", Hosts: hosts, Agreement: agreed * 100 / followed}, nil, now)
				out.Count, out.Days = len(dry), int(span.Hours()/24)
				return out
			}
		}
		if len(manual) >= ladder.ManualStreak && allVerified(manual[:ladder.ManualStreak]) {
			return evidenceOf(&Suggestion{To: ModeAuto, Rule: "streak", Hosts: hosts}, manual[:ladder.ManualStreak], now)
		}
	default:
		recent := []Run{}
		for _, run := range manual {
			if now.Sub(run.StartedAt) <= time.Duration(ladder.ManualDays)*24*time.Hour {
				recent = append(recent, run)
			}
		}
		if len(recent) >= ladder.ManualRuns && allVerified(recent) {
			out := evidenceOf(&Suggestion{To: ModeDryRun, Rule: "manual", Hosts: recordHosts(recent, nil)}, recent, now)
			out.Days = ladder.ManualDays
			return out
		}
	}
	return nil
}

func allVerified(runs []Run) bool {
	for _, run := range runs {
		if run.Outcome != OutcomeVerified {
			return false
		}
	}
	return len(runs) > 0
}

// recordHosts are the hosts with a verified fix or dry run on record.
func recordHosts(manual, dry []Run) []string {
	seen := map[string]bool{}
	for _, run := range manual {
		if run.Outcome == OutcomeVerified && run.HostID != "" {
			seen[run.HostID] = true
		}
	}
	for _, run := range dry {
		if run.HostID != "" {
			seen[run.HostID] = true
		}
	}
	out := []string{}
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func evidenceOf(out *Suggestion, runs []Run, now time.Time) *Suggestion {
	if out.Hosts == nil {
		out.Hosts = []string{}
	}
	oldest := now
	for _, run := range runs {
		out.Count++
		if run.Outcome == OutcomeVerified {
			out.Verified++
		}
		if m := int(minutes(run) + 0.999); m > out.MaxMinutes {
			out.MaxMinutes = m
		}
		if run.StartedAt.Before(oldest) {
			oldest = run.StartedAt
		}
	}
	if len(runs) > 0 {
		out.Days = int(now.Sub(oldest).Hours()/24) + 1
	}
	return out
}

// ErrLadder is a refused ladder change.
var ErrLadder = errors.New("invalid ladder change")

// Step changes a category's mode for an administrator (a step up the
// record suggested, or a step down). Only L2 categories may run by
// themselves; nothing L3 ever does.
func (s *Service) Step(ctx context.Context, userID, category, to string, hosts []string, reason string) (LadderEntry, error) {
	if s == nil || s.SetMode == nil || s.Autonomy == nil {
		return LadderEntry{}, errors.New("the autonomy settings are unavailable")
	}
	risk := riskOf(category)
	if risk == "" {
		return LadderEntry{}, fmt.Errorf("%w: unknown category", ErrLadder)
	}
	if modeRank(to) == 0 && to != ModeSuggest {
		return LadderEntry{}, fmt.Errorf("%w: the mode is suggest, dryrun or auto", ErrLadder)
	}
	if to != ModeSuggest && risk != "L2" {
		return LadderEntry{}, fmt.Errorf("%w: only L2 fixes may run by themselves", ErrLadder)
	}
	if len(hosts) > 500 {
		return LadderEntry{}, fmt.Errorf("%w: too many hosts", ErrLadder)
	}
	settings := s.Autonomy(ctx)
	from := settings.Actions[category]
	if from == "" {
		from = ModeSuggest
	}
	if from == to && hosts == nil {
		return LadderEntry{}, fmt.Errorf("%w: the category is already in this mode", ErrLadder)
	}
	if hosts != nil {
		hosts = uniqueSorted(hosts)
	}
	if err := s.SetMode(ctx, category, to, hosts); err != nil {
		return LadderEntry{}, err
	}
	if reason == "" {
		reason = ReasonManual
		if modeRank(to) > modeRank(from) || from == to {
			reason = ReasonPromote
		}
	}
	entry := LadderEntry{Category: category, From: from, To: to, Reason: reason, By: userID, Hosts: hosts, At: s.now()}
	if entry.Hosts == nil {
		entry.Hosts = settings.HostsFor(category)
	}
	if s.Record != nil {
		if err := s.Record.AddLadder(ctx, entry); err != nil {
			log.Printf("remedy: ladder log: %v", err)
		}
	}
	return entry, nil
}

// LogSettingsChange records the categories whose mode an administrator
// changed on the settings form, so the record counts from there.
func (s *Service) LogSettingsChange(ctx context.Context, userID string, before, after Autonomy) {
	if s == nil || s.Record == nil {
		return
	}
	for _, category := range Categories {
		from, to := before.Actions[category], after.Actions[category]
		if from == "" {
			from = ModeSuggest
		}
		if to == "" {
			to = ModeSuggest
		}
		if from == to {
			continue
		}
		if err := s.Record.AddLadder(ctx, LadderEntry{Category: category, From: from, To: to, Reason: ReasonSettings, By: userID, Hosts: after.HostsFor(category), At: s.now()}); err != nil {
			log.Printf("remedy: ladder log: %v", err)
		}
	}
}

func uniqueSorted(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}

// demote steps a category down to "suggest" because an automatic fix did
// not work, and says so. Only the category that went wrong is touched.
func (s *Service) demote(ctx context.Context, category, reason, hostID, title string) {
	if s.SetMode == nil || s.Autonomy == nil {
		return
	}
	settings := s.Autonomy(ctx)
	from := settings.Actions[category]
	if from != ModeAuto {
		return
	}
	if err := s.SetMode(ctx, category, ModeSuggest, nil); err != nil {
		log.Printf("remedy: demote %s: %v", category, err)
		return
	}
	entry := LadderEntry{Category: category, From: from, To: ModeSuggest, Reason: reason, By: PolicyActor, Hosts: []string{hostID}, At: s.now()}
	if s.Record != nil {
		if err := s.Record.AddLadder(ctx, entry); err != nil {
			log.Printf("remedy: ladder log: %v", err)
		}
	}
	if s.Audit != nil {
		s.Audit(ctx, PolicyActor, "remedy.demote", category, hostID, reason)
	}
	why := map[string]string{
		ReasonAutoFailed:    "一次自动处置执行失败 / an automatic fix failed",
		ReasonAutoUnresolve: "一次自动处置后告警没有恢复 / an alert did not clear after an automatic fix",
		ReasonAutoUndone:    "一次自动处置被人撤销 / someone cancelled an automatic fix",
		ReasonRepeated:      "同一主机 24 小时内自动处置了 3 次 / the same host was fixed automatically 3 times in 24 hours",
	}[reason]
	if s.Hub != nil {
		s.Hub.Notice("warning", "自动处置已降为只建议 / Automatic fixes stepped down", fmt.Sprintf("「%s」这一类已从自动执行降为只建议：%s（告警「%s」）。其他类别不受影响；战绩从现在重新计算，满足条件后会再建议升级。\nThis category now only suggests fixes; other categories are unchanged. Its record counts again from now.", category, why, title))
	}
}

// afterAuto steps the category down when an automatic fix did not work or
// keeps treating a symptom (three times on one host in a day).
func (s *Service) afterAuto(ctx context.Context, run Run, title string) {
	switch run.Outcome {
	case OutcomeFailed:
		s.demote(ctx, run.Category, ReasonAutoFailed, run.HostID, title)
		return
	case OutcomeUnresolved:
		s.demote(ctx, run.Category, ReasonAutoUnresolve, run.HostID, title)
		return
	case OutcomeUndone:
		s.demote(ctx, run.Category, ReasonAutoUndone, run.HostID, title)
		return
	}
	if s.Record == nil {
		return
	}
	runs, err := s.Record.Runs(ctx, s.now().Add(-24*time.Hour), run.Category, run.HostID)
	if err != nil {
		return
	}
	count := 0
	for _, item := range runs {
		if item.Mode == RunAuto && item.Outcome != OutcomeSkipped {
			count++
		}
	}
	if count >= 3 {
		s.demote(ctx, run.Category, ReasonRepeated, run.HostID, title)
	}
}

// saveRun records a fix (best effort: the record must never stop a fix).
func (s *Service) saveRun(ctx context.Context, run Run) {
	if s.Record == nil {
		return
	}
	if run.Category == "" {
		run.Category = categoryOf(run.RunbookID)
	}
	if err := s.Record.SaveRun(ctx, run); err != nil {
		log.Printf("remedy: record run: %v", err)
	}
}

func runFrom(eventID string, remediation alerthub.Remediation) Run {
	mode := RunManual
	switch {
	case remediation.Status == "dryrun":
		mode = RunDryRun
	case remediation.Auto:
		mode = RunAuto
	}
	outcome := remediation.Status
	switch outcome {
	case "running", "verifying", "":
		outcome = OutcomeRunning
	case "cancelled":
		if remediation.Auto {
			outcome = OutcomeUndone
		}
	}
	run := Run{EventID: eventID, RunbookID: remediation.RunbookID, Category: categoryOf(remediation.RunbookID), HostID: remediation.HostID, Mode: mode, Outcome: outcome, By: remediation.By, StartedAt: remediation.StartedAt, Note: remediation.Note}
	switch {
	case remediation.CheckedAt != nil && outcome != OutcomeRunning:
		at := *remediation.CheckedAt
		run.FinishedAt = &at
	case outcome == OutcomeDryRun || outcome == OutcomeSkipped:
		at := remediation.StartedAt
		run.FinishedAt = &at
	}
	run.ID = RunID(eventID, remediation.StartedAt)
	return run
}

// Backfill fills the record from the fixes on the alerts of the last 90
// days. Running it again changes nothing.
func (s *Service) Backfill(ctx context.Context) (int, error) {
	if s == nil || s.Hub == nil || s.Record == nil {
		return 0, nil
	}
	since := s.now().Add(-trackWindow)
	runs := []Run{}
	const page = 200
	for offset := 0; offset < 50000; offset += page {
		events, _, err := s.Hub.List(ctx, alerthub.Filter{Limit: page, Offset: offset})
		if err != nil {
			return 0, err
		}
		for _, event := range events {
			if event.Remediation != nil && event.Remediation.RunbookID != "" && !event.Remediation.StartedAt.Before(since) {
				runs = append(runs, runFrom(event.ID, *event.Remediation))
			}
		}
		if len(events) < page {
			break
		}
	}
	// Oldest first, so a manual fix finds the dry run before it.
	sort.Slice(runs, func(i, j int) bool { return runs[i].StartedAt.Before(runs[j].StartedAt) })
	for _, run := range runs {
		if err := s.Record.SaveRun(ctx, run); err != nil {
			return 0, err
		}
	}
	return len(runs), nil
}

// trackLimit applies the cooldowns and the hourly limit from the record,
// so they hold across restarts; "" when the fix may run.
func (s *Service) trackLimit(ctx context.Context, hostID, runbookID string, maxPerHour int) string {
	if s.Record == nil {
		return ""
	}
	if maxPerHour <= 0 {
		maxPerHour = DefaultMaxPerHour
	}
	now := s.now()
	runs, err := s.Record.Runs(ctx, now.Add(-failCooldown), "", hostID)
	if err != nil {
		return ""
	}
	lastHour := 0
	for _, run := range runs {
		if run.Mode != RunAuto || run.Outcome == OutcomeSkipped {
			continue
		}
		if run.RunbookID == runbookID && problem(run.Outcome) {
			return failReason
		}
		if run.RunbookID == runbookID && now.Sub(run.StartedAt) < autoCooldown {
			return cooldownReason
		}
		if now.Sub(run.StartedAt) < time.Hour {
			lastHour++
		}
	}
	if lastHour >= maxPerHour {
		return hourlyReason(lastHour, maxPerHour)
	}
	return ""
}
