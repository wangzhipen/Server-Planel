package probe

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

// A line is a ping or TCP check as one node sees it: how that node reaches the
// target, for example a carrier's address. The overview's status cards show
// each host's lines with their recent history.

const (
	lineSamples = 20
	// A line runs every 5 minutes: three lines per host at the once-a-minute
	// floor would keep 30 000 rows per host in the 7 days of raw results.
	lineInterval = 300
	linePackets  = 10
)

const (
	CarrierUnicom  = "unicom"
	CarrierTelecom = "telecom"
	CarrierMobile  = "mobile"
)

// carrierTargets are carrier-hosted addresses in several provinces, kept
// current by zstatic.net's monitoring list. No single address answers ping from
// everywhere (some drop ICMP from abroad, some for everyone), so each host
// tries them all and keeps the best: a fixed address would report blocked ICMP
// as 100% packet loss.
var carrierTargets = []struct {
	Carrier string
	Name    string
	Targets []string
}{
	{CarrierUnicom, "联通", []string{"zj-cu-v4.ip.zstaticcdn.com", "sc-cu-v4.ip.zstaticcdn.com", "hb-cu-v4.ip.zstaticcdn.com", "ha-cu-v4.ip.zstaticcdn.com"}},
	{CarrierTelecom, "电信", []string{"zj-ct-v4.ip.zstaticcdn.com", "js-ct-v4.ip.zstaticcdn.com", "hb-ct-v4.ip.zstaticcdn.com", "fj-ct-v4.ip.zstaticcdn.com"}},
	{CarrierMobile, "移动", []string{"sh-cm-v4.ip.zstaticcdn.com", "zj-cm-v4.ip.zstaticcdn.com", "hb-cm-v4.ip.zstaticcdn.com", "ha-cm-v4.ip.zstaticcdn.com"}},
}

// LineSample is one run of a line. Loss is only known for ping.
type LineSample struct {
	At          time.Time `json:"at"`
	OK          bool      `json:"ok"`
	Skipped     bool      `json:"skipped,omitempty"`
	LatencyMs   float64   `json:"latencyMs"`
	LossPercent *float64  `json:"lossPercent,omitempty"`
}

type HostLine struct {
	CheckID string       `json:"checkId"`
	Name    string       `json:"name"`
	Kind    string       `json:"kind"`
	Target  string       `json:"target"`
	Carrier string       `json:"carrier,omitempty"`
	Samples []LineSample `json:"samples"` // oldest first
}

// HostLines returns the lines of every node that runs one, keyed by node: a
// host's ID, or "panel" for the panel server. Public nodes are not included,
// they are not one of the user's machines.
func (s *Service) HostLines(ctx context.Context) (map[string][]HostLine, error) {
	checks, err := s.Store.Checks(ctx)
	if err != nil {
		return nil, err
	}
	since := s.now().Add(-24 * time.Hour)
	lines := map[string][]HostLine{}
	for _, check := range checks {
		if !check.Enabled || (check.Spec.Kind != KindPing && check.Spec.Kind != KindTCP) {
			continue
		}
		nodes := []string{}
		for _, node := range check.Nodes {
			if !isPublic(node) {
				nodes = append(nodes, node)
			}
		}
		if len(nodes) == 0 {
			continue
		}
		// Each run stores one row per node plus the verdict of the run.
		results, err := s.Store.Results(ctx, check.ID, since, (len(check.Nodes)+1)*lineSamples)
		if err != nil {
			return nil, err
		}
		for _, node := range nodes {
			samples := []LineSample{}
			for _, result := range results {
				if result.Node == node {
					samples = append(samples, lineSample(result))
				}
			}
			if len(samples) > lineSamples {
				samples = samples[len(samples)-lineSamples:]
			}
			lines[node] = append(lines[node], HostLine{CheckID: check.ID, Name: check.Name, Kind: check.Spec.Kind, Target: check.Spec.Target, Carrier: check.Line, Samples: samples})
		}
	}
	return lines, nil
}

func lineSample(result Result) LineSample {
	sample := LineSample{At: result.At, OK: result.OK, Skipped: result.Skipped, LatencyMs: result.Latency}
	if loss, ok := result.Detail["lossPercent"].(float64); ok {
		sample.LossPercent = &loss
	}
	return sample
}

// LineChoice is what setting up one carrier's line found.
type LineChoice struct {
	Carrier     string  `json:"carrier"`
	CheckID     string  `json:"checkId"`
	Target      string  `json:"target"`
	Reachable   bool    `json:"reachable"`
	LatencyMs   float64 `json:"latencyMs"`
	LossPercent float64 `json:"lossPercent"`
}

// lossOf reads a ping result's loss; a run without it lost everything.
func lossOf(result Result) float64 {
	if loss, ok := result.Detail["lossPercent"].(int); ok {
		return float64(loss)
	}
	if loss, ok := result.Detail["lossPercent"].(float64); ok {
		return loss
	}
	return 100
}

// SetupCarrierLines measures every candidate from the node and keeps, per
// carrier, the one with the least loss and then the lowest latency. Running it
// again picks anew on the same line.
func (s *Service) SetupCarrierLines(ctx context.Context, nodeID string) ([]LineChoice, error) {
	nodes, err := s.resolveNodes(ctx, []string{nodeID})
	if err != nil {
		return nil, err
	}
	if len(nodes) != 1 || nodes[0].Kind == "public" {
		return nil, fmt.Errorf("%w: carrier lines run from your own hosts", ErrInvalid)
	}
	node := nodes[0]
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	type measured struct {
		result Result
		done   bool
	}
	found := make([][]measured, len(carrierTargets))
	slots := make(chan struct{}, 4)
	var wait sync.WaitGroup
	for carrier := range carrierTargets {
		found[carrier] = make([]measured, len(carrierTargets[carrier].Targets))
		for index, target := range carrierTargets[carrier].Targets {
			wait.Add(1)
			go func(carrier, index int, target string) {
				defer wait.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				spec, err := Spec{Kind: KindPing, Target: target, Count: 4, Timeout: 8}.Normalize()
				if err != nil {
					return
				}
				results := s.runSpec(ctx, spec, []Node{node}, false)
				if len(results) == 1 {
					found[carrier][index] = measured{result: results[0], done: true}
				}
			}(carrier, index, target)
		}
	}
	wait.Wait()
	existing, err := s.Store.Checks(ctx)
	if err != nil {
		return nil, err
	}
	choices := make([]LineChoice, 0, len(carrierTargets))
	measuredAny := false
	for carrier, group := range carrierTargets {
		choice := LineChoice{Carrier: group.Carrier, Target: group.Targets[0], LossPercent: 100}
		for index, item := range found[carrier] {
			if !item.done || item.result.Skipped {
				continue
			}
			measuredAny = true
			loss := lossOf(item.result)
			if loss >= 100 {
				continue
			}
			if !choice.Reachable || loss < choice.LossPercent || (loss == choice.LossPercent && item.result.Latency < choice.LatencyMs) {
				choice.Reachable, choice.Target, choice.LossPercent, choice.LatencyMs = true, group.Targets[index], loss, item.result.Latency
			}
		}
		choices = append(choices, choice)
	}
	if !measuredAny {
		return nil, fmt.Errorf("%w: %s cannot run probes right now", ErrInvalid, node.Name)
	}
	for index, choice := range choices {
		group := carrierTargets[index]
		check := Check{Name: clip("三网 · "+group.Name+" · "+node.Name, 80), Spec: Spec{Kind: KindPing, Target: choice.Target, Count: linePackets, Timeout: 10}, Nodes: []string{node.ID}, Interval: lineInterval, Enabled: true, Line: group.Carrier}
		for _, current := range existing {
			if current.Line == group.Carrier && len(current.Nodes) == 1 && current.Nodes[0] == node.ID {
				check.ID = current.ID
				break
			}
		}
		saved, err := s.Save(ctx, check)
		if err != nil {
			return nil, err
		}
		choices[index].CheckID = saved.ID
	}
	return choices, nil
}

// hostPublicIP is the address a host is known by on the internet. The panel's
// own server answers false for its loopback address: ask panelPlace instead.
func (s *Service) hostPublicIP(ctx context.Context, hostID string) (string, bool) {
	address := ""
	if s.NodeAddress != nil {
		address = s.NodeAddress(ctx, hostID)
	}
	ip := publicIP(ctx, address)
	if ip == "" {
		ip = publicIP(ctx, observedAddress(hostID))
	}
	if ip == "" && address != "" {
		if parsed := net.ParseIP(address); parsed != nil && parsed.IsLoopback() {
			return "", true
		}
	}
	return ip, false
}

const (
	placeFresh = 24 * time.Hour
	placeRetry = 10 * time.Minute
)

type placeEntry struct {
	info IPInfo
	at   time.Time
}

// HostPlaces says where hosts are, from what is already known; the hosts not
// known yet are looked up in the background and show on a later read. Private
// addresses have no place. The address goes to ip-api.com, as for the map.
func (s *Service) HostPlaces(hostIDs []string) map[string]IPInfo {
	now := s.now()
	places := map[string]IPInfo{}
	missing := []string{}
	s.placeMu.Lock()
	if s.places == nil {
		s.places = map[string]placeEntry{}
	}
	for _, hostID := range hostIDs {
		entry, known := s.places[hostID]
		if known && entry.info.CountryCode != "" {
			places[hostID] = entry.info
		}
		age := now.Sub(entry.at)
		if !known || age >= placeFresh || (entry.info.CountryCode == "" && age >= placeRetry) {
			missing = append(missing, hostID)
		}
	}
	lookup := len(missing) > 0 && !s.placesBusy
	if lookup {
		s.placesBusy = true
	}
	s.placeMu.Unlock()
	if lookup {
		go s.lookupPlaces(missing)
	}
	return places
}

func (s *Service) lookupPlaces(hostIDs []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	addresses := map[string]string{}
	panel := map[string]bool{}
	unique := []string{}
	for _, hostID := range hostIDs {
		ip, isPanel := s.hostPublicIP(ctx, hostID)
		if isPanel {
			panel[hostID] = true
		} else if ip != "" {
			addresses[hostID] = ip
			unique = append(unique, ip)
		}
	}
	infos := LookupIPs(ctx, unique)
	panelInfo := IPInfo{}
	if len(panel) > 0 {
		panelInfo, _ = s.panelPlace(ctx)
	}
	now := s.now()
	s.placeMu.Lock()
	defer s.placeMu.Unlock()
	for _, hostID := range hostIDs {
		info := infos[addresses[hostID]]
		if panel[hostID] {
			info = panelInfo
		}
		// A failed lookup keeps what was known, and tries again sooner.
		if previous := s.places[hostID]; info.CountryCode == "" && previous.info.CountryCode != "" {
			info = previous.info
		}
		s.places[hostID] = placeEntry{info: info, at: now}
	}
	s.placesBusy = false
}
