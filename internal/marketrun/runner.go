// Package marketrun connects the software market to hosts: it probes hosts,
// evaluates compatibility, and runs install/uninstall jobs as software tasks
// whose logs stream from the host while the job runs detached there.
package marketrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

type Operations interface {
	Run(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest) (operations.Result, error)
}

type HostAccess interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

var ErrBlocked = errors.New("the host does not meet the requirements")

// Runner implements software.MarketExecutor.
type Runner struct {
	Ops         Operations
	Poll        time.Duration
	MaxDuration time.Duration
	// Relay sends downloads the host could not make itself (see relay.go).
	Relay Relay
}

func (r *Runner) ExecuteMarket(ctx context.Context, user hosts.User, host hosts.Host, task software.Task, log func(stream, message string) error, stage func(stage string) error) (string, error) {
	appID := strings.TrimPrefix(task.Software, market.SoftwarePrefix)
	entry, _ := market.Get(appID)
	limit := r.MaxDuration
	if limit <= 0 {
		limit = 90 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	_ = log("system", fmt.Sprintf("%s %s %s → %s", task.Operation, entry.Name, task.Version, nonEmpty(host.Name, host.Address)))
	launch := protocol.OperationRequest{Area: "market", Action: task.Operation, Name: appID, Version: task.Version, Job: task.ID, Confirm: true}
	if IsPurge(task) {
		launch.Scope = "purge"
	}
	started, err := r.Ops.Run(ctx, user, host.ID, launch)
	if err != nil {
		detail := strings.TrimSpace(started.Output)
		if detail != "" {
			_ = log("stderr", tail(detail, 2000))
		}
		// The task log must say why: the error alone only reaches the
		// task's summary line.
		_ = log("stderr", "无法在主机上启动任务 / the host could not start the job: "+tail(err.Error(), 1000))
		return "", fmt.Errorf("无法在主机上启动任务：%v", err)
	}
	_ = log("system", "host job started ("+strings.TrimSpace(strings.TrimPrefix(firstLine(started.Output), "@@STARTED"))+")")
	return r.follow(ctx, user, host, task, entry, 0, log, stage)
}

// ResumeMarket follows a host job again after a panel restart. The host keeps
// the whole job log, so it is read from the start; the first replay output
// lines are already in the task log and are not written twice.
func (r *Runner) ResumeMarket(ctx context.Context, user hosts.User, host hosts.Host, task software.Task, replay int, log func(stream, message string) error, stage func(stage string) error) (string, error) {
	entry, _ := market.Get(strings.TrimPrefix(task.Software, market.SoftwarePrefix))
	return r.follow(ctx, user, host, task, entry, replay, log, stage)
}

func (r *Runner) follow(ctx context.Context, user hosts.User, host hosts.Host, task software.Task, entry market.Entry, replay int, log func(stream, message string) error, stage func(stage string) error) (string, error) {
	poll := r.Poll
	if poll <= 0 {
		poll = 900 * time.Millisecond
	}
	var (
		offset   int64
		partial  string
		results  = map[string]string{}
		order    []string
		lastErr  string
		failures int
		// pending is a relay request read while replaying the log after a
		// restart: it is still open when nothing follows it.
		pending string
	)
	// output writes one line of host output unless it is being replayed.
	output := func(stream, message string) {
		if replay > 0 {
			replay--
			return
		}
		_ = log(stream, message)
	}
	handle := func(line string) {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "@@FETCH ") {
			request := strings.TrimSpace(strings.TrimPrefix(line, "@@FETCH "))
			if replay > 0 {
				replay--
				pending = request
				return
			}
			pending = ""
			_ = log("system", "主机请求面板代下载 / the host asked the panel to download a file")
			r.relay(ctx, user, host, request, log)
			return
		}
		if replay > 0 {
			pending = "" // answered before the restart
		}
		switch {
		case strings.HasPrefix(line, "@@STAGE "):
			name := strings.TrimSpace(strings.TrimPrefix(line, "@@STAGE "))
			_ = stage(name)
			// Recorded in the log too, so the output can be shown per step.
			output("stage", name)
		case strings.HasPrefix(line, "@@RESULT "):
			key, value, _ := strings.Cut(strings.TrimPrefix(line, "@@RESULT "), "=")
			value = strings.ReplaceAll(value, "{host}", host.Address)
			if _, seen := results[key]; !seen {
				order = append(order, key)
			}
			results[key] = value
		case strings.HasPrefix(line, "@@ERROR "):
			lastErr = strings.TrimSpace(strings.TrimPrefix(line, "@@ERROR "))
			output("stderr", lastErr)
		default:
			if len(line) > 2000 {
				line = line[:2000] + "…"
			}
			stream := "stdout"
			if strings.HasPrefix(line, "WARN:") {
				stream = "warning"
			}
			output(stream, line)
		}
	}
	for {
		select {
		case <-ctx.Done():
			stopCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
			_, _ = r.Ops.Run(stopCtx, user, host.ID, protocol.OperationRequest{Area: "market", Action: "cancel", Job: task.ID, Confirm: true})
			stop()
			return "", ctx.Err()
		case <-time.After(poll):
		}
		status, err := r.Ops.Run(ctx, user, host.ID, protocol.OperationRequest{Area: "market", Action: "status", Job: task.ID, Offset: offset})
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			failures++
			if failures == 1 || failures%10 == 0 {
				_ = log("system", "status poll failed, retrying: "+err.Error())
			}
			if failures > 60 {
				return "", fmt.Errorf("与主机的连接中断，无法读取任务状态：%v", err)
			}
			continue
		}
		failures = 0
		head, body, _ := strings.Cut(status.Output, "@@LOG\n")
		exit := ""
		for _, line := range strings.Split(head, "\n") {
			switch {
			case strings.HasPrefix(line, "@@NOJOB"):
				return "", errors.New("主机上找不到该任务（可能主机已重启） / the job is missing on the host")
			case strings.HasPrefix(line, "@@NEXT "):
				if n, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "@@NEXT ")), 10, 64); err == nil && n >= offset {
					offset = n
				}
			case strings.HasPrefix(line, "@@EXIT "):
				exit = strings.TrimSpace(strings.TrimPrefix(line, "@@EXIT "))
			}
		}
		partial += body
		lines := strings.Split(partial, "\n")
		partial = lines[len(lines)-1]
		for _, line := range lines[:len(lines)-1] {
			handle(line)
		}
		if pending != "" && replay == 0 {
			request := pending
			pending = ""
			_ = log("system", "继续面板代下载 / resuming the panel download")
			r.relay(ctx, user, host, request, log)
		}
		if exit == "" {
			continue
		}
		if partial != "" {
			handle(partial)
			partial = ""
		}
		if len(results) > 0 {
			payload, _ := json.Marshal(orderedResults(order, results))
			_ = log("result", string(payload))
		}
		if exit != "0" {
			if lastErr == "" {
				lastErr = "安装脚本退出码 " + exit
			}
			return "", errors.New(lastErr)
		}
		return summary(task, entry, results), nil
	}
}

type resultItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func orderedResults(order []string, values map[string]string) []resultItem {
	out := make([]resultItem, 0, len(order))
	for _, key := range order {
		out = append(out, resultItem{key, values[key]})
	}
	return out
}

func summary(task software.Task, entry market.Entry, r map[string]string) string {
	if IsPurge(task) {
		return fmt.Sprintf("已卸载 %s %s 并删除数据", entry.Name, task.Version)
	}
	if task.Operation == "uninstall" {
		return fmt.Sprintf("已卸载 %s %s", entry.Name, task.Version)
	}
	parts := []string{fmt.Sprintf("已安装 %s %s", entry.Name, nonEmpty(r["version"], task.Version))}
	if r["dir"] != "" {
		parts = append(parts, "目录 "+r["dir"])
	}
	if r["status"] != "" {
		parts = append(parts, "服务 "+r["status"])
	}
	if r["port"] != "" {
		parts = append(parts, "端口 "+r["port"])
	}
	return strings.Join(parts, " · ")
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func firstLine(s string) string { line, _, _ := strings.Cut(strings.TrimSpace(s), "\n"); return line }

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// Service answers the market API.
type Service struct {
	Ops      Operations
	Hosts    HostAccess
	Software *software.Service
	Catalog  *market.Discoverer
	Sources  *market.SourceMonitor

	mu         sync.Mutex
	probes     map[string]probeResult
	refreshing map[string]bool
}

// CheckSources probes all catalog download sources/mirrors in real time and,
// when hostID is supplied and cached host facts exist, annotates per-host
// reachability so the UI can distinguish direct host downloads vs panel relay.
func (s *Service) CheckSources(ctx context.Context, user hosts.User, hostID string, refresh bool) market.SourceMonitorReport {
	s.mu.Lock()
	if s.Sources == nil {
		s.Sources = market.NewSourceMonitor()
	}
	mon := s.Sources
	var hostNetwork map[string]bool
	hostID = strings.TrimSpace(hostID)
	if hostID != "" && s.probes != nil {
		if cached, ok := s.probes[hostID]; ok {
			hostNetwork = cached.facts.Network
		}
	}
	s.mu.Unlock()

	if hostID != "" && s.Hosts != nil {
		if _, err := s.Hosts.AuthorizeHost(user, hostID); err != nil {
			hostID = ""
			hostNetwork = nil
		}
	}

	report := mon.Check(ctx, refresh)
	if hostID != "" {
		report.HostID = hostID
		if len(hostNetwork) > 0 {
			for i := range report.Sources {
				if ok, exists := hostNetwork[report.Sources[i].Host]; exists {
					v := ok
					report.Sources[i].HostReachable = &v
				}
			}
		}
	}
	return report
}

type probeResult struct {
	facts market.Facts
	at    time.Time
}

type CheckResult struct {
	HostID    string            `json:"hostId"`
	Mode      string            `json:"mode"`
	Facts     market.Facts      `json:"facts"`
	Apps      []market.AppCheck `json:"apps"`
	CheckedAt time.Time         `json:"checkedAt"`
}

func mode(host hosts.Host) string {
	if host.ConnectionMode == "agent" {
		return "agent"
	}
	return "direct"
}

func (s *Service) facts(ctx context.Context, user hosts.User, host hosts.Host, refresh bool, maxAge time.Duration) (market.Facts, time.Time, error) {
	s.mu.Lock()
	if s.probes == nil {
		s.probes = map[string]probeResult{}
	}
	cached, ok := s.probes[host.ID]
	s.mu.Unlock()
	if ok && !refresh && time.Since(cached.at) < maxAge {
		return cached.facts, cached.at, nil
	}
	// An older answer is shown at once and refreshed behind it: the probe
	// waits for every download source to answer, which takes seconds. Facts
	// change rarely and the card shows when they were taken, so a result up
	// to six hours old still opens the page at once.
	if ok && !refresh && time.Since(cached.at) < 6*time.Hour {
		s.refreshFacts(ctx, user, host)
		return cached.facts, cached.at, nil
	}
	return s.probeFacts(ctx, user, host)
}

func (s *Service) refreshFacts(ctx context.Context, user hosts.User, host hosts.Host) {
	s.mu.Lock()
	if s.refreshing == nil {
		s.refreshing = map[string]bool{}
	}
	busy := s.refreshing[host.ID]
	s.refreshing[host.ID] = true
	s.mu.Unlock()
	if busy {
		return
	}
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.refreshing, host.ID)
			s.mu.Unlock()
		}()
		background, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		_, _, _ = s.probeFacts(background, user, host)
	}()
}

func (s *Service) probeFacts(ctx context.Context, user hosts.User, host hosts.Host) (market.Facts, time.Time, error) {
	result, err := s.Ops.Run(ctx, user, host.ID, protocol.OperationRequest{Area: "market", Action: "probe"})
	if err != nil {
		return market.Facts{}, time.Time{}, err
	}
	facts := market.ParseFacts(result.Output)
	now := time.Now()
	s.mu.Lock()
	s.probes[host.ID] = probeResult{facts, now}
	s.mu.Unlock()
	return facts, now, nil
}

func (s *Service) Check(ctx context.Context, user hosts.User, hostID string, refresh bool) (CheckResult, error) {
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return CheckResult{}, hosts.ErrDenied
	}
	facts, at, err := s.facts(ctx, user, host, refresh, 2*time.Minute)
	if err != nil {
		return CheckResult{}, err
	}
	state := s.Catalog.Catalog(false)
	out := CheckResult{HostID: host.ID, Mode: mode(host), Facts: facts, CheckedAt: at}
	for _, e := range state.Entries {
		out.Apps = append(out.Apps, market.Evaluate(e, facts, out.Mode))
	}
	return out, nil
}

type Installed struct {
	App       string            `json:"app"`
	Name      string            `json:"name"`
	Category  string            `json:"category"`
	Version   string            `json:"version"`
	Line      string            `json:"line"`
	Kind      string            `json:"kind"`
	Dir       string            `json:"dir"`
	Services  []string          `json:"services"`
	Status    map[string]string `json:"status"`
	Port      string            `json:"port,omitempty"`
	Reported  string            `json:"reported,omitempty"`
	Installed string            `json:"installedAt,omitempty"`
	Packages  string            `json:"packages,omitempty"`
}

func (s *Service) Installed(ctx context.Context, user hosts.User, hostID string) ([]Installed, error) {
	if _, err := s.Hosts.AuthorizeHost(user, hostID); err != nil {
		return nil, hosts.ErrDenied
	}
	result, err := s.Ops.Run(ctx, user, hostID, protocol.OperationRequest{Area: "market", Action: "list"})
	if err != nil {
		return nil, err
	}
	return ParseInstalled(result.Output), nil
}

func ParseInstalled(output string) []Installed {
	var items []Installed
	var current *Installed
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if strings.HasPrefix(line, "## ") {
			items = append(items, Installed{Status: map[string]string{}})
			current = &items[len(items)-1]
			continue
		}
		if current == nil {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch {
		case key == "app":
			current.App = value
		case key == "version":
			current.Version = value
		case key == "line":
			current.Line = value
		case key == "kind":
			current.Kind = value
		case key == "dir":
			current.Dir = value
		case key == "service":
			if value != "" {
				current.Services = strings.Split(value, ",")
			}
		case key == "port":
			current.Port = value
		case key == "reported":
			current.Reported = value
		case key == "installed":
			current.Installed = value
		case key == "packages":
			current.Packages = value
		case strings.HasPrefix(key, "status."):
			current.Status[strings.TrimPrefix(key, "status.")] = value
		}
	}
	for i := range items {
		if e, ok := market.Get(items[i].App); ok {
			items[i].Name, items[i].Category = e.Name, e.Category
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].App < items[j].App || items[i].App == items[j].App && market.CompareVersions(items[i].Version, items[j].Version) > 0
	})
	return items
}

// BlockedError carries the reasons a line is not installable.
type BlockedError struct{ Reasons []market.Reason }

func (e *BlockedError) Error() string { return ErrBlocked.Error() }
func (e *BlockedError) Unwrap() error { return ErrBlocked }

// Start creates and starts an install or uninstall task. Installs are
// re-checked against a fresh probe so a blocked line cannot be forced.
func (s *Service) Start(ctx context.Context, user hosts.User, hostID, operation, appID, version string) (software.Task, error) {
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return software.Task{}, hosts.ErrDenied
	}
	if operation == "install" {
		entry, ok := s.Catalog.Entry(appID)
		if !ok {
			return software.Task{}, software.ErrUnsupportedSoftware
		}
		_, line, err := market.ValidateVersion(appID, version)
		if err != nil {
			return software.Task{}, software.ErrInvalidVersion
		}
		// A version the catalog does not list (a bare line "1.30", a typo)
		// would only fail minutes later at the download (MK-01).
		if !listedVersion(entry, line.ID, version) {
			return software.Task{}, software.ErrInvalidVersion
		}
		facts, _, err := s.facts(ctx, user, host, false, 5*time.Minute)
		if err != nil {
			return software.Task{}, err
		}
		check := market.Evaluate(entry, facts, mode(host))
		for _, l := range check.Lines {
			if l.Line == line.ID && (l.Status == "blocked" || l.Status == "deps") {
				var blocking []market.Reason
				for _, r := range l.Reasons {
					if r.Level == "block" || r.Level == "dep" {
						blocking = append(blocking, r)
					}
				}
				return software.Task{}, &BlockedError{Reasons: blocking}
			}
		}
	}
	task, err := s.Software.Create(ctx, user, hostID, operation, market.SoftwarePrefix+appID, version, "")
	if err != nil {
		return software.Task{}, err
	}
	if err := s.Software.Start(ctx, user, task.ID); err != nil {
		return task, err
	}
	s.mu.Lock()
	delete(s.probes, hostID)
	s.mu.Unlock()
	return s.Software.Get(ctx, user, task.ID)
}

// IsPurge reports an uninstall that also deletes the app's data directory.
func IsPurge(task software.Task) bool {
	return task.Operation == "uninstall" && task.TargetDir == market.DataRoot
}

// listedVersion reports whether version can be a release on its line: one
// the catalog lists, or an older one of the same shape (the catalog keeps
// only the newest few). A bare line such as "1.30" where releases are
// "1.30.7" is refused. A line with no known versions accepts any
// well-formed version, as before.
func listedVersion(entry market.Entry, lineID, version string) bool {
	version = strings.TrimSpace(version)
	for _, line := range entry.Lines {
		if line.ID != lineID {
			continue
		}
		if len(line.Versions) == 0 {
			return true
		}
		for _, known := range line.Versions {
			if known == version {
				return true
			}
		}
		return strings.Count(version, ".") == strings.Count(line.Versions[0], ".") && version != line.ID
	}
	return true
}
