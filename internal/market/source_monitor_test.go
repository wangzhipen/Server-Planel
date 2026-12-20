package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSourceTargetsCoverCatalogAndRegistries(t *testing.T) {
	targets := SourceTargets()
	if len(targets) < 15 {
		t.Fatalf("expected >= 15 source targets, got %d", len(targets))
	}
	seen := map[string]sourceTarget{}
	for _, item := range targets {
		seen[item.Host] = item
	}
	for _, host := range []string{"mirrors.huaweicloud.com", "mirrors.aliyun.com", "mirrors.tuna.tsinghua.edu.cn", "docker.m.daocloud.io", "nginx.org", "github.com"} {
		if _, ok := seen[host]; !ok {
			t.Fatalf("missing expected source target %q", host)
		}
	}
	if seen["docker.m.daocloud.io"].Category != "registry" || len(seen["docker.m.daocloud.io"].Apps) == 0 {
		t.Fatalf("registry mirror should map to docker apps: %+v", seen["docker.m.daocloud.io"])
	}
}

func TestSourceMonitorProbesStatusesAndFallbackToRangeGet(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	headBlockedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Range") != "bytes=0-0" {
			t.Errorf("expected Range bytes=0-0 fallback, got %q", r.Header.Get("Range"))
		}
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("x"))
	}))
	defer headBlockedSrv.Close()

	registrySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer registrySrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer failSrv.Close()

	monitor := &SourceMonitor{
		Client:    okSrv.Client(),
		TTL:       time.Minute,
		SlowAfter: 2 * time.Second,
		Targets: []sourceTarget{
			{Host: "ok.local", Name: "OK", NameEn: "OK", Category: "mirror", ProbeURL: okSrv.URL, Apps: []string{"nginx"}},
			{Host: "range.local", Name: "Range", NameEn: "Range", Category: "upstream", ProbeURL: headBlockedSrv.URL, Apps: []string{"redis"}},
			{Host: "reg.local", Name: "Registry", NameEn: "Registry", Category: "registry", ProbeURL: registrySrv.URL, Apps: []string{"wordpress"}},
			{Host: "fail.local", Name: "Fail", NameEn: "Fail", Category: "upstream", ProbeURL: failSrv.URL, Apps: []string{"go"}},
		},
	}

	report := monitor.Check(context.Background(), true)
	if report.Summary.Total != 4 || report.Summary.OK != 3 || report.Summary.Unreachable != 1 {
		t.Fatalf("unexpected summary: %+v", report.Summary)
	}
	byHost := map[string]SourceProbe{}
	for _, s := range report.Sources {
		byHost[s.Host] = s
	}
	if !byHost["ok.local"].Downloadable || byHost["ok.local"].Status != "ok" {
		t.Fatalf("ok.local: %+v", byHost["ok.local"])
	}
	if !byHost["range.local"].Downloadable || byHost["range.local"].HTTPStatus != http.StatusPartialContent {
		t.Fatalf("range.local should succeed via Range GET: %+v", byHost["range.local"])
	}
	if !byHost["reg.local"].Downloadable || byHost["reg.local"].HTTPStatus != http.StatusUnauthorized {
		t.Fatalf("reg.local 401 should count as reachable registry: %+v", byHost["reg.local"])
	}
	if byHost["fail.local"].Downloadable || byHost["fail.local"].Status != "unreachable" {
		t.Fatalf("fail.local should be unreachable: %+v", byHost["fail.local"])
	}
}
