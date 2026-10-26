package monitoring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

// The insight analyser reads 3-day and hourly 7-day windows that are not
// browser range names; Prometheus must still be asked for them.
func TestPrometheusHistoryServesInternalWindows(t *testing.T) {
	var mu sync.Mutex
	steps := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" {
			http.NotFound(w, r)
			return
		}
		start, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		end, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)
		mu.Lock()
		steps[r.URL.Query().Get("step")+"/"+strconv.FormatInt((end-start)/3600, 10)] = true
		mu.Unlock()
		stamp := strconv.FormatInt(end, 10)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"values":[[` + stamp + `,"40"]]}]}}`))
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	repository := NewPrometheusHistoryRepository(client, NewMetricRegistry())
	window := HistoryRange{Name: "3d", Duration: 72 * time.Hour, Bucket: time.Hour}
	points, err := repository.History(context.Background(), "host-1", window, time.Now())
	if err != nil || len(points) != 1 || points[0].DiskUsage.Average != 40 {
		t.Fatalf("points=%+v err=%v", points, err)
	}
	if !steps["3600/72"] {
		t.Fatalf("queried %v", steps)
	}
	if _, err := client.QueryRange(context.Background(), MetricCPU, "host-1", "3d"); err == nil {
		t.Fatal("browser ranges must stay limited to the known names")
	}
}
