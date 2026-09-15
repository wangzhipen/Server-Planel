//go:build integration

package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestRealPrometheusFixture starts the real Prometheus binary only when the
// caller explicitly provides PROMETHEUS_BIN. CI without that disposable
// dependency skips with an explicit environment limitation.
func TestRealPrometheusFixture(t *testing.T) {
	bin := os.Getenv("PROMETHEUS_BIN")
	if bin == "" {
		t.Skip("ENV LIMITATION: PROMETHEUS_BIN is not configured")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("ENV LIMITATION: Prometheus binary unavailable: %v", err)
	}
	root := t.TempDir()
	cfg := filepath.Join(root, "prometheus.yml")
	if err := os.WriteFile(cfg, []byte("global:\n  scrape_interval: 1s\nscrape_configs: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	port := 19090
	cmd := exec.CommandContext(context.Background(), bin, "--config.file", cfg, "--web.listen-address", fmt.Sprintf("127.0.0.1:%d", port), "--storage.tsdb.path", filepath.Join(root, "data"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	client, err := NewPrometheusClient(fmt.Sprintf("http://127.0.0.1:%d", port), &http.Client{Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if client.Ready(context.Background()) == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("real Prometheus fixture did not become ready")
}
