package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Observe actual wire requests. Successful Streamable HTTP initialization
// is allowed to omit Mcp-Session-Id.
type wireCounts struct {
	handshakes, notifications, lists, calls atomic.Int32
}

type wireRequest struct {
	ID     int64
	Method string
	Params struct{ Cursor string }
}

type wireOptions struct {
	stateful     bool
	repeatCursor bool
	callStatus   int
	list         func(http.ResponseWriter, string, string) any
	onInit       func(context.Context, int32)
}

func wireServer(t *testing.T, opts wireOptions) (*wireCounts, External) {
	t.Helper()
	counts := new(wireCounts)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request wireRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		var result any
		w.Header().Set("Content-Type", "application/json")
		if opts.stateful && request.Method != "initialize" && r.Header.Get("Mcp-Session-Id") == "" {
			t.Errorf("missing session for %s", request.Method)
		}
		switch request.Method {
		case "initialize":
			n := counts.handshakes.Add(1)
			if opts.onInit != nil {
				opts.onInit(r.Context(), n)
			}
			if opts.stateful {
				w.Header().Set("Mcp-Session-Id", fmt.Sprint(n))
			}
			result = map[string]any{"serverInfo": map[string]any{"name": "fixture"}}
		case "notifications/initialized":
			counts.notifications.Add(1)
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			counts.lists.Add(1)
			page := map[string]any{"tools": []any{map[string]any{"name": "info", "annotations": map[string]any{"readOnlyHint": true}}}}
			if opts.repeatCursor {
				page["nextCursor"] = "same"
			}
			result = page
			if opts.list != nil {
				result = opts.list(w, r.Header.Get("Mcp-Session-Id"), request.Params.Cursor)
				if result == nil {
					return
				}
			}
		case "tools/call":
			counts.calls.Add(1)
			if opts.callStatus != 0 {
				w.WriteHeader(opts.callStatus)
				return
			}
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "ok"}}}
		default:
			t.Errorf("unexpected request %q", request.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}))
	t.Cleanup(remote.Close)
	return counts, External{ID: "wire", Enabled: true, Name: "fixture", URL: remote.URL}
}

func TestStatelessMCPReusesInitializationAfterListing(t *testing.T) {
	counts, server := wireServer(t, wireOptions{})
	c := &Client{AI: testService(t)}
	ctx := context.Background()
	if err := c.store(ctx, []External{server}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if len(c.Tools(ctx, "admin")) != 1 {
			t.Fatal("tool missing")
		}
		if _, err := c.Call(ctx, server, "info", nil); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("initialize=%d notification=%d tools/list=%d tools/call=%d", counts.handshakes.Load(), counts.notifications.Load(), counts.lists.Load(), counts.calls.Load())
	if counts.handshakes.Load() != 1 || counts.notifications.Load() != 1 || counts.lists.Load() != 1 || counts.calls.Load() != 3 {
		t.Fatal("stateless handshake repeated or a real call was lost")
	}
}

func TestConcurrentMCPCallsOnlyShareInitialization(t *testing.T) {
	for _, stateful := range []bool{false, true} {
		counts, server := wireServer(t, wireOptions{stateful: stateful})
		c := new(Client)
		var group sync.WaitGroup
		for range 8 {
			group.Go(func() {
				if _, err := c.Call(context.Background(), server, "info", nil); err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		t.Logf("stateful=%v initialize=%d notifications=%d calls=%d", stateful, counts.handshakes.Load(), counts.notifications.Load(), counts.calls.Load())
		if counts.handshakes.Load() != 1 || counts.notifications.Load() != 1 || counts.calls.Load() != 8 {
			t.Error("concurrent calls must share only the handshake")
		}
	}
}

func TestMCPStateless404NeverReplaysTool(t *testing.T) {
	counts, server := wireServer(t, wireOptions{callStatus: http.StatusNotFound})
	_, err := new(Client).Call(context.Background(), server, "change", nil)
	if err == nil || counts.handshakes.Load() != 1 || counts.calls.Load() != 1 {
		t.Fatalf("404: err=%v initialize=%d calls=%d", err, counts.handshakes.Load(), counts.calls.Load())
	}
}

func TestMCPRepeatedCursorDoesNotMultiplyTools(t *testing.T) {
	counts, server := wireServer(t, wireOptions{repeatCursor: true})
	c := &Client{AI: testService(t)}
	ctx := context.Background()
	if err := c.store(ctx, []External{server}); err != nil {
		t.Fatal(err)
	}
	tools := c.Tools(ctx, "admin")
	if len(tools) != 1 || counts.lists.Load() != 2 {
		t.Fatalf("tools/list=%d offered=%d", counts.lists.Load(), len(tools))
	}
}

func TestMCPExpiredSessionRestartsListingAtFirstPage(t *testing.T) {
	counts, server := wireServer(t, wireOptions{stateful: true, list: func(w http.ResponseWriter, session, cursor string) any {
		if session == "1" && cursor != "" {
			w.WriteHeader(http.StatusNotFound)
			return nil
		}
		tool := func(name string) map[string]any { return map[string]any{"name": name} }
		if cursor == "" {
			return map[string]any{"tools": []any{tool("first-" + session)}, "nextCursor": "cursor-" + session}
		}
		if cursor != "cursor-"+session {
			t.Errorf("reused old cursor %q in session %q", cursor, session)
		}
		return map[string]any{"tools": []any{tool("first-" + session), tool("last")}}
	}})
	c := &Client{AI: testService(t)}
	ctx := context.Background()
	if err := c.store(ctx, []External{server}); err != nil {
		t.Fatal(err)
	}
	items, err := c.toolsNow(ctx, server)
	if err != nil || counts.handshakes.Load() != 2 || counts.lists.Load() != 4 || len(items.tools) != 2 || items.tools[0].Name != "first-2" || items.tools[1].Name != "last" {
		t.Fatalf("err=%v handshakes=%d pages=%d tools=%v", err, counts.handshakes.Load(), counts.lists.Load(), items.tools)
	}
}

func TestMCPStateful404DoesNotReplayActions(t *testing.T) {
	counts, server := wireServer(t, wireOptions{stateful: true, callStatus: http.StatusNotFound})
	c := new(Client)
	for i := int32(1); i <= 2; i++ {
		_, err := c.Call(context.Background(), server, "change", nil)
		if !errors.Is(err, errSessionExpired) || counts.handshakes.Load() != i || counts.calls.Load() != i {
			t.Fatalf("err=%v attempt=%d handshakes=%d calls=%d", err, i, counts.handshakes.Load(), counts.calls.Load())
		}
	}
}

func TestMCPCancelledWaiterDoesNotCancelOtherRequests(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	counts, server := wireServer(t, wireOptions{stateful: true, onInit: func(ctx context.Context, n int32) {
		if n == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	}})
	var once sync.Once
	defer once.Do(func() { close(release) })
	c := new(Client)
	leader := make(chan error, 1)
	go func() { _, err := c.Call(context.Background(), server, "read", nil); leader <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("initialize did not start")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Call(ctx, server, "read", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
	once.Do(func() { close(release) })
	if err := <-leader; err != nil || counts.handshakes.Load() != 1 || counts.calls.Load() != 1 {
		t.Fatalf("leader err=%v initialize=%d calls=%d", err, counts.handshakes.Load(), counts.calls.Load())
	}
}

func TestMCPCancelledInitiatorDoesNotCancelSharedHandshake(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	counts, server := wireServer(t, wireOptions{stateful: true, onInit: func(ctx context.Context, n int32) {
		if n == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	}})
	var once sync.Once
	defer once.Do(func() { close(release) })
	c := new(Client)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := c.Call(ctx, server, "read", nil); first <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("initialize did not start")
	}
	second := make(chan error, 1)
	go func() { _, err := c.Call(context.Background(), server, "read", nil); second <- err }()
	cancel()
	select {
	case err := <-first:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled initiator: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("initiator blocked after cancellation")
	}
	once.Do(func() { close(release) })
	if err := <-second; err != nil || counts.handshakes.Load() != 1 || counts.notifications.Load() != 1 || counts.calls.Load() != 1 {
		t.Fatalf("second err=%v initialize=%d notifications=%d calls=%d", err, counts.handshakes.Load(), counts.notifications.Load(), counts.calls.Load())
	}
}

func TestMCPReclaimsExpiredUnrelatedSessions(t *testing.T) {
	_, server := wireServer(t, wireOptions{})
	c := &Client{sessions: map[string]*clientSession{
		"personal:stale": {expires: time.Now().Add(-time.Minute)},
		"personal:live":  {expires: time.Now().Add(time.Minute)},
	}}
	if _, err := c.Call(context.Background(), server, "read", nil); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sessions["personal:stale"] != nil || c.sessions["personal:live"] == nil || c.sessions[server.ID] == nil {
		t.Errorf("did not selectively prune the expired session: %v", c.sessions)
	}
}

func TestMCPColdListingsDoNotWaitInSeries(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	const servers = 3
	counts, remote := wireServer(t, wireOptions{onInit: func(ctx context.Context, n int32) {
		if n == servers {
			once.Do(func() { close(release) })
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
	}})
	defer once.Do(func() { close(release) })
	c := &Client{AI: testService(t)}
	ctx := context.Background()
	var items []External
	for i := range servers {
		item := remote
		item.ID, item.Name = fmt.Sprint(i), fmt.Sprintf("fixture%d", i)
		items = append(items, item)
	}
	if err := c.store(ctx, items); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	tools := c.Tools(ctx, "admin")
	t.Logf("tools=%d handshakes=%d pages=%d wait=%s", len(tools), counts.handshakes.Load(), counts.lists.Load(), time.Since(start))
	if len(tools) != servers || counts.handshakes.Load() != servers || counts.lists.Load() != servers {
		t.Fatal("one slow catalogue held up the other servers")
	}
	cached := c.Tools(ctx, "admin")
	for i, tool := range tools {
		if i >= len(cached) || cached[i].Name != tool.Name {
			t.Fatal("concurrency changed catalogue order")
		}
	}
	if counts.handshakes.Load() != servers || counts.lists.Load() != servers {
		t.Fatal("warm catalogue made extra requests")
	}
}

func TestMCPRemovedWhileQueuedDoesNotStartRequest(t *testing.T) {
	counts, server := wireServer(t, wireOptions{})
	c := &Client{listingSlots: make(chan struct{}, 1)}
	c.listingSlots <- struct{}{}
	// No catalogue is available yet, so the caller can leave while the
	// refresh waits behind another server.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = c.toolsNow(ctx, server)
	c.mu.Lock()
	refresh := c.refreshing[server.ID]
	c.mu.Unlock()
	if refresh == nil {
		t.Fatal("expected queued refresh")
	}
	c.forget(server.ID)
	<-c.listingSlots
	select {
	case <-refresh.done:
		if counts.handshakes.Load() != 0 {
			t.Fatal("sent request to removed server")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("removed refresh did not complete")
	}
}

func TestMCPChangesAndExpiryInvalidateHandshake(t *testing.T) {
	counts, server := wireServer(t, wireOptions{stateful: true})
	c := new(Client)
	ctx := context.Background()
	first, err := c.initialize(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	server.UpdatedAt = time.Now().UTC()
	next, err := c.initialize(ctx, server)
	if err != nil || first.id == next.id {
		t.Fatalf("same session after update: %v", err)
	}
	c.expireSession(server.ID, first)
	if current, err := c.initialize(ctx, server); err != nil || current != next {
		t.Fatal("stale expiry discarded replacement")
	}
	c.mu.Lock()
	next.expires = time.Now().Add(-time.Second)
	c.mu.Unlock()
	if _, err = c.Call(ctx, server, "read", nil); err != nil || counts.handshakes.Load() != 3 || counts.calls.Load() != 1 {
		t.Fatalf("expiry: %v, handshakes=%d calls=%d", err, counts.handshakes.Load(), counts.calls.Load())
	}
}

func TestMCPRefreshCannotPublishAnOlderConfiguration(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	counts, server := wireServer(t, wireOptions{stateful: true, list: func(w http.ResponseWriter, session, cursor string) any {
		if session == "1" {
			close(started)
			<-release
		}
		return map[string]any{"tools": []any{map[string]any{"name": "tool-" + session}}}
	}})
	var once sync.Once
	defer once.Do(func() { close(release) })
	c := &Client{AI: testService(t)}
	ctx := context.Background()
	if err := c.store(ctx, []External{server}); err != nil {
		t.Fatal(err)
	}
	oldDone := make(chan struct{})
	go func(original External) { defer close(oldDone); _, _ = c.toolsNow(ctx, original) }(server)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("listing did not start")
	}
	server.UpdatedAt = time.Now().UTC()
	if err := c.store(ctx, []External{server}); err != nil {
		t.Fatal(err)
	}
	c.forget(server.ID)
	fresh, err := c.toolsNow(ctx, server)
	once.Do(func() { close(release) })
	<-oldDone
	if err != nil || len(fresh.tools) != 1 || fresh.tools[0].Name != "tool-2" {
		t.Fatalf("new config saw stale list: %v %v", fresh.tools, err)
	}
	current, err := c.toolsNow(ctx, server)
	if err != nil || len(current.tools) != 1 || current.tools[0].Name != "tool-2" || counts.lists.Load() != 2 {
		t.Fatalf("late old list was published: %v %v", current.tools, err)
	}
}
