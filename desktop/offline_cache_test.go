//go:build windows

package main

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOfflineCacheableKeepsOnlyPageReads(t *testing.T) {
	for _, path := range []string{"/api/v8/hosts", "/api/v8/hosts/h1", "/api/v8/dashboard/operations", "/api/v8/alert-center/events", "/api/v8/session"} {
		if !offlineCacheable(http.MethodGet, path) {
			t.Errorf("%s not kept", path)
		}
	}
	for _, item := range []struct{ method, path string }{
		{http.MethodPost, "/api/v8/hosts"},
		{http.MethodGet, "/api/v8/hosts/h1/agent-token"},
		{http.MethodGet, "/api/v8/hosts/h1/credentials"},
		{http.MethodGet, "/api/v8/hostsevil"},
		{http.MethodGet, "/api/v8/settings"},
		{http.MethodGet, "/api/v8/alert-center/rules"},
	} {
		if offlineCacheable(item.method, item.path) {
			t.Errorf("%s %s kept", item.method, item.path)
		}
	}
}

func plainOfflineCache(t *testing.T) *offlineCache {
	identity := func(data []byte) ([]byte, error) { return data, nil }
	cache := &offlineCache{file: filepath.Join(t.TempDir(), "p.bin"), seal: identity, open: identity, store: offlineStore{Entries: map[string]offlineEntry{}}}
	return cache
}

func TestOfflineCacheIsPerLoginAndSurvivesARestart(t *testing.T) {
	cache := plainOfflineCache(t)
	cache.put("alice", "/api/v8/hosts", []byte(`{"hosts":[]}`), time.Now())
	if _, ok := cache.get("bob", "/api/v8/hosts"); ok {
		t.Fatal("another login read alice's copy")
	}
	cache.flush()
	again := &offlineCache{file: cache.file, seal: cache.seal, open: cache.open, store: offlineStore{Entries: map[string]offlineEntry{}}}
	again.load()
	if entry, ok := again.get("alice", "/api/v8/hosts"); !ok || string(entry.Body) != `{"hosts":[]}` {
		t.Fatalf("after restart: %+v %v", entry, ok)
	}
	// A new login starts a new copy.
	again.put("bob", "/api/v8/session", []byte(`{}`), time.Now())
	if _, ok := again.get("alice", "/api/v8/hosts"); ok {
		t.Fatal("alice's copy outlived bob's login")
	}
	again.forget()
	if _, ok := again.get("bob", "/api/v8/session"); ok {
		t.Fatal("forget kept answers")
	}
}

func TestOfflineCacheDropsOldAndOversizedAnswers(t *testing.T) {
	cache := plainOfflineCache(t)
	cache.put("a", "/big", make([]byte, offlineEntryLimit+1), time.Now())
	if _, ok := cache.get("a", "/big"); ok {
		t.Fatal("an oversized answer was kept")
	}
	cache.put("a", "/old", []byte("{}"), time.Now().Add(-offlineMaxAge-time.Hour))
	if _, ok := cache.get("a", "/old"); ok {
		t.Fatal("a week-old answer was served")
	}
	for index := 0; index < 10; index++ {
		cache.put("a", "/k"+string(rune('0'+index)), make([]byte, offlineEntryLimit), time.Now().Add(time.Duration(index)*time.Second))
	}
	if _, ok := cache.get("a", "/k0"); ok {
		t.Fatal("the oldest answer survived going over the total")
	}
	if _, ok := cache.get("a", "/k9"); !ok {
		t.Fatal("the newest answer was dropped")
	}
}

func TestGatewayServesTheLastAnswerWhenThePanelIsDown(t *testing.T) {
	var reads atomic.Int32
	panel := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/logout" {
			http.SetCookie(writer, &http.Cookie{Name: "sp_session", Value: "", Path: "/", MaxAge: -1})
			return
		}
		if request.URL.Path == "/auth/in" {
			http.SetCookie(writer, &http.Cookie{Name: "sp_session", Value: request.URL.Query().Get("as"), Path: "/"})
			return
		}
		reads.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"hosts":[{"id":"h1"}]}`)
	})
	gateway, client, server := gatewayFixture(t, panel)
	get := func(path string) (*http.Response, string) {
		response, err := client.Get(gateway.origin + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		return response, string(body)
	}
	get("/auth/in?as=alice")
	if response, body := get("/api/v8/hosts?group=a"); response.StatusCode != 200 || !strings.Contains(body, "h1") || response.Header.Get(headerCachedAt) != "" {
		t.Fatalf("online read: %d %s", response.StatusCode, body)
	}
	server.Close()
	response, body := get("/api/v8/hosts?group=a")
	if response.StatusCode != 200 || !strings.Contains(body, "h1") || response.Header.Get(headerCachedAt) == "" || response.Header.Get("X-Gateway-Error") != "unreachable" {
		t.Fatalf("offline read: %d %v %s", response.StatusCode, response.Header, body)
	}
	if response, _ := get("/api/v8/hosts?group=b"); response.StatusCode != http.StatusBadGateway {
		t.Fatalf("a read never made: %d", response.StatusCode)
	}
	if response, _ := get("/api/v8/settings"); response.StatusCode != http.StatusBadGateway {
		t.Fatalf("a read not kept: %d", response.StatusCode)
	}
	// Signing out on this computer drops the copy.
	gateway.forgetSession()
	if response, _ := get("/api/v8/hosts?group=a"); response.StatusCode != http.StatusBadGateway {
		t.Fatalf("after sign-out: %d", response.StatusCode)
	}
	if reads.Load() != 1 {
		t.Fatalf("panel reads %d", reads.Load())
	}
}

func TestGatewayDropsTheCopyWhenThePanelSignsOut(t *testing.T) {
	panel := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/auth/in":
			http.SetCookie(writer, &http.Cookie{Name: "sp_session", Value: "alice", Path: "/"})
		case "/logout":
			http.SetCookie(writer, &http.Cookie{Name: "sp_session", Value: "", Path: "/", MaxAge: -1})
		default:
			writer.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(writer, `{"ok":true}`)
		}
	})
	gateway, client, _ := gatewayFixture(t, panel)
	for _, path := range []string{"/auth/in", "/api/v8/session", "/logout"} {
		response, err := client.Get(gateway.origin + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
	}
	if gateway.offline.store.Login != "" || len(gateway.offline.store.Entries) != 0 {
		t.Fatalf("copy after sign-out: %+v", gateway.offline.store)
	}
}
