package remedy

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	_ "modernc.org/sqlite"
)

// ladderFixture is a remedy service whose autonomy settings live in memory
// and change through SetMode, like the panel's.
type ladderFixture struct {
	mu       sync.Mutex
	settings Autonomy
	audits   []string
	notices  []string
}

func (f *ladderFixture) get(context.Context) Autonomy {
	f.mu.Lock()
	defer f.mu.Unlock()
	actions := map[string]string{}
	for key, value := range f.settings.Actions {
		actions[key] = value
	}
	out := f.settings
	out.Actions = actions
	return out
}

func (f *ladderFixture) set(_ context.Context, category, mode string, hosts []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.settings.Actions == nil {
		f.settings.Actions = map[string]string{}
	}
	f.settings.Actions[category] = mode
	if hosts != nil {
		if f.settings.CategoryHosts == nil {
			f.settings.CategoryHosts = map[string][]string{}
		}
		f.settings.CategoryHosts[category] = hosts
	}
	return nil
}

func ladderService(t *testing.T, store TrackStore, now *time.Time) (*Service, *ladderFixture, *alerthub.Hub) {
	t.Helper()
	fixture := &ladderFixture{settings: Autonomy{Actions: map[string]string{}, Hosts: []string{}}}
	hub := &alerthub.Hub{Store: alerthub.NewMemoryStore()}
	hub.Send = func(message alerthub.Message) int {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		fixture.notices = append(fixture.notices, message.Title)
		return 1
	}
	service := &Service{Hub: hub, Record: store, Autonomy: fixture.get, SetMode: fixture.set, Now: func() time.Time { return *now }}
	service.Audit = func(_ context.Context, userID, action, target, hostID, message string) {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		fixture.audits = append(fixture.audits, userID+" "+action+" "+target+" "+message)
	}
	return service, fixture, hub
}

func run(eventID, mode, outcome, host string, at time.Time, took time.Duration) Run {
	finishedAt := at.Add(took)
	return Run{EventID: eventID, RunbookID: builtinPrefix + "disk-cleanup", Category: CategoryDisk, HostID: host, Mode: mode, Outcome: outcome, By: "admin", StartedAt: at, FinishedAt: &finishedAt}
}

func trackOf(t *testing.T, service *Service) CategoryTrack {
	t.Helper()
	view, err := service.Track(context.Background(), CategoryDisk, true)
	if err != nil || len(view.Categories) != 1 {
		t.Fatalf("track %+v %v", view, err)
	}
	return view.Categories[0]
}

func openSQLite(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/track.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// The cooldowns and the hourly limit come from the record, so a panel
// restart (a new service over the same database) does not reset them.
func TestLimitsHoldAcrossARestart(t *testing.T) {
	db := openSQLite(t)
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	first, _, _ := ladderService(t, NewSQLTrackStore(db), &now)
	ctx := context.Background()
	first.saveRun(ctx, run("e1", RunAuto, OutcomeVerified, "h1", now.Add(-2*time.Hour), time.Minute))
	restarted, _, _ := ladderService(t, NewSQLTrackStore(db), &now)
	if reason := restarted.trackLimit(ctx, "h1", builtinPrefix+"disk-cleanup", 3); reason != cooldownReason {
		t.Fatalf("6-hour cooldown lost after a restart: %q", reason)
	}
	if reason := restarted.trackLimit(ctx, "h2", builtinPrefix+"disk-cleanup", 3); reason != "" {
		t.Fatalf("another host was held: %q", reason)
	}
	later := now.Add(7 * time.Hour)
	restarted.Now = func() time.Time { return later }
	if reason := restarted.trackLimit(ctx, "h1", builtinPrefix+"disk-cleanup", 3); reason != "" {
		t.Fatalf("cooldown outlived 6 hours: %q", reason)
	}
	first.saveRun(ctx, run("e2", RunAuto, OutcomeFailed, "h1", later.Add(-20*time.Hour), time.Minute))
	if reason := restarted.trackLimit(ctx, "h1", builtinPrefix+"disk-cleanup", 3); reason != failReason {
		t.Fatalf("24-hour failure cooldown lost: %q", reason)
	}
	for index, id := range []string{"x1", "x2", "x3"} {
		other := run(id, RunAuto, OutcomeVerified, "h3", later.Add(-time.Duration(10+index)*time.Minute), time.Minute)
		other.RunbookID = builtinPrefix + "memory-relief"
		other.Category = CategoryMemory
		first.saveRun(ctx, other)
	}
	if reason := restarted.trackLimit(ctx, "h3", builtinPrefix+"disk-cleanup", 3); !strings.Contains(reason, "达到上限") {
		t.Fatalf("hourly limit lost: %q", reason)
	}
}

func TestSuggestionsAppearExactlyWhenTheRecordSupportsThem(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	store := NewMemoryTrackStore()
	service, fixture, _ := ladderService(t, store, &now)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		service.saveRun(ctx, run("m"+string(rune('a'+i)), RunManual, OutcomeVerified, "h1", now.Add(-time.Duration(i+1)*24*time.Hour), 3*time.Minute))
	}
	if got := trackOf(t, service); got.Suggestion != nil || got.Runs != 2 || got.Verified != 2 {
		t.Fatalf("two manual fixes already suggest a step: %+v", got)
	}
	service.saveRun(ctx, run("mc", RunManual, OutcomeVerified, "h1", now.Add(-3*24*time.Hour), 4*time.Minute))
	got := trackOf(t, service)
	if got.Suggestion == nil || got.Suggestion.To != ModeDryRun || got.Suggestion.Count != 3 || got.Suggestion.Verified != 3 || got.Suggestion.MaxMinutes != 4 || len(got.Suggestion.Hosts) != 1 {
		t.Fatalf("three verified fixes: %+v", got.Suggestion)
	}
	if got.MedianMinutes != 3 {
		t.Fatalf("median %v", got.MedianMinutes)
	}
	// One failure among them: no suggestion.
	service.saveRun(ctx, run("md", RunManual, OutcomeFailed, "h1", now.Add(-4*24*time.Hour), time.Minute))
	if got := trackOf(t, service); got.Suggestion != nil {
		t.Fatalf("suggested despite a failure: %+v", got.Suggestion)
	}
	// A company does not see suggestions unless it turns them on.
	fixture.settings.Profile = ProfileBusiness
	view, _ := service.Track(ctx, CategoryDisk, true)
	if view.Categories[0].Suggestion != nil {
		t.Fatal("company profile shows suggestions by default")
	}
	// Non-administrators get no suggestions.
	fixture.settings.Profile = ProfilePersonal
	if view, _ := service.Track(ctx, CategoryDisk, false); view.Categories[0].Suggestion != nil {
		t.Fatal("suggestion without asking for one")
	}
}

func TestADemotionRestartsTheCount(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	service, fixture, _ := ladderService(t, NewMemoryTrackStore(), &now)
	ctx := context.Background()
	for i, id := range []string{"a", "b", "c"} {
		service.saveRun(ctx, run(id, RunManual, OutcomeVerified, "h1", now.Add(-time.Duration(i+2)*time.Hour), time.Minute))
	}
	fixture.settings.Actions[CategoryDisk] = ModeAuto
	service.demote(ctx, CategoryDisk, ReasonAutoFailed, "h1", "disk")
	if fixture.settings.Actions[CategoryDisk] != ModeSuggest {
		t.Fatal("not demoted")
	}
	got := trackOf(t, service)
	if got.Suggestion != nil {
		t.Fatalf("fixes from before the demotion still count: %+v", got.Suggestion)
	}
	if got.Demoted == nil || got.Demoted.Reason != ReasonAutoFailed || got.Demoted.By != PolicyActor {
		t.Fatalf("demotion not shown: %+v", got.Demoted)
	}
}

// An automatic fix that did not clear the alert steps its category down
// to suggest, records it, tells the administrator, and leaves the other
// categories alone.
func TestAnUnresolvedAutomaticFixDemotesOnlyItsCategory(t *testing.T) {
	service, hub, _, tasks := setup(t)
	now := time.Now().UTC()
	store := NewMemoryTrackStore()
	fixture := &ladderFixture{settings: Autonomy{Actions: map[string]string{CategoryDisk: ModeAuto, CategoryMemory: ModeAuto}, Hosts: []string{"h1"}}}
	service.Record, service.Autonomy, service.SetMode = store, fixture.get, fixture.set
	hub.Send = func(message alerthub.Message) int {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		fixture.notices = append(fixture.notices, message.Title)
		return 1
	}
	service.Audit = func(_ context.Context, userID, action, target, _, _ string) {
		fixture.audits = append(fixture.audits, userID+" "+action+" "+target)
	}
	service.VerifyFor = 30 * time.Millisecond
	ctx := context.Background()
	decision := hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "disk-percent:h1", Level: "warning", Title: "告警触发 · 磁盘使用率 · h1", HostID: "h1"})
	event, _ := hub.Get(ctx, decision.EventID)
	service.Auto(event)
	tasks.mu.Lock()
	tasks.status = taskcenter.Success
	tasks.mu.Unlock()
	waitStatus(t, hub, event.ID, "unresolved")
	// The mode changes first, then the audit and the notice: wait for the
	// notice, the last step of the demotion.
	noticed := func() bool {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		return strings.Contains(strings.Join(fixture.notices, "\n"), "降为只建议")
	}
	for i := 0; i < 200 && !noticed(); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	settings := fixture.get(ctx)
	if settings.Actions[CategoryDisk] != ModeSuggest || settings.Actions[CategoryMemory] != ModeAuto {
		t.Fatalf("modes after the unresolved fix: %v", settings.Actions)
	}
	ladder, _ := store.Ladder(ctx, CategoryDisk, 10)
	if len(ladder) != 1 || ladder[0].Reason != ReasonAutoUnresolve || ladder[0].By != PolicyActor {
		t.Fatalf("ladder log %+v", ladder)
	}
	if len(fixture.audits) != 1 || fixture.audits[0] != "policy remedy.demote "+CategoryDisk {
		t.Fatalf("audit %v", fixture.audits)
	}
	runs, _ := store.Runs(ctx, now.Add(-time.Hour), CategoryDisk, "h1")
	if len(runs) != 1 || runs[0].Mode != RunAuto || runs[0].Outcome != OutcomeUnresolved {
		t.Fatalf("runs %+v", runs)
	}
	fixture.mu.Lock()
	notices := strings.Join(fixture.notices, "\n")
	fixture.mu.Unlock()
	if !strings.Contains(notices, "降为只建议") {
		t.Fatalf("no notice about the demotion: %s", notices)
	}
}

func TestThreeAutomaticFixesOnOneHostInADayDemote(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	service, fixture, _ := ladderService(t, NewMemoryTrackStore(), &now)
	fixture.settings.Actions[CategoryDisk] = ModeAuto
	ctx := context.Background()
	for i, id := range []string{"a", "b", "c"} {
		item := run(id, RunAuto, OutcomeVerified, "h1", now.Add(-time.Duration(3-i)*time.Hour), time.Minute)
		service.saveRun(ctx, item)
		service.afterAuto(ctx, item, "disk")
		want := ModeAuto
		if i == 2 {
			want = ModeSuggest
		}
		if got := fixture.get(ctx).Actions[CategoryDisk]; got != want {
			t.Fatalf("after %d fixes the mode is %s", i+1, got)
		}
	}
}

func TestStepRefusesUnknownAndL3Categories(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	service, _, _ := ladderService(t, NewMemoryTrackStore(), &now)
	ctx := context.Background()
	if _, err := service.Step(ctx, "admin", "rm_rf", ModeAuto, nil, ""); !errors.Is(err, ErrLadder) {
		t.Fatalf("unknown category: %v", err)
	}
	if _, err := service.Step(ctx, "admin", CategoryDisk, "yolo", nil, ""); !errors.Is(err, ErrLadder) {
		t.Fatalf("unknown mode: %v", err)
	}
	saved := templates
	t.Cleanup(func() { templates = saved })
	templates = append(append([]Template{}, saved...), Template{Category: "reboot_host", Risk: "L3"})
	for _, mode := range []string{ModeAuto, ModeDryRun} {
		if _, err := service.Step(ctx, "admin", "reboot_host", mode, nil, ""); !errors.Is(err, ErrLadder) {
			t.Fatalf("L3 category set to %s: %v", mode, err)
		}
	}
	view, _ := service.Track(ctx, "", true)
	for _, item := range view.Categories {
		if item.Risk != "L2" && item.Suggestion != nil {
			t.Fatalf("suggestion for a non-L2 category %+v", item)
		}
	}
}

// The whole climb: suggest → dry run → automatic on the record, then back
// to suggest after one failed automatic fix; every step is on record.
func TestACategoryClimbsTheLadderAndFallsBack(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	store := NewMemoryTrackStore()
	service, fixture, hub := ladderService(t, store, &now)
	ctx := context.Background()
	for i, id := range []string{"m1", "m2", "m3"} {
		service.saveRun(ctx, run(id, RunManual, OutcomeVerified, "h1", now.Add(-time.Duration(3-i)*24*time.Hour), 2*time.Minute))
	}
	suggestion := trackOf(t, service).Suggestion
	if suggestion == nil || suggestion.To != ModeDryRun {
		t.Fatalf("no step to dry run: %+v", suggestion)
	}
	if _, err := service.Step(ctx, "admin", CategoryDisk, suggestion.To, suggestion.Hosts, ""); err != nil {
		t.Fatal(err)
	}
	// Eight days of dry runs, each followed by a manual fix that worked.
	for day := 1; day <= 8; day++ {
		at := now.Add(time.Duration(day) * 24 * time.Hour)
		dry := run("d"+string(rune('0'+day)), RunDryRun, OutcomeDryRun, "h1", at, 0)
		service.saveRun(ctx, dry)
		service.saveRun(ctx, run("f"+string(rune('0'+day)), RunManual, OutcomeVerified, "h1", at.Add(10*time.Minute), 2*time.Minute))
	}
	now = now.Add(9 * 24 * time.Hour)
	got := trackOf(t, service)
	if got.Agreement != 100 || got.DryRuns != 8 || got.Suggestion == nil || got.Suggestion.To != ModeAuto || strings.Join(got.Suggestion.Hosts, ",") != "h1" {
		t.Fatalf("no step to automatic: %+v %+v", got, got.Suggestion)
	}
	if _, err := service.Step(ctx, "admin", CategoryDisk, ModeAuto, got.Suggestion.Hosts, ""); err != nil {
		t.Fatal(err)
	}
	if settings := fixture.get(ctx); settings.Actions[CategoryDisk] != ModeAuto || strings.Join(settings.HostsFor(CategoryDisk), ",") != "h1" {
		t.Fatalf("settings %+v", settings)
	}
	failedRun := run("auto1", RunAuto, OutcomeFailed, "h1", now, time.Minute)
	service.saveRun(ctx, failedRun)
	service.afterAuto(ctx, failedRun, "disk")
	if fixture.get(ctx).Actions[CategoryDisk] != ModeSuggest {
		t.Fatal("not stepped down after a failed automatic fix")
	}
	ladder, _ := store.Ladder(ctx, CategoryDisk, 10)
	steps := []string{}
	for i := len(ladder) - 1; i >= 0; i-- {
		steps = append(steps, ladder[i].From+">"+ladder[i].To+":"+ladder[i].By)
	}
	if strings.Join(steps, " ") != "suggest>dryrun:admin dryrun>auto:admin auto>suggest:policy" {
		t.Fatalf("ladder %v", steps)
	}
	if len(fixture.notices) != 1 || !strings.Contains(fixture.notices[0], "降为只建议") {
		t.Fatalf("notices %v", fixture.notices)
	}
	_ = hub
}

// The backfill reads the fixes on the alerts; running it twice gives the
// same record.
func TestBackfillIsIdempotent(t *testing.T) {
	db := openSQLite(t)
	now := time.Now().UTC()
	store := NewSQLTrackStore(db)
	service, _, hub := ladderService(t, store, &now)
	ctx := context.Background()
	for i, status := range []string{"verified", "dryrun", "failed"} {
		decision := hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "k" + status, Level: "warning", Title: "告警触发 · 磁盘使用率 · h1", HostID: "h1"})
		checked := now.Add(-time.Duration(i) * time.Hour)
		if _, err := hub.SetRemediation(ctx, decision.EventID, alerthub.Remediation{RunbookID: builtinPrefix + "disk-cleanup", HostID: "h1", By: "admin", Status: status, StartedAt: checked.Add(-5 * time.Minute), CheckedAt: &checked, Auto: status == "dryrun"}); err != nil {
			t.Fatal(err)
		}
	}
	for round := 0; round < 2; round++ {
		if count, err := service.Backfill(ctx); err != nil || count != 3 {
			t.Fatalf("round %d: %d %v", round, count, err)
		}
		runs, err := store.Runs(ctx, now.Add(-24*time.Hour), "", "")
		if err != nil || len(runs) != 3 {
			t.Fatalf("round %d: runs %+v %v", round, runs, err)
		}
	}
	got := trackOf(t, service)
	if got.Runs != 2 || got.Verified != 1 || got.Failed != 1 || got.DryRuns != 1 {
		t.Fatalf("track %+v", got)
	}
}

func TestSettingsChangesAreOnTheLadder(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	store := NewMemoryTrackStore()
	service, _, _ := ladderService(t, store, &now)
	before := Autonomy{Actions: map[string]string{CategoryDisk: ModeSuggest}}
	after := Autonomy{Actions: map[string]string{CategoryDisk: ModeAuto}, Hosts: []string{"h1"}}
	service.LogSettingsChange(context.Background(), "admin", before, after)
	ladder, _ := store.Ladder(context.Background(), "", 10)
	if len(ladder) != 1 || ladder[0].Reason != ReasonSettings || ladder[0].To != ModeAuto {
		t.Fatalf("ladder %+v", ladder)
	}
	_ = hosts.User{}
}
