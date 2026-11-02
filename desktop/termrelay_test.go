//go:build windows

package main

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeShells is a panel whose terminal socket says opened, echoes input and
// counts how many shells were started and ended.
type fakeShells struct {
	started, ended atomic.Int32
	origin         atomic.Value
	cookie         atomic.Value
}

func (f *fakeShells) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	f.origin.Store(request.Header.Get("Origin"))
	f.cookie.Store(request.Header.Get("Cookie"))
	f.started.Add(1)
	defer f.ended.Add(1)
	_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"opened","transport":"Agent"}`))
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if string(data) == "exit" {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"exit"}`))
			return
		}
		_ = conn.WriteMessage(websocket.TextMessage, data)
	}
}

func relayPage(t *testing.T, g *Gateway, query string) *websocket.Conn {
	t.Helper()
	conn, err := relayDial(g, query)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func relayDial(g *Gateway, query string) (*websocket.Conn, error) {
	header := http.Header{"Origin": {g.origin}}
	header.Set("Cookie", g.cookieName+"="+g.secret)
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+g.host+"/ws/v8/terminal?"+query, header)
	return conn, err
}

func readText(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// readOpened skips the replay marker a page can get if the shell opened first.
func readOpened(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	got := readText(t, conn)
	if strings.Contains(got, "relay-replay") {
		got = readText(t, conn)
	}
	if !strings.Contains(got, "opened") {
		t.Fatalf("expected opened, got %q", got)
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(what)
}

func TestTerminalKeepsItsShellWhenThePageMoves(t *testing.T) {
	shells := &fakeShells{}
	g, _, _ := gatewayFixture(t, shells)
	first := relayPage(t, g, "hostId=h1&relay=relay-0001")
	readOpened(t, first)
	if err := first.WriteMessage(websocket.TextMessage, []byte("printed before the move")); err != nil {
		t.Fatal(err)
	}
	readText(t, first)
	first.Close()

	second := relayPage(t, g, "hostId=h1&relay=relay-0001")
	want := []string{"relay-replay", "opened", "printed before the move"}
	for _, text := range want {
		if got := readText(t, second); !strings.Contains(got, text) {
			t.Fatalf("got %q, want %q", got, text)
		}
	}
	if err := second.WriteMessage(websocket.TextMessage, []byte("after")); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, second); got != "after" {
		t.Fatalf("after the move: %q", got)
	}
	if shells.started.Load() != 1 || shells.ended.Load() != 0 {
		t.Fatalf("started %d ended %d", shells.started.Load(), shells.ended.Load())
	}
	if origin := shells.origin.Load(); origin != g.panel.URL {
		t.Fatalf("origin %v", origin)
	}
}

func TestTerminalEarlierPageIsToldItsShellMoved(t *testing.T) {
	shells := &fakeShells{}
	g, _, _ := gatewayFixture(t, shells)
	first := relayPage(t, g, "hostId=h1&relay=relay-0005")
	readOpened(t, first)
	second := relayPage(t, g, "hostId=h1&relay=relay-0005")
	readOpened(t, second)
	if got := readText(t, first); !strings.Contains(got, "relay-moved") {
		t.Fatalf("got %q", got)
	}
	if err := second.WriteMessage(websocket.TextMessage, []byte("still here")); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, second); got != "still here" {
		t.Fatalf("after the takeover: %q", got)
	}
}

func TestTerminalShellEndsWhenThePageSaysSo(t *testing.T) {
	shells := &fakeShells{}
	g, _, _ := gatewayFixture(t, shells)
	page := relayPage(t, g, "hostId=h1&relay=relay-0002")
	readOpened(t, page)
	_ = page.WriteMessage(websocket.TextMessage, []byte(`{"type":"relay-close"}`))
	waitFor(t, "shell kept running", func() bool { return shells.ended.Load() == 1 })
	waitFor(t, "relay kept", func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		return len(g.relays) == 0
	})
}

func TestTerminalPageIsToldWhenTheShellEnds(t *testing.T) {
	shells := &fakeShells{}
	g, _, _ := gatewayFixture(t, shells)
	page := relayPage(t, g, "hostId=h1&relay=relay-0003")
	readOpened(t, page)
	_ = page.WriteMessage(websocket.TextMessage, []byte("exit"))
	if got := readText(t, page); !strings.Contains(got, "exit") {
		t.Fatalf("got %q", got)
	}
	_ = page.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := page.ReadMessage(); err == nil {
		t.Fatal("page socket left open after the shell ended")
	}
	// The same name then starts a new shell instead of replaying the old one.
	next := relayPage(t, g, "hostId=h1&relay=relay-0003")
	readOpened(t, next)
	waitFor(t, "second shell", func() bool { return shells.started.Load() == 2 })
}

func TestTerminalRelayRefusesOutsidersAndOtherHosts(t *testing.T) {
	shells := &fakeShells{}
	g, _, _ := gatewayFixture(t, shells)
	page := relayPage(t, g, "hostId=h1&relay=relay-0004")
	readOpened(t, page)
	if _, _, err := websocket.DefaultDialer.Dial("ws://"+g.host+"/ws/v8/terminal?hostId=h1&relay=relay-0004", http.Header{"Origin": {g.origin}}); err == nil {
		t.Fatal("no gateway cookie, still attached")
	}
	if _, err := relayDial(g, "hostId=h2&relay=relay-0004"); err == nil {
		t.Fatal("attached to another host's shell")
	}
	if _, err := relayDial(g, "hostId=h1&relay=x"); err == nil {
		t.Fatal("bad name accepted")
	}
	if shells.started.Load() != 1 {
		t.Fatalf("started %d", shells.started.Load())
	}
}

func TestTerminalHistoryKeepsTheEndWithinItsLimit(t *testing.T) {
	relay := &termRelay{}
	chunk := make([]byte, relayHistoryLimit/4)
	for i := 0; i < 10; i++ {
		relay.remember(relayFrame{websocket.TextMessage, append([]byte{byte(i)}, chunk...)})
	}
	if relay.size > relayHistoryLimit {
		t.Fatalf("kept %d bytes", relay.size)
	}
	if last := relay.history[len(relay.history)-1]; last.data[0] != 9 {
		t.Fatal("lost the newest output")
	}
}
