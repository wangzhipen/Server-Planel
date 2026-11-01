package probe

import (
	"context"
	"time"
)

// A line is a ping or TCP check as one node sees it: how that node reaches the
// target, for example a carrier's address. The overview's status cards show
// each host's lines with their recent history.

const lineSamples = 20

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
			lines[node] = append(lines[node], HostLine{CheckID: check.ID, Name: check.Name, Kind: check.Spec.Kind, Samples: samples})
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
