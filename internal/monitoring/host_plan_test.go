package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"

	_ "modernc.org/sqlite"
)

func newPlanStore(t *testing.T, db *sql.DB, now *time.Time) *HostPlanStore {
	t.Helper()
	store, err := NewHostPlanStore(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	store.Now = func() time.Time { return *now }
	return store
}

func planDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func trafficSample(at time.Time, uptime float64, rx, tx int64) Sample {
	return Sample{CapturedAt: at, UptimeSeconds: uptime, Network: []NetworkSample{{Interface: "eth0", ReceiveBytes: rx, TransmitBytes: tx}, {Interface: "lo", ReceiveBytes: 1 << 40, TransmitBytes: 1 << 40}}}
}

func TestTrafficPeriodStartHandlesShortMonths(t *testing.T) {
	cases := []struct {
		now  time.Time
		day  int
		want string
	}{
		{time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), 1, "2026-11-01"},
		{time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC), 15, "2026-10-15"},
		{time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), 15, "2026-11-15"},
		{time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC), 31, "2026-02-28"},
		{time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), 31, "2026-02-28"},
		{time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), 15, "2025-12-15"},
	}
	for _, item := range cases {
		if got := trafficPeriodStart(item.now, item.day); got != item.want {
			t.Fatalf("%s day %d: got %s want %s", item.now.Format(time.DateOnly), item.day, got, item.want)
		}
	}
}

func TestTrafficSurvivesRebootsAndResetsWithThePeriod(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	store := newPlanStore(t, planDB(t), &now)
	observe := func(uptime float64, rx, tx int64) {
		t.Helper()
		now = now.Add(time.Minute)
		if err := store.ObserveSample(ctx, "h", trafficSample(now, uptime, rx, tx)); err != nil {
			t.Fatal(err)
		}
	}
	used := func() int64 {
		_, traffic := store.Plan("h")
		if traffic == nil {
			return -1
		}
		return traffic.UsedBytes
	}
	observe(10000, 1000, 100)
	if used() != 0 {
		t.Fatalf("what was counted before the panel saw the host is not this period's: %d", used())
	}
	observe(10060, 1500, 200)
	if used() != 600 {
		t.Fatalf("used = %d", used())
	}
	if err := store.ObserveSample(ctx, "h", trafficSample(now.Add(-time.Second), 10059, 9000, 9000)); err != nil || used() != 600 {
		t.Fatalf("an out-of-order sample must not count: used=%d err=%v", used(), err)
	}
	observe(5, 50, 50) // rebooted: the counters started over
	if used() != 700 {
		t.Fatalf("after a reboot used = %d", used())
	}
	observe(70, 10, 60) // an interface went away, the machine did not restart
	if used() != 710 {
		t.Fatalf("a removed interface must not count its counters again: %d", used())
	}
	now = time.Date(2026, 12, 1, 0, 0, 30, 0, time.UTC)
	if used() != 0 {
		t.Fatalf("a new period starts empty: %d", used())
	}
	observe(100000, 110, 60)
	if used() != 100 {
		t.Fatalf("new period used = %d", used())
	}
}

func TestPlanModesCorrectionAndRestart(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	db := planDB(t)
	store := newPlanStore(t, db, &now)
	if _, err := store.SavePlan(ctx, "h", HostPlan{TrafficMode: "sideways"}, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("err = %v", err)
	}
	if _, err := store.SavePlan(ctx, "h", HostPlan{ExpiresAt: "next year"}, nil); !errors.Is(err, ErrInvalidPlan) {
		t.Fatalf("err = %v", err)
	}
	used := int64(5000)
	if _, err := store.SavePlan(ctx, "h", HostPlan{Price: 1, Currency: "$", Cycle: "5year", ExpiresAt: "2030-01-02", TrafficLimitBytes: 1 << 40, TrafficResetDay: 15, TrafficMode: "out"}, &used); err != nil {
		t.Fatal(err)
	}
	for index, counters := range [][2]int64{{100, 100}, {300, 150}} {
		now = now.Add(2 * time.Minute)
		if err := store.ObserveSample(ctx, "h", trafficSample(now, 90000+float64(index)*120, counters[0], counters[1])); err != nil {
			t.Fatal(err)
		}
	}
	plan, traffic := store.Plan("h")
	if plan.Cycle != "5year" || traffic.PeriodStart != "2026-11-15" || traffic.UsedBytes != 5050 || traffic.ReceiveBytes != 200 {
		t.Fatalf("plan=%+v traffic=%+v", plan, traffic)
	}
	reopened := newPlanStore(t, db, &now)
	plan, traffic = reopened.Plan("h")
	if plan.ExpiresAt != "2030-01-02" || plan.TrafficLimitBytes != 1<<40 || traffic == nil || traffic.UsedBytes != 5050 {
		t.Fatalf("after a restart plan=%+v traffic=%+v", plan, traffic)
	}
}

// Prices and contract dates are the administrator's; every account sees the allowance.
func TestDecorateShowsPricesOnlyToAdministrators(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	store, err := NewHostPlanStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SavePlan(ctx, "h1", HostPlan{Price: 5, Currency: "$", Cycle: "year", ExpiresAt: "2027-01-02", TrafficLimitBytes: 100}, nil); err != nil {
		t.Fatal(err)
	}
	service := &ObservabilityService{Plans: store}
	places := map[string]HostPlace{"h1": {CountryCode: "JP"}}
	admin := HostSummary{HostID: "h1"}
	service.decorate(&admin, hosts.User{Role: "admin"}, places)
	if admin.Plan == nil || admin.Plan.Price != 5 || admin.Plan.ExpiresAt == "" || admin.Place == nil || admin.Place.CountryCode != "JP" {
		t.Fatalf("admin=%+v", admin)
	}
	viewer := HostSummary{HostID: "h1"}
	service.decorate(&viewer, hosts.User{Role: "operator"}, nil)
	if viewer.Plan == nil || viewer.Plan.Price != 0 || viewer.Plan.Currency != "" || viewer.Plan.Cycle != "" || viewer.Plan.ExpiresAt != "" || viewer.Plan.TrafficLimitBytes != 100 {
		t.Fatalf("viewer=%+v", viewer.Plan)
	}
	none := HostSummary{HostID: "h2"}
	service.decorate(&none, hosts.User{Role: "admin"}, places)
	if none.Plan != nil || none.Place != nil {
		t.Fatalf("none=%+v", none)
	}
}
