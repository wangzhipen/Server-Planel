package auditrules

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"

	_ "modernc.org/sqlite"
)

type alertLog struct {
	fired    []Finding
	resolved []Finding
}

func testEngine(t *testing.T, now *time.Time) (*Engine, *alertLog) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	alerts := &alertLog{}
	engine := &Engine{DB: db, Now: func() time.Time { return *now }, Alert: func(_ context.Context, finding Finding, resolved bool) {
		if resolved {
			alerts.resolved = append(alerts.resolved, finding)
		} else {
			alerts.fired = append(alerts.fired, finding)
		}
	}}
	return engine, alerts
}

func findings(t *testing.T, engine *Engine, rule string) []Finding {
	t.Helper()
	list, err := engine.Findings(context.Background(), Filter{Rule: rule})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestBruteForceAndFailThenSuccess(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)
	engine, alerts := testEngine(t, &now)
	events := []logaudit.Event{}
	for i := 0; i < 25; i++ {
		events = append(events, logaudit.Event{ID: "f" + strconv.Itoa(i), Kind: logaudit.KindLoginFailure, Origin: "198.51.100.7", Actor: "root", At: now.Add(time.Duration(i) * 10 * time.Second)})
	}
	engine.OnHostEvents(ctx, "h1", events, nil)
	brute := findings(t, engine, RuleBruteForce)
	if len(brute) != 1 || brute[0].Count != 6 || brute[0].Route != RouteAlert {
		t.Fatalf("brute force: %+v", brute)
	}
	if len(alerts.fired) != 1 || alerts.fired[0].Key() != "audit:brute_force:h1:198.51.100.7" {
		t.Fatalf("alerts: %+v", alerts.fired)
	}
	engine.OnHostEvents(ctx, "h1", []logaudit.Event{{ID: "s1", Kind: logaudit.KindLoginSuccess, Origin: "198.51.100.7", Actor: "deploy", At: now.Add(5 * time.Minute)}}, nil)
	fts := findings(t, engine, RuleFailThenSuccess)
	if len(fts) != 1 || fts[0].Route != RouteDecide || fts[0].Params["failures"] != "25" || fts[0].EventIDs[0] != "s1" {
		t.Fatalf("fail then success: %+v", fts)
	}
	// Slow failures (one every 2 minutes) stay below 20 in 10 minutes.
	slow := []logaudit.Event{}
	for i := 0; i < 30; i++ {
		slow = append(slow, logaudit.Event{ID: "w" + strconv.Itoa(i), Kind: logaudit.KindLoginFailure, Origin: "198.51.100.8", At: now.Add(time.Duration(i) * 2 * time.Minute)})
	}
	engine.OnHostEvents(ctx, "h2", slow, nil)
	if list, _ := engine.Findings(ctx, Filter{HostIDs: []string{"h2"}, Rule: RuleBruteForce}); len(list) != 0 {
		t.Fatalf("slow failures flagged: %+v", list)
	}
}

func TestNewOriginLearnsFirst(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	now := start
	engine, _ := testEngine(t, &now)
	login := func(id, origin string, at time.Time) {
		engine.OnHostEvents(ctx, "h1", []logaudit.Event{{ID: id, Kind: logaudit.KindLoginSuccess, Origin: origin, Actor: "ops", At: at}}, nil)
	}
	login("a", "203.0.113.5", start)
	login("b", "203.0.113.6", start.Add(24*time.Hour))
	if list := findings(t, engine, RuleNewOrigin); len(list) != 0 {
		t.Fatalf("flagged while learning: %+v", list)
	}
	login("c", "203.0.113.5", start.Add(8*24*time.Hour))
	login("d", "127.0.0.1", start.Add(8*24*time.Hour))
	login("e", "2001:db8::1", start.Add(8*24*time.Hour))
	login("f", "2001:db8::2", start.Add(9*24*time.Hour))
	list := findings(t, engine, RuleNewOrigin)
	if len(list) != 1 || list[0].Subject != "ops|2001:db8::/64" || list[0].Route != RouteWatch {
		t.Fatalf("new origin: %+v", list)
	}
}

func TestOutsideChangesAndCriticalRules(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)
	engine, alerts := testEngine(t, &now)
	events := []logaudit.Event{
		{ID: "a1", Kind: logaudit.KindAccountCreated, Target: "eve", At: now},
		{ID: "a2", Kind: logaudit.KindAccountCreated, Target: "bob", At: now},
		{ID: "c1", Kind: logaudit.KindLogCleared, Target: "/var/log/auth.log", At: now},
		{ID: "l1", Kind: logaudit.KindLedgerCheck, Fields: map[string]string{"reason": logaudit.LedgerAgentOnly}, At: now},
		{ID: "l2", Kind: logaudit.KindLedgerCheck, Fields: map[string]string{"reason": "late"}, At: now},
		{ID: "i1", Kind: logaudit.KindIntegrity, Target: "/etc/ssh/sshd_config", Fields: map[string]string{"outside": "true", "change": "modified"}, At: now},
		{ID: "i2", Kind: logaudit.KindIntegrity, Target: "/etc/hosts", Fields: map[string]string{"outside": "false"}, At: now},
	}
	attributions := map[string]logaudit.Attribution{
		"a1": {EventID: "a1", Kind: logaudit.AttrOutside},
		"a2": {EventID: "a2", Kind: "panel"},
	}
	engine.OnHostEvents(ctx, "h1", events, attributions)
	if list := findings(t, engine, RuleOutsideAccount); len(list) != 1 || list[0].Params["target"] != "eve" {
		t.Fatalf("outside account: %+v", list)
	}
	if list := findings(t, engine, RuleLogCleared); len(list) != 1 || list[0].Level != LevelCritical {
		t.Fatalf("log cleared: %+v", list)
	}
	if list := findings(t, engine, RuleLedger); len(list) != 1 {
		t.Fatalf("ledger: %+v", list)
	}
	if list := findings(t, engine, RuleIntegrity); len(list) != 1 || list[0].Subject != "/etc/ssh/sshd_config" {
		t.Fatalf("integrity: %+v", list)
	}
	if len(alerts.fired) != 2 {
		t.Fatalf("alerts: %+v", alerts.fired)
	}
	// A disabled rule stays quiet.
	config, _ := engine.Config(ctx)
	setting := config.Rules[RuleLogCleared]
	setting.Enabled = false
	config.Rules[RuleLogCleared] = setting
	if _, err := engine.SaveConfig(ctx, config); err != nil {
		t.Fatal(err)
	}
	engine.OnHostEvents(ctx, "h2", []logaudit.Event{{ID: "c2", Kind: logaudit.KindLogCleared, Target: "x", At: now}}, nil)
	if list := findings(t, engine, RuleLogCleared); len(list) != 1 {
		t.Fatalf("disabled rule fired: %+v", list)
	}
}

func TestConfigRanges(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	engine, _ := testEngine(t, &now)
	if _, err := engine.SaveConfig(ctx, Config{Rules: map[string]Setting{RuleBruteForce: {Enabled: true, Threshold: 0, Window: 10}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("threshold 0: %v", err)
	}
	if _, err := engine.SaveConfig(ctx, Config{Rules: map[string]Setting{"nope": {Enabled: true}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown rule: %v", err)
	}
	saved, err := engine.SaveConfig(ctx, Config{Rules: map[string]Setting{RuleBruteForce: {Enabled: true, Threshold: 5, Window: 3}}})
	if err != nil || saved.Rules[RuleBruteForce].Threshold != 5 || !saved.Rules[RuleRootLogin].Enabled || saved.WeeklyReport {
		t.Fatalf("save: %+v %v", saved, err)
	}
	got, _ := engine.Config(ctx)
	if got.Rules[RuleBruteForce].Window != 3 {
		t.Fatalf("reload: %+v", got)
	}
}

func TestWebAttack(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)
	engine, alerts := testEngine(t, &now)
	records := []oplog.AccessRecord{}
	for i := 0; i < 120; i++ {
		records = append(records, oplog.AccessRecord{Client: "192.0.2.4", At: now.Add(time.Duration(i) * time.Second), Method: "GET", Target: "/x" + strconv.Itoa(i), Status: 404})
	}
	for i := 0; i < 3; i++ {
		records = append(records, oplog.AccessRecord{Client: "192.0.2.5", At: now, Method: "GET", Target: "/?id=1' or 1=1", Status: 200, Signatures: []string{"sqli"}})
	}
	engine.OnAccess(ctx, "h1", records)
	list := findings(t, engine, RuleWebAttack)
	if len(list) != 1 || list[0].Subject != "192.0.2.4" || list[0].Params["notFound"] != "120" {
		t.Fatalf("web attack: %+v", list)
	}
	more := []oplog.AccessRecord{}
	for i := 0; i < 10; i++ {
		more = append(more, oplog.AccessRecord{Client: "192.0.2.5", At: now.Add(time.Minute), Method: "GET", Target: "/.env", Status: 404, Signatures: []string{"probe"}})
	}
	engine.OnAccess(ctx, "h1", more)
	if list := findings(t, engine, RuleWebAttack); len(list) != 2 || len(alerts.fired) != 2 {
		t.Fatalf("signature hits: %+v %d", list, len(alerts.fired))
	}
}

func TestPeriodicSilentAndSurge(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 17, 8, 5, 0, 0, time.UTC)
	engine, alerts := testEngine(t, &now)
	quiet := []SilentHost{{HostID: "h1", Since: now.Add(-15 * time.Minute)}}
	engine.Silent = func(context.Context, time.Duration) ([]SilentHost, error) { return quiet, nil }
	surgeCalls := 0
	engine.Surges = func(_ context.Context, hour time.Time, factor float64, minimum int64) ([]oplog.ErrorSurge, error) {
		surgeCalls++
		if !hour.Equal(time.Date(2026, 11, 17, 7, 0, 0, 0, time.UTC)) || factor != 5 || minimum != 20 {
			t.Errorf("surge args: %v %v %v", hour, factor, minimum)
		}
		return []oplog.ErrorSurge{{HostID: "h2", Source: "nginx-error", Hour: "2026-11-17T07", Errors: 300, Baseline: 4}}, nil
	}
	engine.Periodic(ctx)
	engine.Periodic(ctx)
	if list := findings(t, engine, RuleAgentSilent); len(list) != 1 || list[0].Count != 1 {
		t.Fatalf("silent: %+v", list)
	}
	if list := findings(t, engine, RuleErrorSurge); len(list) != 1 || surgeCalls != 1 {
		t.Fatalf("surge: %+v calls=%d", list, surgeCalls)
	}
	quiet = nil
	engine.Periodic(ctx)
	if len(alerts.resolved) != 1 || alerts.resolved[0].Rule != RuleAgentSilent {
		t.Fatalf("resolved: %+v", alerts.resolved)
	}
	if list, _ := engine.Findings(ctx, Filter{Rule: RuleAgentSilent, Open: true}); len(list) != 0 {
		t.Fatalf("still open: %+v", list)
	}
}
