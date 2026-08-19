package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestTrustedProxyPolicyRejectsInvalidEntries(t *testing.T) {
	if _, err := ParseTrustedProxyPolicy("proxy.example.test"); err == nil {
		t.Fatal("hostname proxy allowlist entry must fail")
	}
}

func TestTrustedProxyPolicyHonorsClientAddressOnlyFromTrustedPeer(t *testing.T) {
	policy, err := ParseTrustedProxyPolicy("10.44.0.0/16, 2001:db8::1")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "http://panel.example/login", nil)
	request.RemoteAddr = "10.44.2.9:8443"
	request.Header.Set("X-Forwarded-For", "198.51.100.45, 10.44.2.9")
	if policy.ClientAddress(request) != "198.51.100.45" {
		t.Fatalf("trusted client address was not accepted: client=%q", policy.ClientAddress(request))
	}

	request.RemoteAddr = "198.51.100.200:443"
	if policy.ClientAddress(request) != "198.51.100.200" {
		t.Fatalf("untrusted forwarded client address was accepted: client=%q", policy.ClientAddress(request))
	}
}

func TestLoginUsesHTTPOnlyCookie(t *testing.T) {
	services := NewTestServices()
	policy, err := ParseTrustedProxyPolicy("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	services.ProxyPolicy = policy
	server := NewServer(services)
	form := url.Values{"username": {"admin"}, "password": {"correct-password"}}

	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.RemoteAddr = "10.8.0.2:1234"
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	cookies := response.Result().Cookies()
	if response.Code != http.StatusFound || len(cookies) != 1 || cookies[0].Secure {
		t.Fatalf("login HTTP cookie = response %d, cookies %#v", response.Code, cookies)
	}
}
