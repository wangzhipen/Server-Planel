package settings

import (
	"context"
	"errors"
	"testing"
)

type memoryStore struct{ values map[string]string }

func (s *memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := s.values[key]
	return value, ok, nil
}
func (s *memoryStore) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		s.values[key] = value
	}
	return nil
}

type failingStore struct{ memoryStore }

func (s *failingStore) SetMany(context.Context, map[string]string) error {
	return errors.New("write failed")
}

func TestPanelSettingsUseDefaultsAndRejectInvalidValues(t *testing.T) {
	service := NewService(&memoryStore{values: map[string]string{}})
	value, err := service.Panel(context.Background())
	if err != nil || value.TerminalFontSize != 14 || value.SoftwareTaskTimeoutSeconds != 1800 || value.AuditHistoryRetentionDays != 0 {
		t.Fatalf("defaults=%#v err=%v", value, err)
	}
	value.DefaultDir = "/srv/apps"
	value.MonitorMaxConcurrency = 10
	value.AuditHistoryRetentionDays = 3650
	if _, err := service.SavePanel(context.Background(), value); err != nil {
		t.Fatal(err)
	}
	loaded, err := service.Panel(context.Background())
	if err != nil || loaded.DefaultDir != "/srv/apps" || loaded.MonitorMaxConcurrency != 10 || loaded.AuditHistoryRetentionDays != 3650 {
		t.Fatalf("loaded=%#v err=%v", loaded, err)
	}
	value.DefaultDir = "relative"
	if _, err := service.SavePanel(context.Background(), value); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid dir err=%v", err)
	}
	value.DefaultDir = "/srv/apps"
	value.MonitorInterval = 1
	if _, err := service.SavePanel(context.Background(), value); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid interval err=%v", err)
	}
}

func TestSavePanelDoesNotPartiallyPersistOnStoreFailure(t *testing.T) {
	store := &failingStore{memoryStore{values: map[string]string{"ui.defaultDir": "/old"}}}
	service := NewService(store)
	value, err := service.Panel(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	value.DefaultDir = "/new"
	if _, err := service.SavePanel(context.Background(), value); err == nil {
		t.Fatal("expected write failure")
	}
	if store.values["ui.defaultDir"] != "/old" {
		t.Fatalf("store changed after failed write: %#v", store.values)
	}
}

func TestPanelRejectsMalformedPersistedInteger(t *testing.T) {
	service := NewService(&memoryStore{values: map[string]string{"monitor.refreshInterval": "10seconds"}})
	if _, err := service.Panel(context.Background()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
}
