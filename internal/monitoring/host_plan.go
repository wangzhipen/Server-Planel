package monitoring

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// ErrInvalidPlan marks a host plan the operator must correct.
var ErrInvalidPlan = errors.New("host plan is invalid")

var planCycles = map[string]bool{"": true, "month": true, "quarter": true, "halfyear": true, "year": true, "2year": true, "3year": true, "5year": true, "once": true, "free": true}

// HostPlan is what the operator knows about a server's contract and the panel
// cannot measure: its price, when it expires and how much traffic it includes.
type HostPlan struct {
	Price    float64 `json:"price,omitempty"`
	Currency string  `json:"currency,omitempty"`
	Cycle    string  `json:"cycle,omitempty"`
	// ExpiresAt is a YYYY-MM-DD date; empty means no expiry.
	ExpiresAt string `json:"expiresAt,omitempty"`
	// TrafficLimitBytes is the allowance per period; 0 means unlimited.
	TrafficLimitBytes int64 `json:"trafficLimitBytes,omitempty"`
	// TrafficResetDay is the day of the month a new period starts (1–31; a
	// short month resets on its last day).
	TrafficResetDay int `json:"trafficResetDay,omitempty"`
	// TrafficMode says what the provider counts: both directions, outbound
	// only, or the larger of the two.
	TrafficMode string `json:"trafficMode,omitempty"`
}

// Normalize checks a plan and fills its defaults.
func (p HostPlan) Normalize() (HostPlan, error) {
	if math.IsNaN(p.Price) || math.IsInf(p.Price, 0) || p.Price < 0 || p.Price > 1e9 {
		return p, fmt.Errorf("%w: price", ErrInvalidPlan)
	}
	p.Currency = strings.TrimSpace(p.Currency)
	if utf8.RuneCountInString(p.Currency) > 8 {
		return p, fmt.Errorf("%w: currency", ErrInvalidPlan)
	}
	if !planCycles[p.Cycle] {
		return p, fmt.Errorf("%w: billing cycle", ErrInvalidPlan)
	}
	if p.ExpiresAt = strings.TrimSpace(p.ExpiresAt); p.ExpiresAt != "" {
		if _, err := time.Parse("2006-01-02", p.ExpiresAt); err != nil {
			return p, fmt.Errorf("%w: expiry date", ErrInvalidPlan)
		}
	}
	if p.TrafficLimitBytes < 0 {
		return p, fmt.Errorf("%w: traffic limit", ErrInvalidPlan)
	}
	if p.TrafficResetDay == 0 {
		p.TrafficResetDay = 1
	}
	if p.TrafficResetDay < 1 || p.TrafficResetDay > 31 {
		return p, fmt.Errorf("%w: reset day", ErrInvalidPlan)
	}
	switch p.TrafficMode {
	case "":
		p.TrafficMode = "both"
	case "both", "out", "max":
	default:
		return p, fmt.Errorf("%w: traffic mode", ErrInvalidPlan)
	}
	return p, nil
}

// HostTraffic is a host's traffic in the current period. Period counters keep
// growing across reboots, unlike the interface counters they come from.
type HostTraffic struct {
	PeriodStart   string `json:"periodStart"`
	ReceiveBytes  int64  `json:"receiveBytes"`
	TransmitBytes int64  `json:"transmitBytes"`
	UsedBytes     int64  `json:"usedBytes"`
}

type trafficState struct {
	period             string
	rx, tx             int64
	lastRx, lastTx     int64
	lastAt, savedAt    time.Time
	baselined, unsaved bool
}

// trafficSaveEvery bounds the writes: state lost between two saves is only the
// position in the counters, the next sample after a restart counts it again.
const trafficSaveEvery = time.Minute

// HostPlanStore keeps host plans and each host's traffic per period.
type HostPlanStore struct {
	DB  *sql.DB
	Now func() time.Time

	mu      sync.Mutex
	plans   map[string]HostPlan
	traffic map[string]*trafficState
}

func NewHostPlanStore(ctx context.Context, db *sql.DB) (*HostPlanStore, error) {
	if db == nil {
		return nil, errors.New("host plan store needs a database")
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS host_plans (host_id TEXT PRIMARY KEY, data TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS host_traffic (host_id TEXT PRIMARY KEY, period TEXT NOT NULL, rx BIGINT NOT NULL, tx BIGINT NOT NULL, last_rx BIGINT NOT NULL, last_tx BIGINT NOT NULL, last_at TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return nil, err
		}
	}
	store := &HostPlanStore{DB: db, Now: time.Now, plans: map[string]HostPlan{}, traffic: map[string]*trafficState{}}
	rows, err := db.QueryContext(ctx, `SELECT host_id,data FROM host_plans`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hostID, data string
		if err := rows.Scan(&hostID, &data); err != nil {
			return nil, err
		}
		var plan HostPlan
		// A row this version cannot read must not stop the panel from starting.
		if json.Unmarshal([]byte(data), &plan) == nil {
			store.plans[hostID] = plan
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	traffic, err := db.QueryContext(ctx, `SELECT host_id,period,rx,tx,last_rx,last_tx,last_at FROM host_traffic`)
	if err != nil {
		return nil, err
	}
	defer traffic.Close()
	for traffic.Next() {
		var hostID, lastAt string
		state := &trafficState{baselined: true}
		if err := traffic.Scan(&hostID, &state.period, &state.rx, &state.tx, &state.lastRx, &state.lastTx, &lastAt); err != nil {
			return nil, err
		}
		state.lastAt, _ = time.Parse(time.RFC3339Nano, lastAt)
		state.savedAt = state.lastAt
		store.traffic[hostID] = state
	}
	return store, traffic.Err()
}

func (s *HostPlanStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// trafficPeriodStart is the first day of the period holding the time.
func trafficPeriodStart(at time.Time, resetDay int) string {
	if resetDay < 1 {
		resetDay = 1
	}
	day := func(year int, month time.Month) time.Time {
		last := time.Date(year, month+1, 0, 0, 0, 0, 0, at.Location()).Day()
		return time.Date(year, month, min(resetDay, last), 0, 0, 0, 0, at.Location())
	}
	start := day(at.Year(), at.Month())
	if at.Before(start) {
		start = day(at.Year(), at.Month()-1)
	}
	return start.Format("2006-01-02")
}

// TrafficRunsOut is when the traffic of this period is used up at the rate so
// far, and whether that is before the period ends. The first days and little
// use say nothing yet.
func TrafficRunsOut(plan HostPlan, traffic *HostTraffic, now time.Time) (time.Time, bool) {
	if plan.TrafficLimitBytes <= 0 || traffic == nil {
		return time.Time{}, false
	}
	start, err := time.ParseInLocation("2006-01-02", traffic.PeriodStart, now.Location())
	elapsed := now.Sub(start)
	if err != nil || elapsed < 3*24*time.Hour || float64(traffic.UsedBytes) < float64(plan.TrafficLimitBytes)/2 {
		return time.Time{}, false
	}
	runsOut := start.Add(time.Duration(float64(elapsed) / float64(traffic.UsedBytes) * float64(plan.TrafficLimitBytes)))
	// The period is over once its start has moved on.
	return runsOut, trafficPeriodStart(runsOut, plan.TrafficResetDay) == traffic.PeriodStart
}

func usedTraffic(rx, tx int64, mode string) int64 {
	switch mode {
	case "out":
		return tx
	case "max":
		return max(rx, tx)
	}
	return rx + tx
}

// Plan returns a host's plan and traffic; a host without a plan counts by the
// calendar month.
func (s *HostPlanStore) Plan(hostID string) (HostPlan, *HostTraffic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan := s.plans[hostID]
	state := s.traffic[hostID]
	if state == nil {
		return plan, nil
	}
	period := trafficPeriodStart(s.now(), plan.TrafficResetDay)
	if state.period != period {
		return plan, &HostTraffic{PeriodStart: period}
	}
	return plan, &HostTraffic{PeriodStart: period, ReceiveBytes: state.rx, TransmitBytes: state.tx, UsedBytes: usedTraffic(state.rx, state.tx, plan.TrafficMode)}
}

// SavePlan stores a plan. usedBytes, when given, corrects the current period to
// the figure the provider shows.
func (s *HostPlanStore) SavePlan(ctx context.Context, hostID string, plan HostPlan, usedBytes *int64) (HostPlan, error) {
	plan, err := plan.Normalize()
	if err != nil {
		return plan, err
	}
	if usedBytes != nil && *usedBytes < 0 {
		return plan, fmt.Errorf("%w: traffic used", ErrInvalidPlan)
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return plan, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO host_plans (host_id,data,updated_at) VALUES (?,?,?) ON CONFLICT (host_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`, hostID, string(data), now.UTC().Format(time.RFC3339Nano)); err != nil {
		return plan, err
	}
	s.plans[hostID] = plan
	if usedBytes != nil {
		state := s.traffic[hostID]
		if state == nil {
			state = &trafficState{}
			s.traffic[hostID] = state
		}
		state.period = trafficPeriodStart(now, plan.TrafficResetDay)
		state.rx, state.tx = *usedBytes, 0
		if plan.TrafficMode == "out" {
			state.rx, state.tx = 0, *usedBytes
		}
		if err := s.saveTrafficLocked(ctx, hostID, state, now); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

// ObserveSample adds what a host's interfaces counted since the last sample to
// its current period.
func (s *HostPlanStore) ObserveSample(ctx context.Context, hostID string, sample Sample) error {
	if s == nil || len(sample.Network) == 0 || sample.CapturedAt.IsZero() {
		return nil
	}
	var rx, tx int64
	for _, item := range sample.Network {
		if !virtualInterface(item.Interface) {
			rx += item.ReceiveBytes
			tx += item.TransmitBytes
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.traffic[hostID]
	if state == nil {
		state = &trafficState{}
		s.traffic[hostID] = state
	}
	// Collectors can answer out of order; an older sample says nothing new.
	if !state.lastAt.IsZero() && !sample.CapturedAt.After(state.lastAt) {
		return nil
	}
	period := trafficPeriodStart(s.now(), s.plans[hostID].TrafficResetDay)
	if state.period != period {
		state.period, state.rx, state.tx = period, 0, 0
	}
	if state.baselined {
		// Counters only fall when the machine restarted, unless an interface
		// went away: then the uptime is longer than the gap between samples.
		restarted := sample.UptimeSeconds <= 0 || sample.UptimeSeconds < sample.CapturedAt.Sub(state.lastAt).Seconds()
		state.rx += counterGrowth(rx, state.lastRx, restarted)
		state.tx += counterGrowth(tx, state.lastTx, restarted)
	}
	state.lastRx, state.lastTx, state.lastAt, state.baselined, state.unsaved = rx, tx, sample.CapturedAt, true, true
	if now := s.now(); now.Sub(state.savedAt) >= trafficSaveEvery {
		return s.saveTrafficLocked(ctx, hostID, state, now)
	}
	return nil
}

func counterGrowth(current, last int64, restarted bool) int64 {
	if current >= last {
		return current - last
	}
	if restarted {
		return current
	}
	return 0
}

func (s *HostPlanStore) saveTrafficLocked(ctx context.Context, hostID string, state *trafficState, now time.Time) error {
	state.savedAt, state.unsaved = now, false
	_, err := s.DB.ExecContext(ctx, `INSERT INTO host_traffic (host_id,period,rx,tx,last_rx,last_tx,last_at) VALUES (?,?,?,?,?,?,?) ON CONFLICT (host_id) DO UPDATE SET period=excluded.period, rx=excluded.rx, tx=excluded.tx, last_rx=excluded.last_rx, last_tx=excluded.last_tx, last_at=excluded.last_at`, hostID, state.period, state.rx, state.tx, state.lastRx, state.lastTx, state.lastAt.UTC().Format(time.RFC3339Nano))
	return err
}
