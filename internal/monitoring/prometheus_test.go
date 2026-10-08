package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPrometheusClientUsesOnlyFixedQueriesAndParsesSamples(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{
			"resultType": "vector", "result": []any{map[string]any{"metric": map[string]string{"host_id": "host-1"}, "value": []any{1710000000, "42.5"}}},
		}})
	}))
	defer server.Close()

	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Query(context.Background(), MetricCPU, "host-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Value != 42.5 || result.Timestamp != 1710000000 {
		t.Fatalf("result = %#v", result)
	}
	if !strings.Contains(query, `host_id="host-1"`) || strings.Contains(query, "host-1\\\"") {
		t.Fatalf("query = %q", query)
	}
	if _, err := client.QueryName(context.Background(), "rate(node_cpu_seconds_total[5m])", "host-1"); err == nil {
		t.Fatal("arbitrary PromQL must be rejected")
	}
}

func TestPrometheusClientRejectsNaNAndMissingResults(t *testing.T) {
	for _, body := range []string{
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1710000000,"NaN"]}]}}`,
		`{"status":"success","data":{"resultType":"vector","result":[]}}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}))
		client, err := NewPrometheusClient(server.URL, server.Client())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = client.Query(context.Background(), MetricCPU, "host-1"); err == nil {
			t.Fatalf("body %s must fail", body)
		}
		server.Close()
	}
}

func TestPrometheusRangeRejectsInvalidRange(t *testing.T) {
	client, err := NewPrometheusClient("http://127.0.0.1:1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.QueryRange(context.Background(), MetricCPU, "host-1", "10y"); err == nil {
		t.Fatal("unsupported range must fail before network")
	}
}

func TestPrometheusRangeTreatsEmptyResultAsNoData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.QueryRange(context.Background(), MetricCPU, "host-1", "30d")
	if err != nil || len(result.Points) != 0 {
		t.Fatalf("empty range = %#v, err=%v", result, err)
	}
}

func TestPrometheusTargetsReadsActiveTargetsFromUnwrappedData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/targets" || r.URL.Query().Get("state") != "active" {
			t.Errorf("unexpected target request: %s", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"activeTargets":[{"health":"up","scrapeUrl":"http://127.0.0.1:3000/metrics","labels":{"job":"server-panel"}}]}}`))
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	targets, err := client.Targets(context.Background())
	if err != nil || len(targets) != 1 || targets[0].Health != "up" || targets[0].Labels["job"] != "server-panel" {
		t.Fatalf("targets = %#v, err=%v", targets, err)
	}
}
