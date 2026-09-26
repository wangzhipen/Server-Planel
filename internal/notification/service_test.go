package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func testStore(t *testing.T) *SQLiteStore {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "panel.db")
	m, err := migration.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('user-a','a','member','salt','hash',1,'2026-01-01','2026-01-01'),('user-b','b','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return NewSQLiteStore(m.Database())
}

func TestReadStateIsUserScopedAndIdempotent(t *testing.T) {
	store := testStore(t)
	service := NewService(store)
	now := time.Date(2026, 9, 15, 1, 2, 3, 0, time.UTC)
	if err := service.MarkRead(context.Background(), "user-a", "task:1", now); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkRead(context.Background(), "user-a", "task:1", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkRead(context.Background(), "user-b", "task:1", now); err != nil {
		t.Fatal(err)
	}
	a, err := service.List(context.Background(), "user-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 1 || a[0].NotificationID != "task:1" || !a[0].ReadAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("unexpected user-a state: %#v", a)
	}
	b, err := service.List(context.Background(), "user-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 1 || b[0].NotificationID != "task:1" {
		t.Fatalf("unexpected user-b state: %#v", b)
	}
	if err := service.MarkUnread(context.Background(), "user-a", "task:1"); err != nil {
		t.Fatal(err)
	}
	a, err = service.List(context.Background(), "user-a")
	if err != nil || len(a) != 0 {
		t.Fatalf("mark unread failed: %#v %v", a, err)
	}
}

func TestMarkAllReadAndMissingSourceAreSafe(t *testing.T) {
	store := testStore(t)
	service := NewService(store)
	markAllAt := time.Date(2026, 9, 15, 1, 2, 3, 0, time.UTC)
	if err := service.MarkAllRead(context.Background(), "user-a", []string{"missing:1", "task:1", "task:1"}, markAllAt); err != nil {
		t.Fatal(err)
	}
	states, err := service.List(context.Background(), "user-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 {
		t.Fatalf("states=%d want 2", len(states))
	}
	if err := service.MarkRead(context.Background(), " user-a ", " task:2 ", markAllAt.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	states, err = service.List(context.Background(), "user-a")
	if err != nil || len(states) != 3 || states[0].NotificationID != "task:2" {
		t.Fatalf("trimmed state=%#v err=%v", states, err)
	}
	if err := service.MarkAllRead(context.Background(), "user-a", nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkRead(context.Background(), "", "task:1", time.Now()); err != ErrInvalid {
		t.Fatalf("invalid user error=%v", err)
	}
	if err := service.MarkRead(context.Background(), "user-a", "", time.Now()); err != ErrInvalid {
		t.Fatalf("invalid id error=%v", err)
	}
}

func TestNotificationSchemaForeignKey(t *testing.T) {
	store := testStore(t)
	var count int
	err := store.DB.QueryRow(`SELECT COUNT(*) FROM notification_read_state`).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("count=%d", count)
	}
	var db *sql.DB = store.DB
	var version int
	if err := db.QueryRow(`SELECT version FROM schema_version ORDER BY applied_at DESC LIMIT 1`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != migration.CurrentSchemaVersion {
		t.Fatalf("schema=%d want=%d", version, migration.CurrentSchemaVersion)
	}
}

func TestReadStateSurvivesDatabaseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restart.db")
	first, err := migration.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('restart-user','restart','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		first.Close()
		t.Fatal(err)
	}
	if err := NewService(NewSQLiteStore(first.Database())).MarkRead(context.Background(), "restart-user", "restart:1", time.Now().UTC()); err != nil {
		first.Close()
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := migration.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	states, err := NewService(NewSQLiteStore(second.Database())).List(context.Background(), "restart-user")
	if err != nil || len(states) != 1 || states[0].NotificationID != "restart:1" {
		t.Fatalf("reopened state=%#v err=%v", states, err)
	}
}

func TestConcurrentMarksRemainIdempotent(t *testing.T) {
	store := testStore(t)
	service := NewService(store)
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := service.MarkRead(context.Background(), "user-a", "concurrent:1", time.Now().UTC()); err != nil {
				t.Errorf("mark read: %v", err)
			}
		}()
	}
	group.Wait()
	states, err := service.List(context.Background(), "user-a")
	if err != nil || len(states) != 1 || states[0].NotificationID != "concurrent:1" {
		t.Fatalf("concurrent state=%#v err=%v", states, err)
	}
}

type memorySettings struct {
	mu     sync.Mutex
	values map[string]string
	err    error
}

func (m *memorySettings) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}
func (m *memorySettings) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if m.values == nil {
		m.values = map[string]string{}
	}
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

func TestWebhookTaskAndTestEventsDeliverOnlyToLoopback(t *testing.T) {
	var received []WebhookTaskEvent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected webhook request: %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		var event WebhookTaskEvent
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Errorf("decode webhook: %v", err)
		}
		received = append(received, event)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	service := NewService(testStore(t))
	service.SetWebhookSettingsStore(&memorySettings{})
	config, err := service.SaveWebhook(context.Background(), true, server.URL+"/events")
	if err != nil || !config.Enabled || config.Endpoint != server.URL+"/events" {
		t.Fatalf("saved webhook=%+v err=%v", config, err)
	}
	if err = service.TestWebhook(context.Background()); err != nil {
		t.Fatalf("test webhook: %v", err)
	}
	if err = service.DeliverTaskEvent(context.Background(), WebhookTaskEvent{TaskID: "task-42", HostID: "host-7", Source: "software", Status: "failed", Progress: 100}); err != nil {
		t.Fatalf("task webhook: %v", err)
	}
	if err = service.DeliverTaskEvent(context.Background(), WebhookTaskEvent{TaskID: "task-42", Status: "running"}); err != nil {
		t.Fatalf("non-terminal event should be ignored: %v", err)
	}
	if len(received) != 2 || received[0].EventType != "notification.test" || received[1].EventType != "task.failed" || received[1].EventID != "task:task-42:failed" || received[1].HostID != "host-7" {
		t.Fatalf("received events=%+v", received)
	}
	config, err = service.Webhook(context.Background())
	if err != nil || config.LastDeliveryStatus != "success" || config.LastDeliveryAt == "" {
		t.Fatalf("delivery state=%+v err=%v", config, err)
	}
	config, err = service.SaveWebhook(context.Background(), true, server.URL+"/events")
	if err != nil || config.LastDeliveryStatus != "" || config.LastDeliveryAt != "" {
		t.Fatalf("editing webhook must clear previous endpoint delivery status: state=%+v err=%v", config, err)
	}
}

func TestWebhookDoesNotReportSuccessWhenDeliveryStatusCannotBePersisted(t *testing.T) {
	received := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		received <- struct{}{}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	settings := &memorySettings{}
	service := NewService(testStore(t))
	service.SetWebhookSettingsStore(settings)
	if _, err := service.SaveWebhook(context.Background(), true, server.URL); err != nil {
		t.Fatal(err)
	}
	settings.err = errors.New("settings database unavailable")
	if err := service.TestWebhook(context.Background()); err == nil {
		t.Fatal("delivery with unpersisted outcome must not report success")
	}
	select {
	case <-received:
	default:
		t.Fatal("receiver did not accept the event before the persistence failure")
	}
}

func TestWebhookRejectsNonLoopbackAndRecordsReceiverFailure(t *testing.T) {
	service := NewService(testStore(t))
	service.SetWebhookSettingsStore(&memorySettings{})
	for _, endpoint := range []string{"https://127.0.0.1:1234/events", "http://example.com:1234/events", "http://0.0.0.0:1234/events", "http://127.0.0.1/events", "http://user:pass@127.0.0.1:1234/events", "http://127.0.0.1:1234/events?token=secret"} {
		if _, err := service.SaveWebhook(context.Background(), true, endpoint); err != ErrInvalid {
			t.Errorf("endpoint %q err=%v want invalid", endpoint, err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer server.Close()
	if _, err := service.SaveWebhook(context.Background(), true, server.URL); err != nil {
		t.Fatal(err)
	}
	err := service.TestWebhook(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("test delivery err=%v", err)
	}
	config, readErr := service.Webhook(context.Background())
	if readErr != nil || config.LastDeliveryStatus != "failed" || config.LastDeliveryError != "receiver returned HTTP 503" {
		t.Fatalf("failure state=%+v err=%v", config, readErr)
	}
}

func TestWebhookDoesNotFollowRedirect(t *testing.T) {
	var redirected bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected = true }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()
	service := NewService(testStore(t))
	service.SetWebhookSettingsStore(&memorySettings{})
	if _, err := service.SaveWebhook(context.Background(), true, redirect.URL); err != nil {
		t.Fatal(err)
	}
	if err := service.TestWebhook(context.Background()); err == nil {
		t.Fatal("redirect must be a failed delivery")
	}
	if redirected {
		t.Fatal("webhook followed a redirect to a different target")
	}
}
