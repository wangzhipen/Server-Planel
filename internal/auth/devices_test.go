package auth

import (
	"context"
	"testing"
	"time"
)

type deviceFake struct {
	*sqliteStore
	seen map[string]map[string]time.Time
}

func (f *deviceFake) touchDevice(_ context.Context, userID, key string, now, cutoff time.Time) (bool, bool, error) {
	devices := f.seen[userID]
	if devices == nil {
		devices = map[string]time.Time{}
		f.seen[userID] = devices
	}
	for k, at := range devices {
		if at.Before(cutoff) {
			delete(devices, k)
		}
	}
	others := false
	for k := range devices {
		if k != key {
			others = true
		}
	}
	_, known := devices[key]
	devices[key] = now
	return !known, others, nil
}

func TestBrowserFamilyAndNetwork(t *testing.T) {
	cases := map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36 Edg/130.0": "Edge/Windows",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15":    "Safari/macOS",
		"Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0":                                                "Firefox/Linux",
		"Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Mobile Safari/537.36":              "Chrome/Android",
		"curl/8.4.0": "Script/Other",
		"":           "Other/Other",
	}
	for ua, want := range cases {
		if got := BrowserFamily(ua); got != want {
			t.Errorf("%q: %s, want %s", ua, got, want)
		}
	}
	for address, want := range map[string]string{"203.0.113.77": "203.0.113.0/24", "203.0.113.5:443": "203.0.113.0/24", "2001:db8:1:2::9": "2001:db8:1::/48", "nonsense": "nonsense"} {
		if got := AddressNetwork(address); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
}

func TestRememberDeviceTellsOnlyAboutNewDevices(t *testing.T) {
	ctx := context.Background()
	fake := &deviceFake{seen: map[string]map[string]time.Time{}}
	s := NewService(fake, time.Hour)
	now := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	chrome := "Mozilla/5.0 (Windows NT 10.0) Chrome/130.0 Safari/537.36"
	if s.RememberDevice(ctx, "u1", chrome, "198.51.100.10") {
		t.Fatal("the first sign-in ever is not news")
	}
	if s.RememberDevice(ctx, "u1", chrome, "198.51.100.200") {
		t.Fatal("another address in the same /24 is the same device")
	}
	if !s.RememberDevice(ctx, "u1", chrome, "192.0.2.1") {
		t.Fatal("a new network was not reported")
	}
	if !s.RememberDevice(ctx, "u1", "Mozilla/5.0 (X11; Linux x86_64) Firefox/130.0", "198.51.100.10") {
		t.Fatal("a new browser was not reported")
	}
	if s.RememberDevice(ctx, "u1", chrome, "192.0.2.9") {
		t.Fatal("a known device was reported again")
	}
	// After 90 days unused a device counts as new again.
	now = now.Add(91 * 24 * time.Hour)
	s.RememberDevice(ctx, "u1", chrome, "198.51.100.10")
	if !s.RememberDevice(ctx, "u1", chrome, "192.0.2.1") {
		t.Fatal("a device forgotten after 90 days was not reported")
	}
	if s.RememberDevice(ctx, "", chrome, "192.0.2.1") {
		t.Fatal("an empty account was reported")
	}
	plain := NewService(&deviceFake{}, time.Hour)
	plain.store = &sqliteStore{}
	if plain.RememberDevice(ctx, "u1", chrome, "192.0.2.1") {
		t.Fatal("a store without device memory reported a device")
	}
}
