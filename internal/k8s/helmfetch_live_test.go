package k8s

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/k8s/helmlite"
)

// TestFetchLive pulls a real chart when K8S_LIVE_CHARTS is set.
func TestFetchLive(t *testing.T) {
	if os.Getenv("K8S_LIVE_CHARTS") == "" {
		t.Skip("K8S_LIVE_CHARTS is not set")
	}
	service := &Service{}
	// withLAN: a dev machine behind a fake-IP DNS proxy resolves to private addresses.
	ctx, cancel := context.WithTimeout(withLAN(context.Background(), true), 2*time.Minute)
	defer cancel()
	for _, ref := range []ChartRef{{Repo: "oci://registry-1.docker.io/bitnamicharts/redis"}, {Repo: "https://charts.min.io", Chart: "minio"}} {
		start := time.Now()
		data, version, err := service.FetchChart(ctx, ref)
		if err != nil {
			t.Errorf("%s: %v", ref.Repo, err)
			continue
		}
		chart, err := helmlite.LoadArchive(data)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s %s: %s %d bytes in %s", ref.Repo, version, chart.Metadata.Name, len(data), time.Since(start).Round(time.Millisecond))
	}
}
