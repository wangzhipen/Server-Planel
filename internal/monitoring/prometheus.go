package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// MetricName is deliberately closed. The browser can select a supported
// metric but can never submit PromQL to the server.
type MetricName string

const (
	MetricCPU             MetricName = "cpu"
	MetricMemory          MetricName = "memory"
	MetricDisk            MetricName = "disk"
	MetricNetworkReceive  MetricName = "network_receive"
	MetricNetworkTransmit MetricName = "network_transmit"
	MetricLoad            MetricName = "load"
	MetricHostUp          MetricName = "host_up"
	MetricHostSampleTime  MetricName = "host_sample_timestamp"
	MetricDocker          MetricName = "docker"
	MetricFailedServices  MetricName = "failed_services"
	MetricDiskHealth      MetricName = "disk_health_problems"
)

var queryTemplates = map[MetricName]string{
	// These queries intentionally target the panel's own bounded projection.
	// Agent and direct collectors write the same names to /metrics, so history,
	// alerts and the UI read the values that were actually accepted by V8.
	MetricCPU:             `server_panel_host_cpu_usage_percent{host_id="%s"}`,
	MetricMemory:          `server_panel_host_memory_usage_percent{host_id="%s"}`,
	MetricDisk:            `server_panel_host_disk_usage_percent{host_id="%s"}`,
	MetricNetworkReceive:  `sum(rate(server_panel_host_network_receive_bytes_total{host_id="%s",device!="lo"}[5m]))`,
	MetricNetworkTransmit: `sum(rate(server_panel_host_network_transmit_bytes_total{host_id="%s",device!="lo"}[5m]))`,
	MetricLoad:            `server_panel_host_load1{host_id="%s"}`,
	MetricHostUp:          `server_panel_host_online{host_id="%s"}`,
	MetricHostSampleTime:  `server_panel_host_sample_timestamp_seconds{host_id="%s"}`,
	MetricDocker:          `server_panel_container_running{host_id="%s"}`,
	MetricFailedServices:  `server_panel_host_failed_services{host_id="%s"}`,
	MetricDiskHealth:      `server_panel_host_disk_health_problems{host_id="%s"}`,
}

var ErrPrometheusUnavailable = errors.New("prometheus is unavailable")
var ErrPrometheusQueryDenied = errors.New("Prometheus query is restricted")

type RestrictedQueryOptions struct {
	Start, End            time.Time
	Step                  time.Duration
	MaxSeries, MaxSamples int
}

// QueryRestricted is the explicit admin seam for diagnostics. Normal panel
// routes must use the closed MetricName APIs above; arbitrary PromQL is never
// accepted from an ordinary user.
func (c *PrometheusClient) QueryRestricted(ctx context.Context, role, query string, options RestrictedQueryOptions) (json.RawMessage, error) {
	if !strings.EqualFold(strings.TrimSpace(role), "admin") {
		return nil, ErrPrometheusQueryDenied
	}
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 2048 || strings.ContainsAny(query, "\r\n;") {
		return nil, ErrPrometheusQueryDenied
	}
	if options.MaxSeries <= 0 {
		options.MaxSeries = 500
	}
	if options.MaxSamples <= 0 {
		options.MaxSamples = 100000
	}
	if !options.Start.IsZero() || !options.End.IsZero() {
		if options.Start.IsZero() || options.End.IsZero() || !options.End.After(options.Start) || options.End.Sub(options.Start) > 31*24*time.Hour || options.Step < time.Second {
			return nil, ErrPrometheusQueryDenied
		}
		data, err := c.get(ctx, "/api/v1/query_range", url.Values{"query": []string{query}, "start": []string{strconv.FormatInt(options.Start.Unix(), 10)}, "end": []string{strconv.FormatInt(options.End.Unix(), 10)}, "step": []string{strconv.FormatInt(int64(options.Step.Seconds()), 10)}})
		if err != nil {
			return nil, err
		}
		if err := validatePrometheusPayload(data, options.MaxSeries, options.MaxSamples); err != nil {
			return nil, err
		}
		return json.RawMessage(data), nil
	}
	data, err := c.get(ctx, "/api/v1/query", url.Values{"query": []string{query}})
	if err != nil {
		return nil, err
	}
	if err := validatePrometheusPayload(data, options.MaxSeries, options.MaxSamples); err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

func validatePrometheusPayload(raw []byte, maxSeries, maxSamples int) error {
	var data struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Values [][]json.RawMessage `json:"values"`
			Value  []json.RawMessage   `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return fmt.Errorf("decode Prometheus result: %w", err)
	}
	if len(data.Result) > maxSeries {
		return errors.New("Prometheus result exceeds series limit")
	}
	samples := 0
	for _, series := range data.Result {
		samples += len(series.Values)
		if len(series.Value) > 0 {
			samples++
		}
		if samples > maxSamples {
			return errors.New("Prometheus result exceeds sample limit")
		}
	}
	return nil
}

type PrometheusPoint struct {
	Timestamp int64
	Value     float64
}

type PrometheusRange struct {
	Points []PrometheusPoint
}

type PrometheusTarget struct {
	Health    string            `json:"health"`
	ScrapeURL string            `json:"scrapeUrl"`
	Labels    map[string]string `json:"labels"`
	LastError string            `json:"lastError,omitempty"`
}

type PrometheusClient struct {
	BaseURL    *url.URL
	HTTPClient *http.Client
	Timeout    time.Duration
}

const maxPrometheusResponseSize int64 = 8 << 20
const maxPrometheusSeries = 500
const maxPrometheusSamples = 100000

func NewPrometheusClient(rawURL string, client *http.Client) (*PrometheusClient, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("prometheus URL must be an http(s) URL without credentials")
	}
	if client == nil {
		client = &http.Client{
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           netguard.Dialer(10*time.Second, true).DialContext,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 10 * time.Second,
				IdleConnTimeout:       60 * time.Second,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &PrometheusClient{BaseURL: parsed, HTTPClient: client, Timeout: 10 * time.Second}, nil
}

func (c *PrometheusClient) Query(ctx context.Context, metric MetricName, hostID string) (PrometheusPoint, error) {
	query, err := fixedQuery(metric, hostID)
	if err != nil {
		return PrometheusPoint{}, err
	}
	payload, err := c.get(ctx, "/api/v1/query", url.Values{"query": []string{query}})
	if err != nil {
		return PrometheusPoint{}, err
	}
	return parseVector(payload)
}

// QueryName exists as a negative-security seam for callers that receive a
// string from a transport. It only converts known names to the closed enum.
func (c *PrometheusClient) QueryName(ctx context.Context, name, hostID string) (PrometheusPoint, error) {
	metric := MetricName(strings.TrimSpace(name))
	if _, ok := queryTemplates[metric]; !ok {
		return PrometheusPoint{}, errors.New("unsupported Prometheus metric")
	}
	return c.Query(ctx, metric, hostID)
}

func (c *PrometheusClient) QueryRange(ctx context.Context, metric MetricName, hostID, rawRange string) (PrometheusRange, error) {
	rangeValue := ParseHistoryRange(rawRange)
	if strings.TrimSpace(rawRange) != "" && rangeValue.Name != strings.TrimSpace(rawRange) {
		return PrometheusRange{}, errors.New("unsupported Prometheus range")
	}
	return c.QueryWindow(ctx, metric, hostID, rangeValue)
}

// QueryWindow reads a metric over rangeValue's duration at its bucket step;
// callers inside the panel (the insight analyser's 3-day and hourly 7-day
// windows) pass ranges the browser cannot ask for.
func (c *PrometheusClient) QueryWindow(ctx context.Context, metric MetricName, hostID string, rangeValue HistoryRange) (PrometheusRange, error) {
	return c.QueryWindowAt(ctx, metric, hostID, rangeValue, time.Now())
}

// QueryWindowAt is QueryWindow ending at end. Series queried together pass
// the same end so their points share timestamps and merge into one row.
func (c *PrometheusClient) QueryWindowAt(ctx context.Context, metric MetricName, hostID string, rangeValue HistoryRange, end time.Time) (PrometheusRange, error) {
	query, err := fixedQuery(metric, hostID)
	if err != nil {
		return PrometheusRange{}, err
	}
	if rangeValue.Duration <= 0 || rangeValue.Bucket <= 0 || rangeValue.Duration/rangeValue.Bucket > 11000 {
		return PrometheusRange{}, errors.New("unsupported Prometheus range")
	}
	end = end.UTC()
	start := end.Add(-rangeValue.Duration)
	values := url.Values{"query": []string{query}, "start": []string{strconv.FormatInt(start.Unix(), 10)}, "end": []string{strconv.FormatInt(end.Unix(), 10)}, "step": []string{strconv.FormatInt(int64(rangeValue.Bucket.Seconds()), 10)}}
	payload, err := c.get(ctx, "/api/v1/query_range", values)
	if err != nil {
		return PrometheusRange{}, err
	}
	return parseMatrix(payload)
}

func (c *PrometheusClient) Health(ctx context.Context) error {
	if c == nil {
		return ErrPrometheusUnavailable
	}
	_, err := c.rawGet(ctx, "/-/healthy", nil)
	return err
}

func (c *PrometheusClient) Ready(ctx context.Context) error {
	if c == nil {
		return ErrPrometheusUnavailable
	}
	_, err := c.rawGet(ctx, "/-/ready", nil)
	return err
}

func (c *PrometheusClient) Targets(ctx context.Context) ([]PrometheusTarget, error) {
	if c == nil {
		return nil, ErrPrometheusUnavailable
	}
	payload, err := c.get(ctx, "/api/v1/targets", url.Values{"state": []string{"active"}})
	if err != nil {
		return nil, err
	}
	var response struct {
		ActiveTargets []PrometheusTarget `json:"activeTargets"`
	}
	if err := json.Unmarshal(payload, &response); err != nil {
		return nil, fmt.Errorf("decode Prometheus targets: %w", err)
	}
	return response.ActiveTargets, nil
}

func fixedQuery(metric MetricName, hostID string) (string, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" || strings.ContainsAny(hostID, "\x00\r\n") {
		return "", errors.New("host ID is required")
	}
	// Prometheus label values are escaped here, not concatenated from raw URL
	// or browser input. The host ID contract excludes quotes and backslashes.
	if strings.ContainsAny(hostID, `"\\`) {
		return "", errors.New("host ID contains invalid label characters")
	}
	template, ok := queryTemplates[metric]
	if !ok {
		return "", errors.New("unsupported Prometheus metric")
	}
	if strings.Count(template, "%s") == 1 {
		return fmt.Sprintf(template, hostID), nil
	}
	return fmt.Sprintf(template, hostID, hostID), nil
}

func (c *PrometheusClient) get(ctx context.Context, path string, values url.Values) ([]byte, error) {
	body, err := c.rawGet(ctx, path, values)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Status string          `json:"status"`
		Error  string          `json:"error"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("decode Prometheus response: %w", err)
	}
	if envelope.Status != "success" {
		return nil, fmt.Errorf("prometheus query failed: %s", envelope.Error)
	}
	return envelope.Data, nil
}

func (c *PrometheusClient) rawGet(ctx context.Context, path string, values url.Values) ([]byte, error) {
	if c == nil || c.BaseURL == nil || c.HTTPClient == nil {
		return nil, ErrPrometheusUnavailable
	}
	base := *c.BaseURL
	base.Path = strings.TrimRight(base.Path, "/") + path
	base.RawQuery = values.Encode()
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	requestContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := c.HTTPClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPrometheusUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: HTTP %d", ErrPrometheusUnavailable, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxPrometheusResponseSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxPrometheusResponseSize {
		return nil, errors.New("Prometheus response exceeds size limit")
	}
	return body, nil
}

func parseVector(raw []byte) (PrometheusPoint, error) {
	var data struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Value []json.RawMessage `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return PrometheusPoint{}, fmt.Errorf("decode Prometheus vector: %w", err)
	}
	if data.ResultType != "vector" || len(data.Result) == 0 || len(data.Result[0].Value) != 2 {
		return PrometheusPoint{}, errors.New("Prometheus vector has no usable sample")
	}
	point, err := decodePoint(data.Result[0].Value)
	if err != nil {
		return PrometheusPoint{}, err
	}
	return point, nil
}

func parseMatrix(raw []byte) (PrometheusRange, error) {
	var data struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Values [][]json.RawMessage `json:"values"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return PrometheusRange{}, fmt.Errorf("decode Prometheus matrix: %w", err)
	}
	if data.ResultType != "matrix" {
		return PrometheusRange{}, errors.New("Prometheus matrix has no usable samples")
	}
	// An empty result is a valid Prometheus response. It means the target has
	// not produced a sample for this host/range, which the API exposes as
	// no_data instead of converting it into a gateway error or zero values.
	if len(data.Result) == 0 {
		return PrometheusRange{Points: []PrometheusPoint{}}, nil
	}
	if len(data.Result) > maxPrometheusSeries {
		return PrometheusRange{}, errors.New("Prometheus matrix exceeds series limit")
	}
	out := PrometheusRange{Points: make([]PrometheusPoint, 0, len(data.Result[0].Values))}
	samples := 0
	for _, values := range data.Result[0].Values {
		samples++
		if samples > maxPrometheusSamples {
			return PrometheusRange{}, errors.New("Prometheus matrix exceeds sample limit")
		}
		point, err := decodePoint(values)
		if err != nil {
			return PrometheusRange{}, err
		}
		out.Points = append(out.Points, point)
	}
	if len(out.Points) == 0 {
		return PrometheusRange{Points: []PrometheusPoint{}}, nil
	}
	return out, nil
}

func decodePoint(values []json.RawMessage) (PrometheusPoint, error) {
	if len(values) != 2 {
		return PrometheusPoint{}, errors.New("Prometheus sample shape is invalid")
	}
	var timestamp float64
	if err := json.Unmarshal(values[0], &timestamp); err != nil {
		return PrometheusPoint{}, errors.New("Prometheus timestamp is invalid")
	}
	var rawValue string
	if err := json.Unmarshal(values[1], &rawValue); err != nil {
		return PrometheusPoint{}, errors.New("Prometheus value is invalid")
	}
	value, err := strconv.ParseFloat(rawValue, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.IsNaN(timestamp) || math.IsInf(timestamp, 0) {
		return PrometheusPoint{}, errors.New("Prometheus sample is not finite")
	}
	return PrometheusPoint{Timestamp: int64(timestamp), Value: value}, nil
}

// QueryUsual is how a metric of a host behaved over the past week: its
// mean and standard deviation, for thresholds that follow the host.
func (c *PrometheusClient) QueryUsual(ctx context.Context, metric MetricName, hostID string) (float64, float64, error) {
	if c == nil {
		return 0, 0, ErrPrometheusUnavailable
	}
	query, err := fixedQuery(metric, hostID)
	if err != nil {
		return 0, 0, err
	}
	values := [2]float64{}
	for index, function := range []string{"avg_over_time", "stddev_over_time"} {
		payload, err := c.get(ctx, "/api/v1/query", url.Values{"query": []string{function + "((" + query + ")[" + baselineWeek + ":" + baselineResolution + "])"}})
		if err != nil {
			return 0, 0, err
		}
		point, err := parseVector(payload)
		if err != nil {
			return 0, 0, err
		}
		values[index] = point.Value
	}
	return values[0], values[1], nil
}
