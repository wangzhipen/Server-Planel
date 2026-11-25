package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
)

type panelDrillKV struct {
	mu     sync.Mutex
	values map[string]string
}

func (k *panelDrillKV) Get(_ context.Context, key string) (string, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	value, ok := k.values[key]
	return value, ok, nil
}

func (k *panelDrillKV) SetMany(_ context.Context, values map[string]string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	for key, value := range values {
		k.values[key] = value
	}
	return nil
}

func TestPanelDrillRoutes(t *testing.T) {
	routes := [][3]string{{"GET", "/api/v8/backups/offsite/panel-drills", ""}, {"POST", "/api/v8/backups/offsite/panel-drills", `{}`}, {"POST", "/api/v8/backups/offsite/panel-drills/settings", `{"intervalDays":14}`}}
	member, _ := drillEngine(t, "member")
	for _, route := range routes {
		if record := call(member, route[0], route[1], route[2]); record.Code != http.StatusForbidden {
			t.Errorf("member %s %s: %d", route[0], route[1], record.Code)
		}
	}
	engine, center := drillEngine(t, "admin")
	if record := call(engine, "GET", routes[0][1], ""); record.Code != http.StatusServiceUnavailable {
		t.Fatalf("without drills: %d", record.Code)
	}
	offsite := &backupcenter.Offsite{Center: center, Store: backupcenter.NewMemoryOffsiteStore()}
	center.Offsite = offsite
	center.PanelDrills = &backupcenter.PanelDrills{Offsite: offsite, Store: backupcenter.NewMemoryPanelDrillStore(), Settings: &panelDrillKV{values: map[string]string{}}}
	record := call(engine, "GET", routes[0][1], "")
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"intervalDays":7`) || !strings.Contains(record.Body.String(), `"targets":[]`) {
		t.Fatalf("list: %d %s", record.Code, record.Body.String())
	}
	if record := call(engine, "POST", routes[1][1], `{"targetId":"offsite-none"}`); record.Code != http.StatusBadRequest {
		t.Fatalf("run without a covering target: %d %s", record.Code, record.Body.String())
	}
	if record := call(engine, "POST", routes[2][1], `{"intervalDays":0}`); record.Code != http.StatusBadRequest {
		t.Fatalf("bad interval: %d", record.Code)
	}
	if record := call(engine, "POST", routes[2][1], `{"intervalDays":14}`); record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"staleDays":29`) {
		t.Fatalf("settings: %d %s", record.Code, record.Body.String())
	}
}
