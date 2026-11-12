package web

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/probe"
)

func TestStatusDomainShowsOnlyThePage(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	store, err := probe.NewStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	service := probe.NewService(store)
	check, err := service.Save(ctx, probe.Check{Name: "shop", Spec: probe.Spec{Kind: probe.KindHTTP, Target: "https://shop.example/"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveStatusPage(ctx, probe.StatusPage{Title: "Shop status", Checks: []string{check.ID}, Enabled: true, Domain: "status.shop.example"}, false); err != nil {
		t.Fatal(err)
	}
	services := NewTestServices()
	services.Probe = service
	server := NewServer(services)
	get := func(host, path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Host = host
		record := httptest.NewRecorder()
		server.ServeHTTP(record, request)
		return record
	}
	if record := get("status.shop.example", "/"); record.Code != http.StatusOK || !strings.Contains(record.Body.String(), "Shop status") || !strings.Contains(record.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("status domain root: %d %s", record.Code, firstBytes(record.Body.String()))
	}
	for _, path := range []string{"/login", "/app/", "/api/v8/hosts", "/status/whatever", "/health"} {
		if record := get("status.shop.example:443", path); record.Code != http.StatusNotFound {
			t.Errorf("%s on the status domain: %d", path, record.Code)
		}
	}
	if record := get("panel.example", "/"); strings.Contains(record.Body.String(), "Shop status") {
		t.Fatal("the panel's own address shows the status page")
	}
}
