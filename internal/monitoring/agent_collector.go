package monitoring

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var ErrAgentNoData = errors.New("agent has not reported monitoring data")

type AgentCollector struct {
	Hosts  *hosts.AccessResolver
	Agents *agent.Repository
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
	if err != nil || len(record.LatestSample) == 0 {
		return Sample{}, ErrAgentNoData
	}
	var sample Sample
	if err := json.Unmarshal(record.LatestSample, &sample); err != nil {
		return Sample{}, ErrAgentNoData
	}
	sample.Source = "agent"
	sample.ConnectionStatus = record.Status
	sample.ServiceStatus = record.Status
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
