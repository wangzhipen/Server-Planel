package monitoring

import (
	"context"
	"errors"
	"strings"
	"time"
)

type PrometheusMode string

const (
	PrometheusManaged  PrometheusMode = "MANAGED"
	PrometheusExternal PrometheusMode = "EXTERNAL"
)

type PrometheusState string

const (
	PrometheusNotConfigured PrometheusState = "NOT_CONFIGURED"
	PrometheusStarting      PrometheusState = "STARTING"
	PrometheusRunning       PrometheusState = "RUNNING"
	PrometheusDegraded      PrometheusState = "DEGRADED"
	PrometheusError         PrometheusState = "ERROR"
)

type PrometheusStatus struct {
	Mode           PrometheusMode  `json:"mode"`
	URL            string          `json:"url,omitempty"`
	State          PrometheusState `json:"state"`
	Version        string          `json:"version,omitempty"`
	Health         bool            `json:"health"`
	Ready          bool            `json:"ready"`
	TargetCount    int             `json:"targetCount"`
	HealthyTargets int             `json:"healthyTargets"`
	Reason         string          `json:"reason,omitempty"`
	CheckedAt      time.Time       `json:"checkedAt"`
}

// PrometheusCommandRunner is intentionally injected. Production wiring may
// bind it to systemd, while unit tests use a deterministic fake and never
// execute shell input from a browser.
type PrometheusCommandRunner interface {
	Run(context.Context, string, ...string) (string, error)
}

type PrometheusManager struct {
	Mode     PrometheusMode
	URL      string
	Client   *PrometheusClient
	Runner   PrometheusCommandRunner
	UnitName string
	Now      func() time.Time
}

func NewPrometheusManager(mode PrometheusMode, rawURL string, client *PrometheusClient) (*PrometheusManager, error) {
	mode = PrometheusMode(strings.ToUpper(strings.TrimSpace(string(mode))))
	if mode == "" {
		mode = PrometheusManaged
	}
	if mode != PrometheusManaged && mode != PrometheusExternal {
		return nil, errors.New("unsupported Prometheus mode")
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		rawURL = "http://127.0.0.1:9090"
	}
	if mode == PrometheusExternal {
		if err := ValidateExternalPrometheusEndpoint(rawURL); err != nil {
			return nil, err
		}
	}
	return &PrometheusManager{Mode: mode, URL: rawURL, Client: client, UnitName: "prometheus", Now: time.Now}, nil
}

func (m *PrometheusManager) Status(ctx context.Context) PrometheusStatus {
	now := time.Now().UTC()
	if m != nil && m.Now != nil {
		now = m.Now().UTC()
	}
	result := PrometheusStatus{Mode: PrometheusManaged, State: PrometheusNotConfigured, CheckedAt: now}
	if m == nil {
		return result
	}
	result.Mode, result.URL = m.Mode, m.URL
	if m.Client == nil {
		result.State, result.Reason = PrometheusDegraded, "Prometheus client is not configured"
		return result
	}
	if err := m.Client.Health(ctx); err != nil {
		result.State, result.Reason = PrometheusDegraded, "Prometheus health check failed"
		return result
	}
	result.Health = true
	if err := m.Client.Ready(ctx); err != nil {
		result.State, result.Reason = PrometheusStarting, "Prometheus is not ready"
		return result
	}
	result.Ready, result.State = true, PrometheusRunning
	// Target discovery is observability metadata, not a prerequisite for the
	// process itself to be healthy. A zero-target disposable instance remains
	// RUNNING, while callers can still show the concrete target counts.
	targetCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if targets, err := m.Client.Targets(targetCtx); err == nil {
		result.TargetCount = len(targets)
		for _, target := range targets {
			if strings.EqualFold(strings.TrimSpace(target.Health), "up") {
				result.HealthyTargets++
			}
		}
	}
	return result
}

func (m *PrometheusManager) Health(ctx context.Context) error {
	if m == nil || m.Client == nil {
		return ErrPrometheusUnavailable
	}
	return m.Client.Health(ctx)
}

func (m *PrometheusManager) Ready(ctx context.Context) error {
	if m == nil || m.Client == nil {
		return ErrPrometheusUnavailable
	}
	return m.Client.Ready(ctx)
}

func (m *PrometheusManager) command(ctx context.Context, action string) error {
	if m == nil || m.Runner == nil {
		return errors.New("managed Prometheus lifecycle is unavailable")
	}
	unit := strings.TrimSpace(m.UnitName)
	if unit == "" {
		unit = "prometheus"
	}
	_, err := m.Runner.Run(ctx, "systemctl", action, unit)
	return err
}

func (m *PrometheusManager) Install(ctx context.Context) error {
	if m == nil || m.Runner == nil {
		return errors.New("managed Prometheus lifecycle is unavailable")
	}
	unit := strings.TrimSpace(m.UnitName)
	if unit == "" {
		unit = "prometheus"
	}
	// Install is only valid for a server-owned systemd unit. Enabling without
	// starting it used to report success while the panel still had no metrics.
	_, err := m.Runner.Run(ctx, "systemctl", "enable", "--now", unit)
	return err
}
func (m *PrometheusManager) Start(ctx context.Context) error   { return m.command(ctx, "start") }
func (m *PrometheusManager) Stop(ctx context.Context) error    { return m.command(ctx, "stop") }
func (m *PrometheusManager) Restart(ctx context.Context) error { return m.command(ctx, "restart") }

func (m *PrometheusManager) Version(ctx context.Context) (string, error) {
	if m == nil || m.Runner == nil {
		return "", errors.New("managed Prometheus lifecycle is unavailable")
	}
	unit := strings.TrimSpace(m.UnitName)
	if unit == "" {
		unit = "prometheus"
	}
	output, err := m.Runner.Run(ctx, unit, "--version")
	if err != nil {
		return "", err
	}
	if len(output) > 256 {
		output = output[:256]
	}
	return strings.TrimSpace(output), nil
}
