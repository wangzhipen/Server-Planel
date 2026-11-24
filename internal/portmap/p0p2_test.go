package portmap

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestUpdateHotSwapAllowFromAndTTLAndDisableAll(t *testing.T) {
	upstream := greetServer(t)
	var dialed []string
	svc := newService(t, upstream, &dialed)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	admin := hosts.User{ID: "u-admin", Role: "admin"}

	created, err := svc.Create(admin, Input{
		HostID:         "host-1",
		Name:           "SSH Tunnel",
		TargetHost:     "127.0.0.1",
		TargetPort:     22,
		AllowFrom:      []string{"203.0.113.5/32"}, // initially rejects 127.0.0.1
		RateLimitKbps:  512,
		IdleTimeoutSec: 120,
		MaxFlows:       16,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	t.Cleanup(func() { _ = svc.Delete(admin, created.ID) })

	// 127.0.0.1 should be rejected and logged in Events
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", stringFromInt(created.ListenPort)), time.Second)
	if err == nil {
		_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		buf := make([]byte, 16)
		_, _ = conn.Read(buf)
		_ = conn.Close()
	}
	time.Sleep(50 * time.Millisecond)

	events, err := svc.Events(admin, created.ID)
	if err != nil || len(events) == 0 || events[0].Action != "rejected" {
		t.Fatalf("expected rejected event in ring buffer, got err=%v events=%+v", err, events)
	}

	// Hot-swap allowFrom to include 127.0.0.1 and set new name + TTL
	newName := "SSH Updated"
	newAllow := []string{"127.0.0.1/32"}
	ttl := 60
	updated, err := svc.Update(admin, created.ID, UpdateInput{
		Name:       &newName,
		AllowFrom:  &newAllow,
		TTLMinutes: &ttl,
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.Name != newName || updated.ExpiresAt == nil {
		t.Fatalf("unexpected updated status: %+v", updated)
	}

	// Now 127.0.0.1 should be accepted without restarting listener
	conn2, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", stringFromInt(created.ListenPort)), time.Second)
	if err != nil {
		t.Fatalf("dial after hot-swap failed: %v", err)
	}
	_ = conn2.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 32)
	n, err := conn2.Read(buf)
	_ = conn2.Close()
	if err != nil || !strings.Contains(string(buf[:n]), "SSH-2.0-Fake") {
		t.Fatalf("expected banner after allowFrom hot-swap, got n=%d err=%v data=%q", n, err, string(buf[:n]))
	}

	// Simulate TTL expiration via relisten()
	past := time.Now().UTC().Add(-time.Minute)
	svc.mu.Lock()
	svc.rules[created.ID].mu.Lock()
	svc.rules[created.ID].rule.ExpiresAt = &past
	svc.rules[created.ID].mu.Unlock()
	svc.mu.Unlock()
	svc.relisten()

	list := svc.List(admin)
	if len(list) != 1 || list[0].Enabled || list[0].Listening {
		t.Fatalf("expected expired rule to be auto-disabled and stopped, got %+v", list)
	}

	// Re-enable then test DisableAll kill-switch
	enabled := true
	if _, err := svc.Update(admin, created.ID, UpdateInput{Enabled: &enabled, TTLMinutes: new(int)}); err != nil {
		t.Fatal(err)
	}
	nDisabled, err := svc.DisableAll(admin)
	if err != nil || nDisabled != 1 {
		t.Fatalf("DisableAll expected 1, got %d err=%v", nDisabled, err)
	}
}

func TestDomainProxyRoutingAuthAndErrors(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Backend-Host", r.Host)
		_, _ = w.Write([]byte("hello-from-intranet:" + r.URL.Path))
	}))
	defer backend.Close()
	backendAddr := strings.TrimPrefix(backend.URL, "http://")

	var dialed []string
	svc := newService(t, backendAddr, &dialed)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	admin := hosts.User{ID: "u-admin", Role: "admin"}

	created, err := svc.Create(admin, Input{
		HostID:     "host-1",
		Name:       "Blog Web",
		Mode:       "domain",
		Domains:    []string{"blog.panel.example.com"},
		TargetHost: "127.0.0.1",
		TargetPort: 3000,
		AllowFrom:  []string{"198.51.100.10/32"},
		AuthMode:   "basic",
		BasicUser:  "ops",
		BasicPass:  "secret123",
	})
	if err != nil {
		t.Fatalf("Create domain rule failed: %v", err)
	}
	if created.BasicPass != "" || !created.HasBasicAuth || !created.Listening {
		t.Fatalf("expected BasicPass redacted, HasBasicAuth=true, Listening=true; got %+v", created)
	}

	// Non-matching host should NOT be handled
	reqMiss := httptest.NewRequest(http.MethodGet, "http://panel.example.com/login", nil)
	recMiss := httptest.NewRecorder()
	if svc.ServeDomainHTTP(recMiss, reqMiss) {
		t.Fatal("non-matching host must return false")
	}

	// Matching host from disallowed IP -> 403
	reqDeny := httptest.NewRequest(http.MethodGet, "http://blog.panel.example.com/", nil)
	reqDeny.RemoteAddr = "203.0.113.99:50000"
	recDeny := httptest.NewRecorder()
	if !svc.ServeDomainHTTP(recDeny, reqDeny) || recDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed IP, got code=%d", recDeny.Code)
	}

	// Allowed IP without Basic Auth -> 401
	reqUnauth := httptest.NewRequest(http.MethodGet, "http://blog.panel.example.com/posts", nil)
	reqUnauth.RemoteAddr = "198.51.100.10:50001"
	recUnauth := httptest.NewRecorder()
	if !svc.ServeDomainHTTP(recUnauth, reqUnauth) || recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without basic auth, got code=%d", recUnauth.Code)
	}

	// Allowed IP with valid Basic Auth -> 200 proxied through Dial
	reqOK := httptest.NewRequest(http.MethodGet, "http://blog.panel.example.com/posts", nil)
	reqOK.RemoteAddr = "198.51.100.10:50002"
	reqOK.SetBasicAuth("ops", "secret123")
	recOK := httptest.NewRecorder()
	if !svc.ServeDomainHTTP(recOK, reqOK) || recOK.Code != http.StatusOK {
		t.Fatalf("expected 200, got code=%d body=%s", recOK.Code, recOK.Body.String())
	}
	if recOK.Body.String() != "hello-from-intranet:/posts" {
		t.Fatalf("unexpected proxied body: %q", recOK.Body.String())
	}

	// Dial failure -> styled 502 page
	svc.Dial = func(context.Context, hosts.User, hosts.Host, string, bool) (net.Conn, error) {
		return nil, errors.New("agent tunnel offline")
	}
	req502 := httptest.NewRequest(http.MethodGet, "http://blog.panel.example.com/", nil)
	req502.RemoteAddr = "198.51.100.10:50003"
	req502.SetBasicAuth("ops", "secret123")
	rec502 := httptest.NewRecorder()
	if !svc.ServeDomainHTTP(rec502, req502) || rec502.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on dial failure, got code=%d", rec502.Code)
	}

	if cfg := BuildNginxWildcardConfig("panel.example.com", "http://127.0.0.1:8080"); !strings.Contains(cfg, "server_name *.panel.example.com;") {
		t.Fatalf("unexpected nginx wildcard config: %s", cfg)
	}
}

func TestRateLimitedReader(t *testing.T) {
	data := bytes.Repeat([]byte("a"), 8192)
	r := &rateLimitedReader{
		ctx:    context.Background(),
		reader: bytes.NewReader(data),
		bucket: newTokenBucket(1024),
	}
	out, err := io.ReadAll(r)
	if err != nil || len(out) != len(data) {
		t.Fatalf("rateLimitedReader failed: len=%d err=%v", len(out), err)
	}
}

func stringFromInt(v int) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}
