package monitoring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type prometheusRunner struct {
	action string
}

func TestRestrictedPrometheusQueryRequiresAdminAndBoundsOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/api/v1/query") {
			t.Fatalf("path=%s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":["1","2"]}]}}`))
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.QueryRestricted(context.Background(), "member", "up", RestrictedQueryOptions{}); !errors.Is(err, ErrPrometheusQueryDenied) {
		t.Fatalf("member query err=%v", err)
	}
	if _, err := client.QueryRestricted(context.Background(), "admin", "up;drop", RestrictedQueryOptions{}); !errors.Is(err, ErrPrometheusQueryDenied) {
		t.Fatalf("unsafe query err=%v", err)
	}
	if _, err := client.QueryRestricted(context.Background(), "admin", "up", RestrictedQueryOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.QueryRestricted(context.Background(), "admin", "up", RestrictedQueryOptions{Start: time.Now().Add(-time.Hour), End: time.Now(), Step: time.Second}); err != nil {
		t.Fatal(err)
	}
}

func (r *prometheusRunner) Run(_ context.Context, command string, args ...string) (string, error) {
	r.action = command
	if command == "prometheus" {
		return "prometheus, version 3.5.0", nil
	}
	return "", nil
}

func TestExternalPrometheusEndpointRejectsSSRFTargets(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1:9090", "http://169.254.169.254/latest", "http://localhost:9090", "http://10.0.0.2:9090"} {
		if err := ValidateExternalPrometheusEndpoint(raw); err == nil {
			t.Fatalf("endpoint %s was accepted", raw)
		}
	}
	if err := ValidateExternalPrometheusEndpoint("https://prometheus.example.com"); err != nil {
		t.Fatal(err)
	}
}

func TestManagedPrometheusLifecycleUsesFixedCommands(t *testing.T) {
	manager, err := NewPrometheusManager(PrometheusManaged, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	runner := &prometheusRunner{}
	manager.Runner = runner
	if err := manager.Start(context.Background()); err != nil || runner.action != "systemctl" {
		t.Fatalf("start err=%v action=%s", err, runner.action)
	}
	if _, err := manager.Version(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if errors.Is(manager.Start(context.Background()), ErrPrometheusUnavailable) {
		t.Fatal("manager should use lifecycle unavailable error, not Prometheus query error")
	}
}
