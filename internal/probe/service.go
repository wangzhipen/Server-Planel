package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Runner runs a shell script on a managed host (Agent or SSH).
type Runner func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error)

// Alert is one notification. Channels limits the destinations (empty = every
// channel subscribed to probe alerts); Done reports each delivery.
type Alert struct {
	// Key is the check and condition (down, slow, cert ...): the alert and
	// its recovery share it.
	Key      string
	Level    string
	Title    string
	Text     string
	Resolved bool
	Channels []string
	Done     func(channel, name string, err error)
}

type Service struct {
	Store  *Store
	Runner Runner
	// SpecRunner probes from hosts that have no POSIX shell (Windows): it
	// returns the node's output and true when it handled the host.
	SpecRunner func(ctx context.Context, hostID string, spec Spec, timeout time.Duration) (string, bool, error)
	// NodeAddress returns a managed host's configured address (map page).
	NodeAddress NodeAddressFunc
	// Hosts lists the managed hosts usable as probe nodes.
	Hosts func(context.Context) []Node
	// Notify sends an alert and returns how many channels it went to.
	Notify func(Alert) int
	// OnIncident is called asynchronously when a down incident opens (AI Incident Agent + blackbox hook).
	OnIncident func(ctx context.Context, check Check, incident Incident, results []Result)
	Now        func() time.Time

	placeMu    sync.Mutex
	places     map[string]placeEntry
	placesBusy bool
	// Public runs probes from Globalping's public nodes.
	Public *Globalping
	// Seal and Open protect the Globalping token at rest.
	Seal func(string) (string, error)
	Open func(string) (string, error)

	mu        sync.Mutex
	inflight  map[string]bool
	escalated map[string]time.Time
	started   bool
	token     *string
	alertMu   sync.Mutex
	// flaps tracks checks that keep going down and back (flap.go).
	flapMu sync.Mutex
	flaps  map[string]*flapState
	// quota is the last Globalping quota answer (or failure), reused for a
	// minute: from mainland China the API often does not answer at all, and
	// every page visit waited the full timeout for it.
	quota      map[string]any
	quotaErr   error
	quotaUntil time.Time
}

func NewService(store *Store) *Service {
	service := &Service{Store: store, Now: time.Now, inflight: map[string]bool{}}
	service.Public = &Globalping{Token: service.publicToken}
	return service
}

// Settings are the probe page's own settings.
type Settings struct {
	PublicNodes     bool `json:"publicNodes"`
	TokenConfigured bool `json:"tokenConfigured"`
}

const (
	settingPublic = "public_nodes"
	settingToken  = "globalping_token"
)

func (s *Service) Settings(ctx context.Context) Settings {
	enabled, _ := s.Store.Setting(ctx, settingPublic)
	return Settings{PublicNodes: enabled == "1", TokenConfigured: s.publicToken() != ""}
}

// SaveSettings switches public nodes and sets (non-empty), keeps (nil) or
// clears (empty) the Globalping token.
func (s *Service) SaveSettings(ctx context.Context, publicNodes *bool, token *string) (Settings, error) {
	if publicNodes != nil {
		value := "0"
		if *publicNodes {
			value = "1"
		}
		if err := s.Store.SetSetting(ctx, settingPublic, value); err != nil {
			return Settings{}, err
		}
	}
	if token != nil {
		value := strings.TrimSpace(*token)
		if len(value) > 200 || strings.ContainsAny(value, " \r\n\t") {
			return Settings{}, fmt.Errorf("%w: token", ErrInvalid)
		}
		stored := value
		if value != "" && s.Seal != nil {
			sealed, err := s.Seal(value)
			if err != nil {
				return Settings{}, err
			}
			stored = sealed
		}
		if err := s.Store.SetSetting(ctx, settingToken, stored); err != nil {
			return Settings{}, err
		}
		s.mu.Lock()
		s.token, s.quotaUntil = &value, time.Time{}
		s.mu.Unlock()
	}
	return s.Settings(ctx), nil
}

func (s *Service) publicToken() string {
	s.mu.Lock()
	cached := s.token
	s.mu.Unlock()
	if cached != nil {
		return *cached
	}
	stored, err := s.Store.Setting(context.Background(), settingToken)
	if err != nil {
		return ""
	}
	if stored != "" && s.Open == nil {
		return "" // not wired yet; read again once the sealer is there
	}
	if stored != "" {
		if opened, err := s.Open(stored); err == nil {
			stored = opened
		} else {
			stored = ""
		}
	}
	s.mu.Lock()
	s.token = &stored
	s.mu.Unlock()
	return stored
}

// PublicQuota reports the public nodes' remaining hourly quota.
func (s *Service) PublicQuota(ctx context.Context) (map[string]any, error) {
	if s.Public == nil {
		return nil, fmt.Errorf("%w: public nodes are not configured", ErrInvalid)
	}
	s.mu.Lock()
	if time.Now().Before(s.quotaUntil) {
		quota, err := s.quota, s.quotaErr
		s.mu.Unlock()
		return quota, err
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	quota, err := s.Public.Quota(ctx)
	if ctx.Err() == context.Canceled {
		return quota, err // the caller left; not an answer worth keeping
	}
	s.mu.Lock()
	s.quota, s.quotaErr, s.quotaUntil = quota, err, time.Now().Add(time.Minute)
	s.mu.Unlock()
	return quota, err
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func newID() string {
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	return "pc-" + hex.EncodeToString(buffer)
}

// Nodes lists the panel, every enabled managed host and, when enabled, the
// public node groups.
func (s *Service) Nodes(ctx context.Context) []Node {
	nodes := []Node{{ID: PanelNode, Name: "面板服务器", Kind: "panel", Online: true}}
	if s.Hosts != nil {
		hosts := s.Hosts(ctx)
		sort.Slice(hosts, func(i, j int) bool { return hosts[i].Name < hosts[j].Name })
		nodes = append(nodes, hosts...)
	}
	if s.Public != nil && s.Settings(ctx).PublicNodes {
		for _, group := range publicGroups {
			nodes = append(nodes, Node{ID: group.ID, Name: group.Name, Kind: "public", Online: true, Limit: group.size(), Detail: group.Detail})
		}
	}
	return nodes
}

func (s *Service) resolveNodes(ctx context.Context, ids []string) ([]Node, error) {
	if len(ids) == 0 {
		ids = []string{PanelNode}
	}
	known := map[string]Node{}
	for _, node := range s.Nodes(ctx) {
		known[node.ID] = node
	}
	nodes := []Node{}
	for _, id := range ids {
		node, ok := known[id]
		if !ok {
			if isPublic(id) {
				// A saved check keeps its public groups while they are off;
				// they report "skipped" instead of failing the check.
				if group, found := publicGroupByID(id); found {
					nodes = append(nodes, Node{ID: id, Name: group.Name, Kind: "public"})
					continue
				}
			}
			return nil, fmt.Errorf("%w: unknown node %s", ErrInvalid, id)
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// runSpec probes from every node at once. Public groups answer with one
// result per probe, or one folded result when expand is false.
func (s *Service) runSpec(ctx context.Context, spec Spec, nodes []Node, expand bool) []Result {
	groups := make([][]Result, len(nodes))
	var wait sync.WaitGroup
	publicOn := s.Settings(ctx).PublicNodes
	for index, node := range nodes {
		wait.Add(1)
		go func(index int, node Node) {
			defer wait.Done()
			switch {
			case node.ID == PanelNode:
				result := s.runPanel(ctx, spec)
				result.NodeName = node.Name
				groups[index] = []Result{result}
			case node.Kind == "public":
				if !publicOn {
					groups[index] = []Result{{Node: node.ID, NodeName: node.Name, At: s.now(), Error: "公共节点已在拨测设置中关闭", Skipped: true}}
					return
				}
				results := s.runPublic(ctx, node, spec)
				if !expand {
					results = []Result{aggregatePublic(node, results)}
				}
				groups[index] = results
			default:
				result := s.runHost(ctx, node, spec)
				result.NodeName = node.Name
				groups[index] = []Result{result}
			}
		}(index, node)
	}
	wait.Wait()
	results := []Result{}
	for _, group := range groups {
		results = append(results, group...)
	}
	if spec.Kind == KindTrace {
		enrichHops(ctx, results)
	}
	return results
}

func summarize(results []Result) Summary {
	summary := Summary{}
	latencies := []float64{}
	for _, result := range results {
		if result.Skipped {
			summary.Skipped++
			continue
		}
		summary.Nodes++
		if !result.OK {
			summary.Failed++
			continue
		}
		summary.OK++
		latencies = append(latencies, result.Latency)
		if summary.Fastest == "" || result.Latency < summary.MinMs {
			summary.Fastest, summary.MinMs = result.NodeName, result.Latency
		}
		if result.Latency >= summary.MaxMs {
			summary.Slowest, summary.MaxMs = result.NodeName, result.Latency
		}
	}
	if len(latencies) > 0 {
		sort.Float64s(latencies)
		sum := 0.0
		for _, value := range latencies {
			sum += value
		}
		summary.AvgMs = float64(int(sum/float64(len(latencies))*100)) / 100
		summary.MedianMs = latencies[len(latencies)/2]
		summary.P95Ms = percentile(latencies, 0.95)
		summary.P99Ms = percentile(latencies, 0.99)
	}
	return summary
}

// Test runs a one-off probe (the "立即检测" tools); nothing is stored.
func (s *Service) Test(ctx context.Context, spec Spec, nodeIDs []string) ([]Result, Summary, error) {
	spec, err := spec.Normalize()
	if err != nil {
		return nil, Summary{}, err
	}
	if panelOnly(spec.Kind) || len(spec.Steps) > 0 {
		nodeIDs = []string{PanelNode}
	}
	nodes, err := s.resolveNodes(ctx, nodeIDs)
	if err != nil {
		return nil, Summary{}, err
	}
	if len(nodes) > 20 {
		return nil, Summary{}, fmt.Errorf("%w: at most 20 nodes", ErrInvalid)
	}
	results := s.runSpec(ctx, spec, nodes, true)
	return results, summarize(results), nil
}

// CheckView is a check with its statistics for the list.
type CheckView struct {
	Check
	Availability24h float64   `json:"availability24h"`
	Availability7d  float64   `json:"availability7d"`
	Availability30d float64   `json:"availability30d"`
	AvgMs24h        float64   `json:"avgMs24h"`
	Recent          []float64 `json:"recent"` // run latency, -1 = failed, -2 = no node could run; oldest first
	InMaintenance   bool      `json:"inMaintenance,omitempty"`
	// Budget is the error budget left under the SLO, when one is set.
	Budget *ErrorBudget `json:"budget,omitempty"`
}

// ErrorBudget is the downtime an SLO allows over the last 30 days (or since
// the check was created, when that is sooner) and how much of it is gone.
type ErrorBudget struct {
	Target         float64 `json:"target"`
	Days           float64 `json:"days"`
	AllowedMinutes float64 `json:"allowedMinutes"`
	UsedMinutes    float64 `json:"usedMinutes"`
	// Remaining is the share of the budget left, in percent; below zero
	// once the SLO is broken.
	Remaining float64 `json:"remaining"`
}

// errorBudget measures the budget of an SLO from the availability over the
// window, which is at most 30 days and at least an hour.
func errorBudget(target, availability float64, window time.Duration) *ErrorBudget {
	window = min(max(window, time.Hour), 30*24*time.Hour)
	minutes := window.Minutes()
	budget := &ErrorBudget{Target: target, Days: math.Round(window.Hours()/24*10) / 10}
	budget.AllowedMinutes = math.Round(minutes*(100-target)/100*10) / 10
	budget.UsedMinutes = math.Round(minutes*(100-availability)/100*10) / 10
	budget.Remaining = 100
	if budget.AllowedMinutes > 0 {
		budget.Remaining = math.Round((budget.AllowedMinutes-budget.UsedMinutes)/budget.AllowedMinutes*1000) / 10
	}
	return budget
}

func (s *Service) view(ctx context.Context, check Check) CheckView {
	now := s.now()
	view := CheckView{Check: check, Availability24h: -1, Availability7d: -1, Availability30d: -1, InMaintenance: inMaintenance(check.Maintenance, now)}
	view.Availability24h, view.AvgMs24h, _ = s.Store.Availability(ctx, check.ID, now.Add(-24*time.Hour))
	view.Availability7d, _, _ = s.Store.Availability(ctx, check.ID, now.Add(-7*24*time.Hour))
	view.Availability30d, _, _ = s.Store.Availability(ctx, check.ID, now.Add(-30*24*time.Hour))
	if check.Rules.SLO > 0 && view.Availability30d >= 0 {
		view.Budget = errorBudget(check.Rules.SLO, view.Availability30d, now.Sub(check.CreatedAt))
	}
	if runs, err := s.Store.Results(ctx, check.ID, now.Add(-24*time.Hour), 2000); err == nil {
		for _, result := range runs {
			if result.Node != RunNode {
				continue
			}
			switch {
			case result.Skipped:
				view.Recent = append(view.Recent, -2)
			case result.OK:
				view.Recent = append(view.Recent, result.Latency)
			default:
				view.Recent = append(view.Recent, -1)
			}
		}
		if len(view.Recent) > 48 {
			view.Recent = view.Recent[len(view.Recent)-48:]
		}
	}
	return view
}

func (s *Service) List(ctx context.Context) ([]CheckView, error) {
	checks, err := s.Store.Checks(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]CheckView, 0, len(checks))
	for _, check := range checks {
		views = append(views, s.view(ctx, check))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].CreatedAt.Before(views[j].CreatedAt) })
	return views, nil
}

func (s *Service) Save(ctx context.Context, check Check) (Check, error) {
	check, err := check.normalize()
	if err != nil {
		return Check{}, err
	}
	if _, err := s.resolveNodes(ctx, check.Nodes); err != nil {
		return Check{}, err
	}
	now := s.now()
	if check.ID == "" {
		check.ID, check.CreatedAt, check.State = newID(), now, "unknown"
	} else {
		previous, err := s.Store.Check(ctx, check.ID)
		if err != nil {
			return Check{}, err
		}
		// Keep the runtime state; a changed target starts over.
		check.Line = previous.Line
		check.CreatedAt, check.State, check.StateSince, check.LastRunAt, check.FailRuns, check.SlowRuns, check.LastSummary, check.CertNotice, check.SkipRuns, check.AvailNotice = previous.CreatedAt, previous.State, previous.StateSince, previous.LastRunAt, previous.FailRuns, previous.SlowRuns, previous.LastSummary, previous.CertNotice, previous.SkipRuns, previous.AvailNotice
		if previous.HeartbeatToken != "" && check.Spec.Kind == KindHeartbeat {
			check.HeartbeatToken = previous.HeartbeatToken
		}
		if previous.LastBeatAt != nil {
			check.LastBeatAt = previous.LastBeatAt
		}
		if previous.Spec.Kind != check.Spec.Kind || previous.Spec.Target != check.Spec.Target {
			check.State, check.FailRuns, check.SlowRuns, check.CertNotice, check.StateSince, check.SkipRuns, check.AvailNotice = "unknown", 0, 0, "", nil, 0, ""
			// The outages were of the old target: they end with it.
			for _, kind := range []string{"down", "slow", "cert", "availability", "schedule"} {
				s.endOutage(ctx, previous, kind, now)
			}
		}
		if previous.Enabled && !check.Enabled {
			if err := s.pause(ctx, &check, now); err != nil {
				return Check{}, err
			}
		}
	}
	check.UpdatedAt = now
	return check, s.Store.SaveCheck(ctx, check)
}

// pause stops watching: open incidents end now and the state starts over
// when the check is resumed, so a paused check never shows as an ongoing
// outage.
func (s *Service) pause(ctx context.Context, check *Check, now time.Time) error {
	check.State, check.StateSince, check.FailRuns, check.SlowRuns, check.SkipRuns, check.CertNotice, check.AvailNotice = "unknown", nil, 0, 0, 0, "", ""
	return s.Store.ResolveOpen(ctx, check.ID, now)
}

func (s *Service) Delete(ctx context.Context, id string) error {
	check, err := s.Store.Check(ctx, id)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteCheck(ctx, id); err != nil {
		return err
	}
	// Nothing else would ever close its alerts.
	for _, condition := range []string{"down", "slow", "cert", "availability", "schedule"} {
		s.endOutage(ctx, check, condition, s.now())
	}
	return nil
}

// Detail is one check with its series and incidents.
type Detail struct {
	CheckView
	Range     string     `json:"range"`
	Results   []Result   `json:"results,omitempty"` // 24h: raw
	Hourly    []Hourly   `json:"hourly,omitempty"`  // 7d / 30d
	Latest    []Result   `json:"latest"`            // last answer of each node
	Incidents []Incident `json:"incidents"`
	NodeStats []NodeStat `json:"nodeStats"` // last 24 hours, per node and overall
}

func (s *Service) Detail(ctx context.Context, id, span string) (Detail, error) {
	check, err := s.Store.Check(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	detail := Detail{CheckView: s.view(ctx, check), Range: span, Latest: []Result{}}
	now := s.now()
	recent, err := s.Store.Results(ctx, id, now.Add(-24*time.Hour), 20000)
	if err != nil {
		return Detail{}, err
	}
	names := map[string]string{}
	for _, group := range publicGroups {
		names[group.ID] = group.Name
	}
	for _, node := range s.Nodes(ctx) {
		names[node.ID] = node.Name
	}
	latest := map[string]Result{}
	for index := range recent {
		recent[index].NodeName = names[recent[index].Node]
		if recent[index].Node != RunNode {
			latest[recent[index].Node] = recent[index]
		}
	}
	for _, node := range check.Nodes {
		if result, ok := latest[node]; ok {
			detail.Latest = append(detail.Latest, result)
		}
	}
	detail.NodeStats = nodeStats(recent, names)
	switch span {
	case "7d", "30d":
		days := map[string]int{"7d": 7, "30d": 30}[span]
		detail.Hourly, err = s.Store.Hourly(ctx, id, now.Add(-time.Duration(days)*24*time.Hour))
	default:
		detail.Range = "24h"
		// Strip details from the series; the latest answers carry them.
		for _, result := range recent {
			result.Detail = nil
			detail.Results = append(detail.Results, result)
		}
	}
	if err != nil {
		return Detail{}, err
	}
	detail.Incidents, err = s.Store.Incidents(ctx, id, 50)
	return detail, err
}

// RunNow probes a saved check immediately.
func (s *Service) RunNow(ctx context.Context, id string) (Check, error) {
	check, err := s.Store.Check(ctx, id)
	if err != nil {
		return Check{}, err
	}
	if !s.acquire(id) {
		return check, fmt.Errorf("%w: the check is running", ErrInvalid)
	}
	defer s.release(id)
	return s.execute(ctx, check)
}

func (s *Service) acquire(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inflight == nil {
		s.inflight = map[string]bool{}
	}
	if s.inflight[id] {
		return false
	}
	s.inflight[id] = true
	return true
}

func (s *Service) release(id string) {
	s.mu.Lock()
	delete(s.inflight, id)
	s.mu.Unlock()
}

func quorumNeeded(rule string, nodes int) int {
	switch rule {
	case "any":
		return 1
	case "all":
		return nodes
	}
	return nodes/2 + 1
}

func describeFailures(results []Result) string {
	parts := []string{}
	for _, result := range results {
		if !result.OK {
			reason := strings.TrimSpace(result.Error)
			if reason == "" {
				reason = "探测超时或节点未返回详情"
			}
			parts = append(parts, result.NodeName+"："+reason)
		}
	}
	return strings.Join(parts, "；")
}

// scheduledNodes is resolveNodes for a saved check: a node deleted since must not
// stop the others from probing. missing lists the ones that are gone.
func (s *Service) scheduledNodes(ctx context.Context, ids []string) (nodes []Node, missing []string) {
	for _, id := range ids {
		found, err := s.resolveNodes(ctx, []string{id})
		if err != nil {
			missing = append(missing, id)
			continue
		}
		nodes = append(nodes, found...)
	}
	if len(ids) == 0 {
		nodes, _ = s.resolveNodes(ctx, nil)
	}
	return nodes, missing
}

// alertAfterQuiet sends the outage alert that a mute or a maintenance window held
// back, when the quiet time is over and the target is still down: the state
// machine moved to down back then, so nothing else would ever say so.
func (s *Service) alertAfterQuiet(ctx context.Context, check Check) {
	if check.State != "down" || (check.MutedUntil != nil && check.MutedUntil.After(s.now())) || inMaintenance(check.Maintenance, s.now()) {
		return
	}
	records, err := s.Store.Alerts(ctx, check.ID, 20)
	if err != nil {
		return
	}
	for _, record := range records { // newest first
		if record.Kind != "down" {
			continue
		}
		if record.Status == "muted" || record.Status == "maintenance" {
			s.alert(check, "down", record.Level, record.Title, record.Text+"\n（静音或维护期内发生，到现在仍未恢复 / started during a mute or maintenance window and is still down）")
		}
		return
	}
}

// execute runs one scheduled round, records it and moves the state machine.
func (s *Service) execute(ctx context.Context, check Check) (Check, error) {
	// The next round counts from the start of this one, so a slow target does
	// not stretch the interval.
	started := s.now()
	var results []Result
	var missing []string
	var now time.Time
	if check.Spec.Kind == KindHeartbeat {
		now = s.now()
		results = []Result{s.evalHeartbeat(check, now)}
	} else {
		nodes, miss := s.scheduledNodes(ctx, check.Nodes)
		missing = miss
		results = s.runSpec(ctx, check.Spec, nodes, false)
		now = s.now()
	}
	for _, id := range missing {
		results = append(results, Result{Node: id, NodeName: id, At: now, Skipped: true, Error: "节点已被删除，请编辑这个拨测"})
	}
	summary := summarize(results)
	for index := range results {
		results[index].CheckID = check.ID
	}
	check.LastRunAt = &started
	setState := func(state string) {
		check.State = state
		check.StateSince = &now
	}
	// No node could probe at all: that is the scheduler's problem (offline
	// hosts, exhausted public quota), not the target's, so the run is not
	// counted towards availability.
	if summary.Nodes == 0 {
		if err := s.Store.AddResults(ctx, check.ID, results, Result{Node: RunNode, At: now, Skipped: true, Error: describeFailures(results)}); err != nil {
			return check, err
		}
		check.SkipRuns++
		check.LastSummary = "所有节点都无法执行检测：" + clip(describeFailures(results), 300)
		if check.SkipRuns == check.Rules.FailCount && check.Line == "" {
			_ = s.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "schedule", StartedAt: now, Reason: clip(describeFailures(results), 1000)})
			s.alert(check, "schedule", "warning", "拨测调度异常："+check.Name, fmt.Sprintf("连续 %d 次没有任何节点能执行检测，目标 %s 的状态未知。\n%s", check.SkipRuns, check.Spec.Target, describeFailures(results)))
		}
		return s.finish(ctx, check, now)
	}
	if check.SkipRuns > 0 {
		if check.SkipRuns >= check.Rules.FailCount {
			_, _ = s.Store.ResolveIncidents(ctx, check.ID, "schedule", now)
			s.alert(check, "schedule", "info", "拨测调度恢复："+check.Name, "节点已恢复执行检测。")
		}
		check.SkipRuns = 0
	}
	run := Result{Node: RunNode, At: now, Latency: summary.MedianMs}
	runFailed := summary.Failed >= quorumNeeded(check.Rules.Quorum, summary.Nodes)
	run.OK = !runFailed
	if runFailed {
		run.Error = describeFailures(results)
	}
	if err := s.Store.AddResults(ctx, check.ID, results, run); err != nil {
		return check, err
	}
	skipped := ""
	if summary.Skipped > 0 {
		skipped = fmt.Sprintf(" · %d 个节点未执行", summary.Skipped)
	}
	if runFailed {
		check.FailRuns++
		check.SlowRuns = 0
		check.LastSummary = fmt.Sprintf("%d/%d 个节点失败：%s", summary.Failed, summary.Nodes, clip(describeFailures(results), 300)) + skipped
	} else {
		check.FailRuns = 0
		isSlow := check.Rules.LatencyMs > 0 && summary.MedianMs > float64(check.Rules.LatencyMs)
		if !isSlow && check.Rules.TTFBMs > 0 {
			for _, r := range results {
				if r.OK && r.Detail != nil {
					if v, ok := r.Detail["ttfbMs"].(float64); ok && v > float64(check.Rules.TTFBMs) {
						isSlow = true
						break
					}
				}
			}
		}
		if isSlow {
			check.SlowRuns++
		} else {
			check.SlowRuns = 0
		}
		check.LastSummary = fmt.Sprintf("%d/%d 个节点正常 · 中位 %.0f ms", summary.OK, summary.Nodes, summary.MedianMs) + skipped
		if summary.Failed > 0 {
			check.LastSummary += " · 失败：" + clip(describeFailures(results), 200)
		}
	}
	if check.Line != "" {
		if state := map[bool]string{true: "down", false: "up"}[runFailed]; check.State != state {
			setState(state)
		}
		return s.finish(ctx, check, now)
	}
	switch {
	case check.FailRuns >= check.Rules.FailCount && check.State != "down":
		if check.State == "slow" {
			_, _ = s.Store.ResolveIncidents(ctx, check.ID, "slow", now)
		}
		setState("down")
		reason := describeFailures(results)
		inc := Incident{ID: newID(), CheckID: check.ID, Kind: "down", StartedAt: now, Reason: clip(reason, 1000)}
		_ = s.Store.OpenIncident(ctx, inc)
		s.alert(check, "down", "critical", "拨测告警："+check.Name+" "+downWord(check.Spec.Kind), fmt.Sprintf("目标 %s（%s）连续 %d 次检测失败。\n%s", check.Spec.Target, kindName(check.Spec.Kind), check.FailRuns, reason))
		s.fireRemediationWebhook(check, inc)
		if s.OnIncident != nil {
			go s.OnIncident(context.Background(), check, inc, results)
		}
	case !runFailed && check.State == "down":
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "down", now)
		s.clearEscalation(check.ID)
		since := ""
		if check.StateSince != nil {
			since = "，故障持续 " + now.Sub(*check.StateSince).Round(time.Second).String()
		}
		setState("up")
		s.alert(check, "recover", "info", "拨测恢复："+check.Name, fmt.Sprintf("目标 %s 已恢复正常%s。%s", check.Spec.Target, since, check.LastSummary))
	case check.SlowRuns >= check.Rules.FailCount && check.State != "slow" && check.State != "down":
		setState("slow")
		reason := fmt.Sprintf("中位响应 %.0f ms，超过阈值 %d ms", summary.MedianMs, check.Rules.LatencyMs)
		_ = s.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "slow", StartedAt: now, Reason: reason})
		s.alert(check, "slow", "warning", "拨测告警："+check.Name+" 响应变慢", fmt.Sprintf("目标 %s 连续 %d 次%s。", check.Spec.Target, check.SlowRuns, reason))
	case !runFailed && check.SlowRuns == 0 && check.State == "slow":
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "slow", now)
		setState("up")
		s.alert(check, "recover", "info", "拨测恢复："+check.Name+" 响应恢复正常", check.LastSummary)
	case !runFailed && check.State == "unknown":
		// An outage left open (by a restart or an older edit) ends here.
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "down", now)
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "slow", now)
		setState("up")
	}
	s.alertAfterQuiet(ctx, check)
	s.maybeEscalate(check, now)
	s.checkCertificate(ctx, &check, results, now)
	s.checkAvailability(ctx, &check, now)
	return s.finish(ctx, check, now)
}

// finish saves the runtime state onto the stored check, so an edit made
// while probing is not overwritten.
func (s *Service) finish(ctx context.Context, check Check, now time.Time) (Check, error) {
	// A round that used up its time must still save its state, or the next one
	// judges the same change again and alerts twice.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	current, err := s.Store.Check(ctx, check.ID)
	if err != nil {
		return check, nil // deleted meanwhile
	}
	current.State, current.StateSince, current.LastRunAt, current.FailRuns, current.SlowRuns, current.LastSummary, current.CertNotice, current.SkipRuns, current.AvailNotice = check.State, check.StateSince, check.LastRunAt, check.FailRuns, check.SlowRuns, check.LastSummary, check.CertNotice, check.SkipRuns, check.AvailNotice
	current.UpdatedAt = now
	return current, s.Store.SaveCheck(ctx, current)
}

func kindName(kind string) string {
	switch kind {
	case KindHTTP:
		return "网站"
	case KindPollution:
		return "DNS 污染"
	}
	return strings.ToUpper(kind)
}

func downWord(kind string) string {
	switch kind {
	case KindPollution:
		return "检测到 DNS 污染"
	case KindDNS:
		return "解析异常"
	case KindSSL:
		return "证书异常"
	}
	return "无法访问"
}

func (s *Service) checkCertificate(ctx context.Context, check *Check, results []Result, now time.Time) {
	if check.Rules.CertDays <= 0 {
		return
	}
	least := -1
	for _, result := range results {
		if result.CertDays != nil && (least == -1 || *result.CertDays < least) {
			least = *result.CertDays
		}
	}
	if least == -1 {
		return
	}
	switch {
	case least < check.Rules.CertDays && check.CertNotice == "":
		check.CertNotice = fmt.Sprintf("证书还剩 %d 天到期", least)
		_ = s.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "cert", StartedAt: now, Reason: check.CertNotice})
		s.alert(*check, "cert", "warning", "拨测告警："+check.Name+" 证书即将到期", fmt.Sprintf("%s 的证书还剩 %d 天到期（提醒阈值 %d 天），请及时续期。", check.Spec.Host(), least, check.Rules.CertDays))
	case least >= check.Rules.CertDays && check.CertNotice != "":
		check.CertNotice = ""
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "cert", now)
		s.alert(*check, "cert", "info", "拨测恢复："+check.Name+" 证书已续期", fmt.Sprintf("%s 的证书现在还有 %d 天。", check.Spec.Host(), least))
	}
}

// checkAvailability alerts when the 24-hour availability drops below the
// rule, once enough runs exist to mean something.
func (s *Service) checkAvailability(ctx context.Context, check *Check, now time.Time) {
	if check.Rules.Availability <= 0 {
		if check.AvailNotice != "" {
			check.AvailNotice = ""
			_, _ = s.Store.ResolveIncidents(ctx, check.ID, "availability", now)
		}
		return
	}
	availability, _, err := s.Store.Availability(ctx, check.ID, now.Add(-24*time.Hour))
	if err != nil || availability < 0 {
		return
	}
	runs, _ := s.Store.RunCount(ctx, check.ID, now.Add(-24*time.Hour))
	switch {
	case availability < check.Rules.Availability && check.AvailNotice == "" && runs >= 5:
		check.AvailNotice = fmt.Sprintf("24 小时可用率 %.2f%%，低于 %.2f%%", availability, check.Rules.Availability)
		_ = s.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "availability", StartedAt: now, Reason: check.AvailNotice})
		s.alert(*check, "availability", "warning", "拨测告警："+check.Name+" 可用率下降", fmt.Sprintf("目标 %s 的%s。", check.Spec.Target, check.AvailNotice))
	case availability >= check.Rules.Availability && check.AvailNotice != "":
		check.AvailNotice = ""
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "availability", now)
		s.alert(*check, "availability", "info", "拨测恢复："+check.Name+" 可用率恢复", fmt.Sprintf("目标 %s 的 24 小时可用率回到 %.2f%%。", check.Spec.Target, availability))
	}
}

// alert records the alert and sends it unless the check is muted or the
// type is switched off.
func (s *Service) alert(check Check, kind, level, title, text string) {
	if check.Line != "" || !check.Rules.wants(kind) {
		return
	}
	ctx := context.Background()
	gate := "send"
	// Outages and their recoveries go through the flap gate (flap.go); the
	// slow-response recovery and the flap summary itself do not.
	if kind == "down" || kind == "recover" && !strings.Contains(title, "响应恢复") && !strings.HasSuffix(title, flapSummarySuffix) {
		var outages int
		gate, outages = s.flapGate(check.ID, kind, s.now())
		if gate == "start" {
			title = "拨测频繁波动：" + check.Name
			text = fmt.Sprintf("目标 %s 1 小时内已故障 %d 次。之后的故障和恢复不再逐条通知，连续正常 %d 分钟后发一条恢复汇总。\n%s", check.Spec.Target, outages, int(flapSettle/time.Minute), text)
		}
	}
	record := AlertRecord{ID: newID(), CheckID: check.ID, CheckName: check.Name, Kind: kind, Level: level, Title: title, Text: text, At: s.now(), Status: "sending", Deliveries: []Delivery{}}
	switch {
	case gate == "hold":
		record.Status = "flapping"
	case check.MutedUntil != nil && check.MutedUntil.After(s.now()):
		record.Status = "muted"
	case inMaintenance(check.Maintenance, s.now()):
		record.Status = "maintenance"
	case s.Notify == nil:
		record.Status = "no-channel"
	}
	if record.Status != "sending" {
		_ = s.Store.SaveAlert(ctx, record)
		return
	}
	s.alertMu.Lock()
	_ = s.Store.SaveAlert(ctx, record)
	s.alertMu.Unlock()
	condition := kind
	if kind == "recover" {
		condition = "down"
		if strings.Contains(title, "响应恢复") {
			condition = "slow"
		}
	}
	sent := s.Notify(Alert{Key: check.ID + ":" + condition, Level: level, Title: title, Text: text, Resolved: level == "info", Channels: check.Rules.Channels, Done: func(channel, name string, err error) {
		s.alertMu.Lock()
		defer s.alertMu.Unlock()
		current, loadErr := s.Store.Alert(ctx, record.ID)
		if loadErr != nil {
			return
		}
		delivery := Delivery{Channel: channel, Name: name, OK: err == nil, At: s.now()}
		if err != nil {
			delivery.Error = clip(err.Error(), 200)
		}
		current.Deliveries = append(current.Deliveries, delivery)
		current.Status = deliveryStatus(current.Deliveries)
		_ = s.Store.SaveAlert(ctx, current)
	}})
	if sent == 0 {
		s.alertMu.Lock()
		if current, err := s.Store.Alert(ctx, record.ID); err == nil && len(current.Deliveries) == 0 {
			current.Status = "no-channel"
			_ = s.Store.SaveAlert(ctx, current)
		}
		s.alertMu.Unlock()
	}
}

func deliveryStatus(deliveries []Delivery) string {
	ok := 0
	for _, delivery := range deliveries {
		if delivery.OK {
			ok++
		}
	}
	switch {
	case ok == len(deliveries):
		return "sent"
	case ok == 0:
		return "failed"
	}
	return "partial"
}

// Alerts lists recent alerts with their deliveries.
func (s *Service) Alerts(ctx context.Context, checkID string, limit int) ([]AlertRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	return s.Store.Alerts(ctx, checkID, limit)
}

// closeOrphanIncidents ends the outages that outlived their state: a probe
// that is not down has no ongoing outage, and one that is neither down nor
// slow is not slow. Older versions could leave them open when a probe's
// target was edited mid-outage. The alert center is told too; it ignores a
// recovery for an alert that is not firing, so nothing is sent twice.
func (s *Service) closeOrphanIncidents(ctx context.Context) {
	checks, err := s.Store.Checks(ctx)
	if err != nil {
		return
	}
	now := s.now()
	for _, check := range checks {
		if check.State != "down" {
			s.endOutage(ctx, check, "down", now)
			if check.State != "slow" {
				s.endOutage(ctx, check, "slow", now)
			}
		}
	}
}

// endOutage ends a probe's open incidents of one kind and clears the alert
// they raised in the alert center, without a probe alert of its own.
func (s *Service) endOutage(ctx context.Context, check Check, condition string, now time.Time) {
	_, _ = s.Store.ResolveIncidents(ctx, check.ID, condition, now)
	if s.Notify != nil {
		s.Notify(Alert{Key: check.ID + ":" + condition, Level: "info", Title: "拨测恢复：" + check.Name, Text: fmt.Sprintf("目标 %s 的这次告警已结束。", check.Spec.Target), Resolved: true, Channels: check.Rules.Channels})
	}
}

// Start runs due checks every 10 seconds, at most 8 at a time, and prunes
// old data hourly.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	slots := make(chan struct{}, 8)
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		lastPrune := time.Time{}
		cleaned := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			// On the first round, when the alert hub is connected.
			if !cleaned {
				cleaned = true
				s.closeOrphanIncidents(ctx)
			}
			now := s.now()
			if now.Sub(lastPrune) > time.Hour {
				lastPrune = now
				if err := s.Store.Prune(ctx, now); err != nil {
					log.Printf("probe: prune: %v", err)
				}
			}
			checks, err := s.Store.Checks(ctx)
			if err != nil {
				continue
			}
			s.settleFlaps(checks, now)
			for _, check := range checks {
				if check.Enabled && check.EndAt != nil && now.After(*check.EndAt) {
					check.Enabled = false
					if err := s.pause(ctx, &check, now); err != nil {
						log.Printf("probe: %s: %v", check.ID, err)
					}
					check.LastSummary = "已到结束时间，自动停用"
					check.UpdatedAt = now
					_ = s.Store.SaveCheck(ctx, check)
					continue
				}
				due := check.LastRunAt == nil || now.Sub(*check.LastRunAt) >= time.Duration(check.Interval)*time.Second-5*time.Second
				// Inside a maintenance window nothing is probed: no data, no
				// alerts, and availability is not affected.
				if !check.Enabled || !due || inMaintenance(check.Maintenance, now) || !s.acquire(check.ID) {
					continue
				}
				select {
				case slots <- struct{}{}:
				default:
					s.release(check.ID)
					continue
				}
				go func(check Check) {
					defer func() { <-slots; s.release(check.ID) }()
					runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
					defer cancel()
					if _, err := s.execute(runCtx, check); err != nil {
						log.Printf("probe: %s: %v", check.ID, err)
					}
				}(check)
			}
		}
	}()
}
