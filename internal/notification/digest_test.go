package notification

import (
	"context"
	"strings"
	"testing"
	"time"
)

type memSettingStore struct {
	vals map[string]string
}

func (m *memSettingStore) Get(_ context.Context, key string) (string, bool, error) {
	v, ok := m.vals[key]
	return v, ok, nil
}

func (m *memSettingStore) SetMany(_ context.Context, entries map[string]string) error {
	if m.vals == nil {
		m.vals = map[string]string{}
	}
	for k, v := range entries {
		m.vals[k] = v
	}
	return nil
}

func TestDigestFormatAndScheduleDue(t *testing.T) {
	now := time.Date(2026, 11, 26, 9, 10, 0, 0, time.Local) // Thursday
	snap := DigestSnapshot{
		FiringAlerts:   2,
		FailedTasks24h: 1,
		ExpiringHosts:  []DigestHostExpiry{{HostID: "h1", Name: "web01", DaysLeft: 5, DueDate: "2026-12-01"}},
		ExpiringCerts:  []DigestCertExpiry{{Domain: "example.com", DaysLeft: 7, NotAfter: "2026-12-03"}},
	}
	title, md := FormatDigest(snap, now)
	if !strings.Contains(title, "2026-11-26") {
		t.Fatalf("unexpected title: %q", title)
	}
	for _, want := range []string{"web01", "example.com", "进行中告警：2", "近 24 小时失败任务：1"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}

	s := DigestSettings{Enabled: true, Schedule: "daily", Hour: 9}
	due, key := isDue(s, now, "")
	if !due || key != "2026-11-26" {
		t.Fatalf("expected daily due, got due=%v key=%q", due, key)
	}
	if dueAgain, _ := isDue(s, now, key); dueAgain {
		t.Fatal("should not fire twice on the same day")
	}

	weekly := DigestSettings{Enabled: true, Schedule: "weekly", Hour: 9, Weekday: int(time.Monday)}
	if dueW, _ := isDue(weekly, now, ""); dueW {
		t.Fatal("weekly Monday digest should not fire on Thursday")
	}
}

func TestDigestSettingsPersistence(t *testing.T) {
	store := &memSettingStore{}
	ch := NewChannels(store, Sealer{})
	svc := &DigestService{Channels: ch}
	saved, err := svc.SaveSettings(context.Background(), DigestSettings{
		Enabled:    true,
		Schedule:   "weekly",
		Hour:       8,
		Weekday:    5,
		ChannelIDs: []string{"ch-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Enabled || saved.Schedule != "weekly" || saved.Hour != 8 || saved.Weekday != 5 {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}
	loaded, err := svc.Settings(context.Background())
	if err != nil || !loaded.Enabled || len(loaded.ChannelIDs) != 1 || loaded.ChannelIDs[0] != "ch-1" {
		t.Fatalf("loaded = %+v, err = %v", loaded, err)
	}
}
