package notification

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A primary channel whose robot address is wrong still gets the alert out:
// after its retries the message goes to the backup channel, with the reason.
func TestAMessageTheMainChannelCannotDeliverGoesToTheBackupChannel(t *testing.T) {
	var brokenHits atomic.Int32
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		brokenHits.Add(1)
		http.Error(w, "robot not found", http.StatusNotFound)
	}))
	t.Cleanup(broken.Close)
	var mu sync.Mutex
	var received []string
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		received = append(received, string(body))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(backup.Close)
	store := &channelSettings{values: map[string]string{}}
	c := NewChannels(store, reversibleSealer())
	c.retryDelay = func(int) time.Duration { return 0 }
	brokenURL, _ := c.seal(broken.URL)
	backupURL, _ := c.seal(backup.URL)
	otherURL, _ := c.seal(backup.URL + "/other")
	if err := c.save(context.Background(), []Channel{
		{ID: "main", Type: "webhook", Name: "ops robot", Enabled: true, URL: brokenURL, Events: []string{EventAlertFiring}},
		{ID: "spare", Type: "webhook", Name: "spare", Enabled: true, Fallback: true, URL: backupURL},
		// A backup channel that is switched off gets nothing.
		{ID: "off", Type: "webhook", Name: "off", Enabled: false, Fallback: true, URL: otherURL},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)
	if n := c.Notify(Message{Kind: EventAlertFiring, Title: "disk full on web-1", Text: "/ is 97% full", Level: "critical"}); n != 1 {
		t.Fatalf("queued %d", n)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		got := len(received)
		mu.Unlock()
		if got > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the backup channel never heard of the alert")
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitOutbox(t, c)
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 1 || !strings.Contains(received[0], "disk full on web-1") || !strings.Contains(received[0], "ops robot") || !strings.Contains(received[0], "404") {
		t.Fatalf("backup channel got: %q", received)
	}
	items, _ := c.load(context.Background())
	for _, item := range items {
		if item.ID == "main" && (item.LastStatus != "failed" || item.FailStreak != 4) {
			t.Fatalf("main channel after %d tries: %+v", brokenHits.Load(), item)
		}
		if item.ID == "spare" && (item.LastStatus != "success" || item.FailStreak != 0) {
			t.Fatalf("spare channel: %+v", item)
		}
	}
}

// When the backup channel fails too, nothing is passed on again, and a
// backup channel that already subscribes to the event is not sent a copy.
func TestBackupDeliveriesNeverCascade(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		http.Error(w, "down", http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)
	store := &channelSettings{values: map[string]string{}}
	c := NewChannels(store, reversibleSealer())
	c.retryDelay = func(int) time.Duration { return 0 }
	seal := func(path string) string { value, _ := c.seal(server.URL + path); return value }
	if err := c.save(context.Background(), []Channel{
		{ID: "main", Type: "webhook", Name: "main", Enabled: true, URL: seal("/main"), Events: []string{EventTaskFailed}},
		{ID: "spare", Type: "webhook", Name: "spare", Enabled: true, Fallback: true, URL: seal("/spare")},
		{ID: "subscribed", Type: "webhook", Name: "subscribed", Enabled: true, Fallback: true, URL: seal("/subscribed"), Events: []string{EventTaskFailed}},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)
	c.Notify(Message{Kind: EventTaskFailed, Title: "backup failed", Text: "x"})
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		done := hits["/spare"] >= 4
		mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("hits: %v", hits)
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitOutbox(t, c)
	mu.Lock()
	defer mu.Unlock()
	// main and subscribed each tried four times on their own; spare got one
	// copy (from main; subscribed has its own) and tried it four times.
	if hits["/main"] != 4 || hits["/subscribed"] != 4 || hits["/spare"] != 8 {
		t.Fatalf("hits: %v", hits)
	}
}

// A channel's last test result belongs to its address: renaming keeps it,
// pointing it somewhere else makes it untested again, so the settings and
// the first-run wizard ask for a new test.
func TestAChannelSentSomewhereElseIsUntestedAgain(t *testing.T) {
	store := &channelSettings{values: map[string]string{}}
	channels := NewChannels(store, reversibleSealer())
	ctx := context.Background()
	saved, err := channels.Replace(ctx, []Channel{{Type: "dingtalk", Name: "ops", Enabled: true, Events: []string{EventTaskFailed}, URL: "https://oapi.dingtalk.com/robot/send?access_token=one"}, {Type: "webhook", Name: "spare", Enabled: true, Fallback: true, URL: "https://hooks.example.com/spare"}})
	if err != nil {
		t.Fatal(err)
	}
	if saved[0].LastStatus != "" || !saved[1].Fallback || len(saved[1].Events) != 0 {
		t.Fatalf("new channels: %+v", saved)
	}
	for _, item := range saved {
		channels.record(ctx, item.ID, nil)
	}
	channels.record(ctx, saved[1].ID, errors.New("HTTP 500"))
	renamed, err := channels.Replace(ctx, []Channel{{ID: saved[0].ID, Type: "dingtalk", Name: "ops team", Enabled: true, Events: []string{EventTaskFailed}}, {ID: saved[1].ID, Type: "webhook", Name: "spare", Enabled: true, Fallback: true}})
	if err != nil || renamed[0].LastStatus != "success" || renamed[1].LastStatus != "failed" || renamed[1].FailStreak != 1 {
		t.Fatalf("renamed: %+v %v", renamed, err)
	}
	moved, err := channels.Replace(ctx, []Channel{{ID: saved[0].ID, Type: "dingtalk", Name: "ops team", Enabled: true, Events: []string{EventTaskFailed}, URL: "https://oapi.dingtalk.com/robot/send?access_token=two"}, {ID: saved[1].ID, Type: "webhook", Name: "spare", Enabled: true, Fallback: true}})
	if err != nil || moved[0].LastStatus != "" || moved[0].LastAt != "" || moved[1].LastStatus != "failed" {
		t.Fatalf("moved: %+v %v", moved, err)
	}
}
