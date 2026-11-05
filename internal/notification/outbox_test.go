package notification

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

func queuedFixture(t *testing.T, handler http.HandlerFunc) (*Channels, *channelSettings) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	store := &channelSettings{values: map[string]string{}}
	c := NewChannels(store, reversibleSealer())
	c.Client = server.Client()
	u, err := c.seal(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.save(context.Background(), []Channel{{ID: "queue-test", Type: "webhook", Name: "fixture", Enabled: true, URL: u, Events: []string{EventTaskFailed}}}); err != nil {
		t.Fatal(err)
	}
	c.retryDelay = func(int) time.Duration { return 0 }
	return c, store
}
func waitOutbox(t *testing.T, c *Channels) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		n, err := c.outboxSize(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queue did not drain: %d", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestOutboxQueuesBurstAndBoundsDeliveryConcurrency(t *testing.T) {
	var active, peak, delivered atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{}, 12)
	c, store := queuedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		entered <- struct{}{}
		<-release
		delivered.Add(1)
		w.WriteHeader(200)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)
	for i := 0; i < 12; i++ {
		if n := c.Notify(Message{Kind: EventTaskFailed, Title: "fixture", Text: "private-body"}); n != 1 {
			t.Fatal("burst was dropped")
		}
	}
	for i := 0; i < 8; i++ {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("workers did not start")
		}
	}
	store.mu.Lock()
	raw := store.values[outboxKey]
	store.mu.Unlock()
	if strings.Contains(raw, "private-body") {
		close(release)
		t.Fatal("plaintext message persisted")
	}
	if peak.Load() > 8 {
		close(release)
		t.Fatal("delivery concurrency is unbounded")
	}
	close(release)
	waitOutbox(t, c)
	if delivered.Load() != 12 {
		t.Fatalf("delivered %d of 12", delivered.Load())
	}
}
func TestOutboxResumesPersistedWorkAndRetriesFailure(t *testing.T) {
	var hits atomic.Int32
	c, store := queuedFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	})
	if c.Notify(Message{Kind: EventTaskFailed, Text: "resume"}) != 1 {
		t.Fatal("not persisted")
	}
	resumed := NewChannels(store, c.Sealer)
	resumed.Client = c.Client
	resumed.retryDelay = func(int) time.Duration { return 0 }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resumed.Start(ctx)
	waitOutbox(t, resumed)
	if hits.Load() != 2 {
		t.Fatalf("retry/recovery calls=%d", hits.Load())
	}
}
func TestOutboxRechecksDisabledChannelBeforeSend(t *testing.T) {
	var hits atomic.Int32
	c, _ := queuedFixture(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1) })
	if c.Notify(Message{Kind: EventTaskFailed, Text: "must not send"}) != 1 {
		t.Fatal("not queued")
	}
	items, err := c.load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	items[0].Enabled = false
	if err = c.save(context.Background(), items); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)
	waitOutbox(t, c)
	if hits.Load() != 0 {
		t.Fatal("disabled channel received queued message")
	}
}

func TestOutboxSurvivesDatabaseCloseAndReopen(t *testing.T) {
	var hits atomic.Int32
	c, fixture := queuedFixture(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(200) })
	dbPath := filepath.Join(t.TempDir(), "outbox.db")
	first, err := migration.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	store := settings.NewSQLiteStore(first.Database())
	if err := store.SetMany(context.Background(), fixture.values); err != nil {
		t.Fatal(err)
	}
	c.Store = store
	if c.Notify(Message{Kind: EventTaskFailed, Text: "durable-delivery"}) != 1 {
		t.Fatal("not persisted")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := migration.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	resumed := NewChannels(settings.NewSQLiteStore(second.Database()), c.Sealer)
	resumed.Client = c.Client
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resumed.Start(ctx)
	waitOutbox(t, resumed)
	if hits.Load() != 1 {
		t.Fatalf("reopened delivery calls=%d", hits.Load())
	}
}
