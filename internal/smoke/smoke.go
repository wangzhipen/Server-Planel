// Package smoke is the post-upgrade gate: right after a new panel release
// starts, deploy/upgrade.sh asks it to prove the release works against the
// real hosts — every Agent that was online just before the restart must
// reconnect and answer read-only operations (overview, processes, services)
// on Linux and Windows alike. A failed gate makes upgrade.sh roll back.
package smoke

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

// Check is one step against one host or the panel itself.
type Check struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	MS    int64  `json:"ms"`
	Error string `json:"error,omitempty"`
}

// HostResult is what one host answered.
type HostResult struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	OS     string  `json:"os"`
	OK     bool    `json:"ok"`
	Checks []Check `json:"checks"`
}

// Report is the gate's verdict. OK is false when the panel itself is broken
// or when at least half of the expected hosts fail (a systematic break, not
// one host's own network trouble); single failures are reported as warnings.
type Report struct {
	OK       bool         `json:"ok"`
	Version  string       `json:"version"`
	Started  time.Time    `json:"startedAt"`
	Finished time.Time    `json:"finishedAt"`
	Panel    []Check      `json:"panel"`
	Hosts    []HostResult `json:"hosts"`
	Failed   int          `json:"failedHosts"`
	Summary  string       `json:"summary"`
	// Offline lists the hosts that were registered but already offline
	// before the upgrade. They are not checked and never fail the gate, but
	// a report that only counted the hosts it checked made "3 of 3 passed"
	// look like every host was fine.
	Offline []OfflineHost `json:"offlineHosts,omitempty"`
}

// OfflineHost is a registered Agent host that was not online before the
// upgrade.
type OfflineHost struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	LastHeartbeatAt *time.Time `json:"lastHeartbeatAt,omitempty"`
	OfflineSeconds  int64      `json:"offlineSeconds,omitempty"`
	OS              string     `json:"os"`
}

type Runner struct {
	DB         *sql.DB
	Operations *operations.Service
	Dir        string
	Version    string
	// Started is when this panel process started; Agents seen within two
	// minutes before it were online across the upgrade and are expected back.
	Started time.Time
	// Exclude lists host IDs the gate must never touch (PANEL_UPGRADE_SMOKE_EXCLUDE).
	Exclude []string
	Wait    time.Duration

	mu    sync.Mutex
	token string
}

func (r *Runner) tokenPath() string { return filepath.Join(r.Dir, "smoke.token") }
func (r *Runner) lastPath() string  { return filepath.Join(r.Dir, "smoke-last.json") }

// Init writes a fresh token that only this panel's user and root can read;
// upgrade.sh presents it, so nothing else can trigger a run.
func (r *Runner) Init() error {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := hex.EncodeToString(raw)
	if err := os.WriteFile(r.tokenPath(), []byte(token+"\n"), 0o600); err != nil {
		return err
	}
	r.mu.Lock()
	r.token = token
	r.mu.Unlock()
	return nil
}

// Handler serves POST /internal/smoke for upgrade.sh.
func (r *Runner) Handler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		r.mu.Lock()
		token := r.token
		r.mu.Unlock()
		presented := strings.TrimSpace(request.Header.Get("X-Smoke-Token"))
		if request.Method != http.MethodPost || token == "" || subtle.ConstantTimeCompare([]byte(presented), []byte(token)) != 1 {
			http.NotFound(writer, request)
			return
		}
		report := r.Run(request.Context())
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(report)
	})
}

// Last is the most recent report, for the settings page.
func (r *Runner) Last() (Report, bool) {
	raw, err := os.ReadFile(r.lastPath())
	if err != nil {
		return Report{}, false
	}
	var report Report
	return report, json.Unmarshal(raw, &report) == nil
}

type expected struct{ id, name, os string }

// expectedHosts splits the enabled Agent hosts that have ever connected into
// those online just before the upgrade, which must come back, and those that
// were already offline, which are only reported.
func (r *Runner) expectedHosts(ctx context.Context, now time.Time) ([]expected, []OfflineHost, error) {
	rows, err := r.DB.QueryContext(ctx, "SELECT h.id, h.name, h.os, a.last_heartbeat_at FROM agents a JOIN hosts h ON h.id = a.host_id WHERE h.enabled AND h.connection_mode = 'agent' AND a.last_heartbeat_at IS NOT NULL ORDER BY h.name, h.id")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var list []expected
	var offline []OfflineHost
	for rows.Next() {
		var item expected
		var heartbeat any
		if err := rows.Scan(&item.id, &item.name, &item.os, &heartbeat); err != nil {
			return nil, nil, err
		}
		if r.excluded(item.id) {
			continue
		}
		seen, ok := asTime(heartbeat)
		if ok && seen.After(r.Started.Add(-2*time.Minute)) {
			list = append(list, item)
			continue
		}
		host := OfflineHost{ID: item.id, Name: item.name, OS: item.os}
		if ok {
			seen = seen.UTC()
			host.LastHeartbeatAt = &seen
			if since := now.Sub(seen); since > 0 {
				host.OfflineSeconds = int64(since / time.Second)
			}
		}
		offline = append(offline, host)
	}
	return list, offline, rows.Err()
}

func (r *Runner) heartbeatSince(ctx context.Context, hostID string) bool {
	var heartbeat any
	if r.DB.QueryRowContext(ctx, "SELECT last_heartbeat_at FROM agents WHERE host_id = ?", hostID).Scan(&heartbeat) != nil {
		return false
	}
	seen, ok := asTime(heartbeat)
	return ok && seen.After(r.Started)
}

func asTime(value any) (time.Time, bool) {
	switch v := value.(type) {
	case time.Time:
		return v, true
	case string:
		t, err := time.Parse(time.RFC3339Nano, v)
		return t, err == nil
	case []byte:
		t, err := time.Parse(time.RFC3339Nano, string(v))
		return t, err == nil
	}
	return time.Time{}, false
}

func timed(name string, run func() error) Check {
	started := time.Now()
	err := run()
	check := Check{Name: name, OK: err == nil, MS: time.Since(started).Milliseconds()}
	if err != nil {
		check.Error = err.Error()
	}
	return check
}

// Run performs the gate and stores the report.
func (r *Runner) Run(ctx context.Context) Report {
	report := Report{Version: r.Version, Started: time.Now().UTC()}
	wait := r.Wait
	if wait <= 0 {
		wait = 2 * time.Minute
	}
	report.Panel = append(report.Panel, timed("database", func() error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return r.DB.PingContext(ctx)
	}))
	var list []expected
	report.Panel = append(report.Panel, timed("hosts", func() (err error) {
		list, report.Offline, err = r.expectedHosts(ctx, report.Started)
		return err
	}))
	panelOK := true
	for _, check := range report.Panel {
		panelOK = panelOK && check.OK
	}
	results := make([]HostResult, len(list))
	var group sync.WaitGroup
	for index, item := range list {
		group.Add(1)
		go func(index int, item expected) {
			defer group.Done()
			results[index] = r.checkHost(ctx, item, wait)
		}(index, item)
	}
	group.Wait()
	report.Hosts = results
	for _, host := range results {
		if !host.OK {
			report.Failed++
		}
	}
	report.OK = panelOK && (report.Failed == 0 || report.Failed*2 < len(results))
	report.Summary = fmt.Sprintf("panel %s; %d of %d hosts passed", map[bool]string{true: "ok", false: "FAILED"}[panelOK], len(results)-report.Failed, len(results))
	if len(report.Offline) > 0 {
		names := make([]string, 0, len(report.Offline))
		for _, host := range report.Offline {
			names = append(names, host.Name)
		}
		report.Summary += fmt.Sprintf("; %d already offline before the upgrade (not checked): %s", len(report.Offline), strings.Join(names, ", "))
	}
	report.Finished = time.Now().UTC()
	if raw, err := json.MarshalIndent(report, "", "  "); err == nil {
		_ = os.WriteFile(r.lastPath(), raw, 0o640)
	}
	return report
}

func (r *Runner) checkHost(ctx context.Context, item expected, wait time.Duration) HostResult {
	result := HostResult{ID: item.id, Name: item.name, OS: item.os}
	deadline := time.Now().Add(wait)
	reconnect := timed("reconnect", func() error {
		for !r.heartbeatSince(ctx, item.id) {
			if time.Now().After(deadline) {
				return errors.New("Agent 没有在规定时间内重新连上新面板")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		return nil
	})
	result.Checks = append(result.Checks, reconnect)
	if !reconnect.OK {
		return result
	}
	system := hosts.User{ID: "system-upgrade-check", Role: "admin"}
	for _, step := range []protocol.OperationRequest{{Area: "overview", Action: "get"}, {Area: "processes", Action: "list"}, {Area: "services", Action: "list"}} {
		step := step
		result.Checks = append(result.Checks, timed(step.Area+"."+step.Action, func() error {
			// The tunnel can come back a little after the heartbeat; retry
			// until the overall deadline.
			for {
				callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
				_, err := r.Operations.Run(callCtx, system, item.id, step)
				cancel()
				if err == nil || time.Now().After(deadline) || ctx.Err() != nil {
					return err
				}
				time.Sleep(3 * time.Second)
			}
		}))
	}
	result.OK = true
	for _, check := range result.Checks {
		result.OK = result.OK && check.OK
	}
	return result
}

func (r *Runner) excluded(hostID string) bool {
	for _, id := range r.Exclude {
		if strings.TrimSpace(id) == hostID {
			return true
		}
	}
	return false
}
