// Package autoupdate installs system updates on Linux hosts on a schedule.
// The work runs detached on the host, so neither a panel restart nor an Agent
// restart interrupts the package manager; the engine only starts it and reads
// what it left behind.
package autoupdate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var (
	ErrInvalid = errors.New("invalid update policy")
	ErrBusy    = errors.New("这台主机上已有更新在进行")
)

// Policy says when a host installs which updates.
type Policy struct {
	HostID  string `json:"hostId"`
	Enabled bool   `json:"enabled"`
	// Days are weekdays, Sunday is 0; empty means every day.
	Days []int `json:"days"`
	// At is the panel's local time, HH:MM.
	At           string `json:"at"`
	SecurityOnly bool   `json:"securityOnly"`
	// Exclude are package names; a trailing * matches what follows.
	Exclude []string `json:"exclude"`
}

// Run states.
const (
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
	StateMissed  = "missed"
)

type Change struct {
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Run is one scheduled or manual update.
type Run struct {
	ID             string     `json:"id"`
	HostID         string     `json:"hostId"`
	Slot           string     `json:"slot"`
	State          string     `json:"state"`
	StartedAt      time.Time  `json:"startedAt"`
	FinishedAt     *time.Time `json:"finishedAt,omitempty"`
	Changes        []Change   `json:"changes"`
	BrokenServices []string   `json:"brokenServices"`
	RebootRequired bool       `json:"rebootRequired"`
	Error          string     `json:"error,omitempty"`
	Log            string     `json:"log,omitempty"`
}

var (
	clockPattern   = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	packagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_:~-]{0,100}\*?$`)
)

// window is how long after the set time a host that could not be reached may
// still start.
const window = 2 * time.Hour

// runLimit is when a run on a host that does not answer counts as lost,
// slowLimit when one that is still seen running does.
const (
	runLimit  = 90 * time.Minute
	slowLimit = 6 * time.Hour
)

// Normalize checks a policy and fills its defaults.
func (p Policy) Normalize() (Policy, error) {
	p.At = strings.TrimSpace(p.At)
	if p.At == "" {
		p.At = "03:30"
	}
	if !clockPattern.MatchString(p.At) {
		return p, fmt.Errorf("%w: time", ErrInvalid)
	}
	seen, days := map[int]bool{}, []int{}
	for _, day := range p.Days {
		if day < 0 || day > 6 {
			return p, fmt.Errorf("%w: weekday", ErrInvalid)
		}
		if !seen[day] {
			seen[day] = true
			days = append(days, day)
		}
	}
	sort.Ints(days)
	p.Days = days
	names, exclude := map[string]bool{}, []string{}
	for _, name := range p.Exclude {
		if name = strings.TrimSpace(name); name == "" || names[name] {
			continue
		}
		if !packagePattern.MatchString(name) {
			return p, fmt.Errorf("%w: package %q", ErrInvalid, name)
		}
		names[name] = true
		exclude = append(exclude, name)
	}
	// The launch command has to fit the host channel.
	if len(exclude) > 30 || len(strings.Join(exclude, " ")) > 500 {
		return p, fmt.Errorf("%w: too many excluded packages", ErrInvalid)
	}
	p.Exclude = exclude
	return p, nil
}

// Slot is the start of the update window holding now, if there is one.
func (p Policy) Slot(now time.Time) (time.Time, bool) {
	at, err := time.Parse("15:04", p.At)
	if err != nil {
		return time.Time{}, false
	}
	// The window may reach past midnight, so yesterday's is looked at too.
	for _, back := range []int{0, 1} {
		day := now.AddDate(0, 0, -back)
		start := time.Date(day.Year(), day.Month(), day.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
		if !now.Before(start) && now.Before(start.Add(window)) && p.onDay(start.Weekday()) {
			return start, true
		}
	}
	return time.Time{}, false
}

func (p Policy) onDay(day time.Weekday) bool {
	for _, value := range p.Days {
		if time.Weekday(value) == day {
			return true
		}
	}
	return len(p.Days) == 0
}

// Store keeps policies and runs.
type Store struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS host_update_policies (host_id TEXT PRIMARY KEY, data TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS host_update_runs (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, slot TEXT NOT NULL, state TEXT NOT NULL, started_at TEXT NOT NULL, data TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS host_update_runs_started ON host_update_runs(host_id, started_at)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func (s *Store) Policies(ctx context.Context) ([]Policy, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM host_update_policies ORDER BY host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Policy{}
	for rows.Next() {
		var data string
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		var policy Policy
		if json.Unmarshal([]byte(data), &policy) == nil {
			out = append(out, policy)
		}
	}
	return out, rows.Err()
}

// Policy returns a host's policy; one never saved is off.
func (s *Store) Policy(ctx context.Context, hostID string) (Policy, error) {
	list, err := s.Policies(ctx)
	if err != nil {
		return Policy{}, err
	}
	for _, policy := range list {
		if policy.HostID == hostID {
			return policy, nil
		}
	}
	return Policy{HostID: hostID, At: "03:30", Days: []int{}, Exclude: []string{}, SecurityOnly: true}, nil
}

func (s *Store) SavePolicy(ctx context.Context, policy Policy) (Policy, error) {
	policy, err := policy.Normalize()
	if err != nil {
		return policy, err
	}
	if err = s.ensure(ctx); err != nil {
		return policy, err
	}
	data, err := json.Marshal(policy)
	if err != nil {
		return policy, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO host_update_policies (host_id,data,updated_at) VALUES (?,?,?) ON CONFLICT (host_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`, policy.HostID, string(data), time.Now().UTC().Format(time.RFC3339Nano))
	return policy, err
}

// startedLayout sorts as text.
const startedLayout = "2006-01-02T15:04:05.000000000Z"

func (s *Store) save(ctx context.Context, run Run) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	data, err := json.Marshal(run)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO host_update_runs (id,host_id,slot,state,started_at,data) VALUES (?,?,?,?,?,?) ON CONFLICT (id) DO UPDATE SET state=excluded.state, data=excluded.data`, run.ID, run.HostID, run.Slot, run.State, run.StartedAt.UTC().Format(startedLayout), string(data))
	return err
}

func (s *Store) drop(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM host_update_runs WHERE id=?`, id)
	return err
}

func (s *Store) runs(ctx context.Context, where string, args ...any) ([]Run, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM host_update_runs `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var data string
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		var run Run
		if json.Unmarshal([]byte(data), &run) == nil {
			out = append(out, run)
		}
	}
	return out, rows.Err()
}

// Runs lists a host's latest runs, newest first.
func (s *Store) Runs(ctx context.Context, hostID string) ([]Run, error) {
	return s.runs(ctx, `WHERE host_id=? ORDER BY started_at DESC LIMIT 20`, hostID)
}

// runID is the same for the same slot, so a start whose answer got lost can be
// sent again without running twice.
func runID(hostID, slot string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("server-panel/update/"+hostID+"/"+slot)).String()
}

// Engine starts due updates and follows running ones.
type Engine struct {
	Store *Store
	// Exec runs a root shell script on a host.
	Exec func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error)
	// Known says whether a host still exists and is enabled.
	Known func(hostID string) bool
	// Began keeps the host's alerts quiet while services restart.
	Began func(hostID string, started bool)
	// Started and Ended hear a run's two ends; RebootDone that a host no
	// longer needs a restart.
	Started    func(run Run)
	Ended      func(run Run)
	RebootDone func(hostID string)
	Now        func() time.Time

	mu         sync.Mutex
	lastReboot time.Time
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) Run(stop <-chan struct{}) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		e.Tick(ctx)
		cancel()
	}
}

// Tick does one round: follow what runs, start what is due. Hosts are asked
// side by side, so one that does not answer holds up no other.
func (e *Engine) Tick(ctx context.Context) {
	running, err := e.Store.runs(ctx, `WHERE state=?`, StateRunning)
	if err != nil {
		log.Printf("auto update: %v", err)
		return
	}
	policies, err := e.Store.Policies(ctx)
	if err != nil {
		log.Printf("auto update: %v", err)
		return
	}
	var wait sync.WaitGroup
	slots := make(chan struct{}, 8)
	each := func(work func()) {
		wait.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wait.Done() }()
			work()
		}()
	}
	busy := map[string]bool{}
	for _, run := range running {
		busy[run.HostID] = true
		each(func() { e.follow(ctx, run) })
	}
	now := e.now()
	for _, policy := range policies {
		start, due := policy.Slot(now)
		if !policy.Enabled || !due || busy[policy.HostID] || e.Known != nil && !e.Known(policy.HostID) {
			continue
		}
		each(func() { e.startDue(ctx, policy, start, now) })
	}
	wait.Wait()
	e.checkReboots(ctx, now)
}

func (e *Engine) startDue(ctx context.Context, policy Policy, start, now time.Time) {
	slot := start.UTC().Format(time.RFC3339)
	id := runID(policy.HostID, slot)
	if taken, err := e.Store.runs(ctx, `WHERE id=?`, id); err != nil || len(taken) > 0 {
		return
	}
	_, err := e.start(ctx, policy, slot)
	// Near the end of the window: it did not work out this time.
	if err == nil || now.Add(2*time.Minute).Before(start.Add(window)) {
		return
	}
	finished := now.UTC()
	missed := Run{ID: id, HostID: policy.HostID, Slot: slot, State: StateMissed, StartedAt: start.UTC(), FinishedAt: &finished, Changes: []Change{}, BrokenServices: []string{}, Error: clip(err.Error(), 400)}
	if err = e.Store.save(ctx, missed); err != nil {
		log.Printf("auto update: %v", err)
	} else if e.Ended != nil {
		e.Ended(missed)
	}
}

// RunNow starts an update outside the schedule.
func (e *Engine) RunNow(ctx context.Context, hostID string) (Run, error) {
	policy, err := e.Store.Policy(ctx, hostID)
	if err != nil {
		return Run{}, err
	}
	return e.start(ctx, policy, "manual-"+uuid.NewString())
}

func (e *Engine) start(ctx context.Context, policy Policy, slot string) (Run, error) {
	run := Run{ID: runID(policy.HostID, slot), HostID: policy.HostID, Slot: slot, State: StateRunning, StartedAt: e.now().UTC(), Changes: []Change{}, BrokenServices: []string{}}
	e.mu.Lock()
	running, err := e.Store.runs(ctx, `WHERE host_id=? AND state=?`, policy.HostID, StateRunning)
	if err == nil && len(running) > 0 {
		err = ErrBusy
	}
	if err == nil {
		err = e.Store.save(ctx, run)
	}
	e.mu.Unlock()
	if err != nil {
		return run, err
	}
	output, err := e.Exec(ctx, policy.HostID, launchScript(run.ID, policy), time.Minute)
	if has(output, "__STARTED__") {
		if e.Began != nil {
			e.Began(policy.HostID, true)
		}
		if e.Started != nil {
			e.Started(run)
		}
		return run, nil
	}
	reason := lineAfter(output, "__FAILED__")
	if reason == "" && err != nil {
		reason = err.Error()
	}
	if reason == "" {
		reason = clip(output, 300)
	}
	if dropErr := e.Store.drop(context.WithoutCancel(ctx), run.ID); dropErr != nil {
		log.Printf("auto update: %v", dropErr)
	}
	return run, errors.New(reason)
}

// follow reads a running update and closes it once it ended.
func (e *Engine) follow(ctx context.Context, run Run) {
	now := e.now()
	// The start may still be on its way.
	if now.Sub(run.StartedAt) < 90*time.Second && now.After(run.StartedAt) {
		return
	}
	output, err := e.Exec(ctx, run.HostID, pollScript(run.ID), 30*time.Second)
	switch {
	case err == nil && has(output, "__EXIT__"):
		parseResult(&run, output)
	case err == nil && (has(output, "__NONE__") || has(output, "__LOST__")):
		run.State, run.Error = StateFailed, "更新在主机上中断了（主机重启或进程被结束） / The update was interrupted on the host (a restart, or its process ended)"
	case err == nil && now.Sub(run.StartedAt) > slowLimit:
		run.State, run.Error = StateFailed, "6 小时内没有结束，请到主机上检查软件包管理器 / It did not end within 6 hours; check the package manager on the host"
	case err != nil && now.Sub(run.StartedAt) > runLimit:
		run.State, run.Error = StateFailed, "90 分钟内没有结束，请到主机上检查软件包管理器 / It did not end within 90 minutes; check the package manager on the host"
	default:
		// Extended while it runs, so a long update stays quiet to its end.
		if e.Began != nil {
			e.Began(run.HostID, true)
		}
		return
	}
	finished := now.UTC()
	run.FinishedAt = &finished
	if err = e.Store.save(ctx, run); err != nil {
		log.Printf("auto update: %v", err)
		return
	}
	if e.Began != nil {
		e.Began(run.HostID, false)
	}
	if e.Ended != nil {
		e.Ended(run)
	}
}

// checkReboots asks, hourly, the hosts whose last run wanted a restart
// whether they still do.
func (e *Engine) checkReboots(ctx context.Context, now time.Time) {
	e.mu.Lock()
	due := now.Sub(e.lastReboot) >= time.Hour
	if due {
		e.lastReboot = now
	}
	e.mu.Unlock()
	if !due || e.RebootDone == nil {
		return
	}
	policies, err := e.Store.Policies(ctx)
	if err != nil {
		return
	}
	for _, policy := range policies {
		runs, err := e.Store.Runs(ctx, policy.HostID)
		if err != nil {
			continue
		}
		for _, run := range runs {
			if run.State != StateDone && run.State != StateFailed {
				continue
			}
			if run.RebootRequired {
				output, err := e.Exec(ctx, policy.HostID, rebootScript, time.Minute)
				if err == nil && has(output, "__NO_REBOOT__") {
					run.RebootRequired = false
					if e.Store.save(ctx, run) == nil {
						e.RebootDone(policy.HostID)
					}
				}
			}
			break
		}
	}
}
