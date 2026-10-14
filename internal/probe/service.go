package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

// Runner runs a shell script on a managed host (Agent or SSH).
type Runner func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error)

type Service struct {
	Store  *Store
	Runner Runner
	// Hosts lists the managed hosts usable as probe nodes.
	Hosts  func(context.Context) []Node
	Notify func(level, title, text string)
	Now    func() time.Time

	mu       sync.Mutex
	inflight map[string]bool
	started  bool
}

func NewService(store *Store) *Service {
	return &Service{Store: store, Now: time.Now, inflight: map[string]bool{}}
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

// Nodes lists the panel and every enabled managed host.
func (s *Service) Nodes(ctx context.Context) []Node {
	nodes := []Node{{ID: PanelNode, Name: "面板服务器", Kind: "panel", Online: true}}
	if s.Hosts != nil {
		hosts := s.Hosts(ctx)
		sort.Slice(hosts, func(i, j int) bool { return hosts[i].Name < hosts[j].Name })
		nodes = append(nodes, hosts...)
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
			return nil, fmt.Errorf("%w: unknown node %s", ErrInvalid, id)
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// runSpec probes from every node at once.
func (s *Service) runSpec(ctx context.Context, spec Spec, nodes []Node) []Result {
	results := make([]Result, len(nodes))
	var wait sync.WaitGroup
	for index, node := range nodes {
		wait.Add(1)
		go func(index int, node Node) {
			defer wait.Done()
			if node.ID == PanelNode {
				results[index] = s.runPanel(ctx, spec)
			} else {
				results[index] = s.runHost(ctx, node, spec)
			}
			results[index].NodeName = node.Name
		}(index, node)
	}
	wait.Wait()
	return results
}

func summarize(results []Result) Summary {
	summary := Summary{Nodes: len(results)}
	latencies := []float64{}
	for _, result := range results {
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
	}
	return summary
}

// Test runs a one-off probe (the "立即检测" tools); nothing is stored.
func (s *Service) Test(ctx context.Context, spec Spec, nodeIDs []string) ([]Result, Summary, error) {
	spec, err := spec.Normalize()
	if err != nil {
		return nil, Summary{}, err
	}
	nodes, err := s.resolveNodes(ctx, nodeIDs)
	if err != nil {
		return nil, Summary{}, err
	}
	if len(nodes) > 20 {
		return nil, Summary{}, fmt.Errorf("%w: at most 20 nodes", ErrInvalid)
	}
	results := s.runSpec(ctx, spec, nodes)
	return results, summarize(results), nil
}

// CheckView is a check with its statistics for the list.
type CheckView struct {
	Check
	Availability24h float64   `json:"availability24h"`
	Availability7d  float64   `json:"availability7d"`
	Availability30d float64   `json:"availability30d"`
	AvgMs24h        float64   `json:"avgMs24h"`
	Recent          []float64 `json:"recent"` // run latency, -1 = failed; oldest first
}

func (s *Service) view(ctx context.Context, check Check) CheckView {
	now := s.now()
	view := CheckView{Check: check, Availability24h: -1, Availability7d: -1, Availability30d: -1}
	view.Availability24h, view.AvgMs24h, _ = s.Store.Availability(ctx, check.ID, now.Add(-24*time.Hour))
	view.Availability7d, _, _ = s.Store.Availability(ctx, check.ID, now.Add(-7*24*time.Hour))
	view.Availability30d, _, _ = s.Store.Availability(ctx, check.ID, now.Add(-30*24*time.Hour))
	if runs, err := s.Store.Results(ctx, check.ID, now.Add(-24*time.Hour), 2000); err == nil {
		for _, result := range runs {
			if result.Node != RunNode {
				continue
			}
			if result.OK {
				view.Recent = append(view.Recent, result.Latency)
			} else {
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
		check.CreatedAt, check.State, check.StateSince, check.LastRunAt, check.FailRuns, check.SlowRuns, check.LastSummary, check.CertNotice = previous.CreatedAt, previous.State, previous.StateSince, previous.LastRunAt, previous.FailRuns, previous.SlowRuns, previous.LastSummary, previous.CertNotice
		if previous.Spec.Kind != check.Spec.Kind || previous.Spec.Target != check.Spec.Target {
			check.State, check.FailRuns, check.SlowRuns, check.CertNotice, check.StateSince = "unknown", 0, 0, "", nil
		}
	}
	check.UpdatedAt = now
	return check, s.Store.SaveCheck(ctx, check)
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.Store.Check(ctx, id); err != nil {
		return err
	}
	return s.Store.DeleteCheck(ctx, id)
}

// Detail is one check with its series and incidents.
type Detail struct {
	CheckView
	Range     string     `json:"range"`
	Results   []Result   `json:"results,omitempty"` // 24h: raw
	Hourly    []Hourly   `json:"hourly,omitempty"`  // 7d / 30d
	Latest    []Result   `json:"latest"`            // last answer of each node
	Incidents []Incident `json:"incidents"`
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
			parts = append(parts, result.NodeName+"："+result.Error)
		}
	}
	return strings.Join(parts, "；")
}

// execute runs one scheduled round, records it and moves the state machine.
func (s *Service) execute(ctx context.Context, check Check) (Check, error) {
	nodes, err := s.resolveNodes(ctx, check.Nodes)
	if err != nil {
		return check, err
	}
	results := s.runSpec(ctx, check.Spec, nodes)
	now := s.now()
	summary := summarize(results)
	run := Result{Node: RunNode, At: now, Latency: summary.MedianMs}
	runFailed := summary.Failed >= quorumNeeded(check.Rules.Quorum, len(results))
	run.OK = !runFailed
	if runFailed {
		run.Error = describeFailures(results)
	}
	for index := range results {
		results[index].CheckID = check.ID
	}
	if err := s.Store.AddResults(ctx, check.ID, results, run); err != nil {
		return check, err
	}
	check.LastRunAt = &now
	if runFailed {
		check.FailRuns++
		check.SlowRuns = 0
		check.LastSummary = fmt.Sprintf("%d/%d 个节点失败：%s", summary.Failed, summary.Nodes, clip(describeFailures(results), 300))
	} else {
		check.FailRuns = 0
		if check.Rules.LatencyMs > 0 && summary.MedianMs > float64(check.Rules.LatencyMs) {
			check.SlowRuns++
		} else {
			check.SlowRuns = 0
		}
		check.LastSummary = fmt.Sprintf("%d/%d 个节点正常 · 中位 %.0f ms", summary.OK, summary.Nodes, summary.MedianMs)
		if summary.Failed > 0 {
			check.LastSummary += " · 失败：" + clip(describeFailures(results), 200)
		}
	}
	setState := func(state string) {
		check.State = state
		check.StateSince = &now
	}
	switch {
	case check.FailRuns >= check.Rules.FailCount && check.State != "down":
		if check.State == "slow" {
			_, _ = s.Store.ResolveIncidents(ctx, check.ID, "slow", now)
		}
		setState("down")
		reason := describeFailures(results)
		_ = s.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "down", StartedAt: now, Reason: clip(reason, 1000)})
		s.alert(check, "critical", "拨测告警："+check.Name+" 无法访问", fmt.Sprintf("目标 %s（%s）连续 %d 次检测失败。\n%s", check.Spec.Target, strings.ToUpper(check.Spec.Kind), check.FailRuns, reason))
	case !runFailed && check.State == "down":
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "down", now)
		since := ""
		if check.StateSince != nil {
			since = "，故障持续 " + now.Sub(*check.StateSince).Round(time.Second).String()
		}
		setState("up")
		s.alert(check, "info", "拨测恢复："+check.Name, fmt.Sprintf("目标 %s 已恢复访问%s。%s", check.Spec.Target, since, check.LastSummary))
	case check.SlowRuns >= check.Rules.FailCount && check.State != "slow" && check.State != "down":
		setState("slow")
		reason := fmt.Sprintf("中位响应 %.0f ms，超过阈值 %d ms", summary.MedianMs, check.Rules.LatencyMs)
		_ = s.Store.OpenIncident(ctx, Incident{ID: newID(), CheckID: check.ID, Kind: "slow", StartedAt: now, Reason: reason})
		s.alert(check, "warning", "拨测告警："+check.Name+" 响应变慢", fmt.Sprintf("目标 %s 连续 %d 次%s。", check.Spec.Target, check.SlowRuns, reason))
	case !runFailed && check.SlowRuns == 0 && check.State == "slow":
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "slow", now)
		setState("up")
		s.alert(check, "info", "拨测恢复："+check.Name+" 响应恢复正常", check.LastSummary)
	case !runFailed && check.State == "unknown":
		setState("up")
	}
	s.checkCertificate(ctx, &check, results, now)
	check.UpdatedAt = now
	// Re-read so an edit made while probing is not overwritten, then carry
	// the runtime state over.
	if current, err := s.Store.Check(ctx, check.ID); err == nil {
		current.State, current.StateSince, current.LastRunAt, current.FailRuns, current.SlowRuns, current.LastSummary, current.CertNotice = check.State, check.StateSince, check.LastRunAt, check.FailRuns, check.SlowRuns, check.LastSummary, check.CertNotice
		check = current
	} else {
		return check, nil // deleted meanwhile
	}
	return check, s.Store.SaveCheck(ctx, check)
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
		s.alert(*check, "warning", "拨测告警："+check.Name+" 证书即将到期", fmt.Sprintf("%s 的证书还剩 %d 天到期（提醒阈值 %d 天），请及时续期。", check.Spec.Host(), least, check.Rules.CertDays))
	case least >= check.Rules.CertDays && check.CertNotice != "":
		check.CertNotice = ""
		_, _ = s.Store.ResolveIncidents(ctx, check.ID, "cert", now)
		s.alert(*check, "info", "拨测恢复："+check.Name+" 证书已续期", fmt.Sprintf("%s 的证书现在还有 %d 天。", check.Spec.Host(), least))
	}
}

func (s *Service) alert(check Check, level, title, text string) {
	if s.Notify == nil || check.MutedUntil != nil && check.MutedUntil.After(s.now()) {
		return
	}
	s.Notify(level, title, text)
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
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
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
			for _, check := range checks {
				due := check.LastRunAt == nil || now.Sub(*check.LastRunAt) >= time.Duration(check.Interval)*time.Second-5*time.Second
				if !check.Enabled || !due || !s.acquire(check.ID) {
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
