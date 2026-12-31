package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var ErrAgentNoData = errors.New("agent has not reported monitoring data")

type AgentCollector struct {
	Hosts  *hosts.AccessResolver
	Agents *agent.Repository
	// Live, when set, runs a fixed command on the host through the Agent
	// shell. Requests marked WithLive use it to sample a Linux Agent on
	// demand instead of returning the last heartbeat sample (every 20s).
	Live  func(ctx context.Context, user hosts.User, hostID, command string) (string, error)
	rates rateTracker
}

type liveKey struct{}

// WithLive marks a Current request as a real-time view: collectors that can
// sample on demand do so instead of returning a cached report.
func WithLive(ctx context.Context) context.Context { return context.WithValue(ctx, liveKey{}, true) }

func isLive(ctx context.Context) bool { live, _ := ctx.Value(liveKey{}).(bool); return live }

// AgentReport decodes a heartbeat already read for an authorized host. This
// never runs a remote command or records a new monitoring observation.
func AgentReport(record agent.Record) (Sample, error) {
	var sample Sample
	if len(record.LatestSample) == 0 || json.Unmarshal(record.LatestSample, &sample) != nil {
		return Sample{}, ErrAgentNoData
	}
	sample.Source = "agent"
	sample.AgentVersion = record.Version
	sample.ConnectionStatus = record.Status
	sample.ServiceStatus = record.Status
	return sample, nil
}

// StaleAgentReport guards incidental use as current evidence. A heartbeat
// can remain online while its metrics stop updating or its clock is wrong.
func (s Sample) StaleAgentReport(now time.Time) bool {
	age := now.Sub(s.CapturedAt)
	return s.Source == "agent" && (s.ConnectionStatus != "online" || age < 0 || age > agent.OfflineAfter)
}

func (c *AgentCollector) Collect(ctx context.Context, user hosts.User, hostID string) (Sample, error) {
	if c == nil || c.Hosts == nil || c.Agents == nil {
		return Sample{}, errors.New("agent monitoring collector is not configured")
	}
	host, err := c.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Sample{}, err
	}
	if host.ConnectionMode != "agent" {
		return Sample{}, agent.ErrHostUnavailable
	}
	record, err := c.Agents.ByHost(ctx, host.ID)
	if err != nil {
		return Sample{}, ErrAgentNoData
	}
	sample, err := AgentReport(record)
	if err != nil {
		return Sample{}, err
	}
	if c.Live != nil && isLive(ctx) && record.Status == "online" && unixLike(sample.OS) {
		if live, liveErr := c.collectLive(ctx, user, host.ID); liveErr == nil {
			// Keep identity fields the shell script does not report.
			live.OS, live.OSVersion, live.Architecture = sample.OS, sample.OSVersion, firstNonEmpty(live.Architecture, sample.Architecture)
			live.Source, live.AgentVersion = sample.Source, sample.AgentVersion
			live.ConnectionStatus, live.ServiceStatus = sample.ConnectionStatus, sample.ServiceStatus
			sample = live
		}
	}
	if sample.ProcessStatus == "" {
		if sample.ProcessCount > 0 {
			sample.ProcessStatus = "healthy"
		} else {
			sample.ProcessStatus = "critical"
		}
	}
	return sample, nil
}

type RoutingCollector struct {
	Hosts  *hosts.AccessResolver
	Direct Collector
	Agent  Collector
}

func (c *RoutingCollector) Collect(ctx context.Context, user hosts.User, hostID string) (Sample, error) {
	if c == nil || c.Hosts == nil {
		return Sample{}, errors.New("monitoring collector is not configured")
	}
	host, err := c.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Sample{}, err
	}
	if host.ConnectionMode == "agent" {
		if c.Agent == nil {
			return Sample{}, ErrAgentNoData
		}
		return c.Agent.Collect(ctx, user, hostID)
	}
	if c.Direct == nil {
		return Sample{}, errors.New("direct monitoring collector is not configured")
	}
	sample, err := c.Direct.Collect(ctx, user, hostID)
	if err == nil {
		sample.Source = "direct_ssh"
		if sample.ServiceStatus == "" {
			sample.ServiceStatus = "connected"
		}
		if sample.ProcessStatus == "" {
			if sample.ProcessCount > 0 {
				sample.ProcessStatus = "healthy"
			} else {
				sample.ProcessStatus = "critical"
			}
		}
	}
	return sample, err
}

func (c *AgentCollector) collectLive(ctx context.Context, user hosts.User, hostID string) (Sample, error) {
	liveCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	output, err := c.Live(liveCtx, user, hostID, collectorCommand)
	if err != nil {
		return Sample{}, err
	}
	sample, err := Normalize(strings.ReplaceAll(output, "\r", ""), time.Now())
	if err != nil {
		return Sample{}, err
	}
	c.rates.apply(hostID, &sample)
	return sample, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// unixLike reports whether the Agent's OS (a distribution name such as
// "CentOS Linux" or "Ubuntu") can run the POSIX collector script.
func unixLike(os string) bool {
	os = strings.ToLower(os)
	return os != "" && !strings.Contains(os, "windows") && !strings.Contains(os, "darwin") && !strings.Contains(os, "mac")
}
