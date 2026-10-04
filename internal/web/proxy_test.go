package web

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var captchaChallengePattern = regexp.MustCompile(`name="captcha_challenge" value="([a-f0-9]+)"`)

func validLoginForm(t *testing.T, server http.Handler, remoteAddr, forwardedFor string) url.Values {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/login", nil)
	request.RemoteAddr = remoteAddr
	if forwardedFor != "" {
		request.Header.Set("X-Forwarded-For", forwardedFor)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	body, _ := io.ReadAll(response.Result().Body)
	match := captchaChallengePattern.FindSubmatch(body)
	if response.Code != http.StatusOK || len(match) != 2 {
		t.Fatalf("login form did not contain a usable captcha: status=%d body=%s", response.Code, body)
	}
	return url.Values{"username": {"admin"}, "password": {"correct-password"}, "captcha_challenge": {string(match[1])}, "captcha_answer": {"ABCDE"}}
}

func TestTrustedProxyPolicyRejectsInvalidEntries(t *testing.T) {
	if _, err := ParseTrustedProxyPolicy("proxy.example.test"); err == nil {
		t.Fatal("hostname proxy allowlist entry must fail")
	}
}

func TestTrustedProxyPolicyUsesForwardedClientAddressOnlyFromTrustedPeer(t *testing.T) {
	policy, err := ParseTrustedProxyPolicy("10.44.0.0/16, 2001:db8::1")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "http://panel.example/login", nil)
	request.RemoteAddr = "10.44.2.9:8443"
	request.Header.Set("X-Forwarded-For", "198.51.100.45, 10.44.2.9")
	if policy.ClientAddress(request) != "198.51.100.45" {
		t.Fatalf("trusted forwarded client address was not accepted: client=%q", policy.ClientAddress(request))
	}

	request.RemoteAddr = "198.51.100.200:443"
	if policy.ClientAddress(request) != "198.51.100.200" {
		t.Fatalf("untrusted forwarded client address was accepted: client=%q", policy.ClientAddress(request))
	}
}

func TestLoginUsesForwardedHTTPSOnlyFromTrustedProxy(t *testing.T) {
	services := NewTestServices()
	policy, err := ParseTrustedProxyPolicy("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	services.ProxyPolicy = policy
	server := NewServer(services)
	for _, test := range []struct {
		name       string
		remoteAddr string
		proto      string
		secure     bool
	}{
		{name: "trusted https proxy", remoteAddr: "10.8.0.2:1234", proto: "https", secure: true},
		{name: "trusted http proxy", remoteAddr: "10.8.0.2:1234", proto: "http", secure: false},
		{name: "untrusted caller", remoteAddr: "198.51.100.20:1234", proto: "https", secure: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			form := validLoginForm(t, server, test.remoteAddr, "198.51.100.45, 10.8.0.2")
			request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.RemoteAddr = test.remoteAddr
			request.Header.Set("X-Forwarded-For", "198.51.100.45, 10.8.0.2")
			request.Header.Set("X-Forwarded-Proto", test.proto)
			response := httptest.NewRecorder()
			server.ServeHTTP(response, request)
			cookies := response.Result().Cookies()
			if response.Code != http.StatusFound || len(cookies) != 1 || cookies[0].Secure != test.secure {
				secure := len(cookies) == 1 && cookies[0].Secure
				t.Fatalf("login cookie secure=%v want=%v: response %d, cookies %#v body=%s", secure, test.secure, response.Code, cookies, response.Body.String())
			}
		})
	}
}

func TestLoginUsesSecureCookieForDirectTLS(t *testing.T) {
	server := NewServer(NewTestServices())
	form := validLoginForm(t, server, "192.0.2.1:1234", "")
	request := httptest.NewRequest(http.MethodPost, "https://panel.example/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.TLS = &tls.ConnectionState{}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	cookies := response.Result().Cookies()
	if response.Code != http.StatusFound || len(cookies) != 1 || !cookies[0].Secure {
		t.Fatalf("direct TLS login cookie secure=%v: response %d, cookies %#v", len(cookies) == 1 && cookies[0].Secure, response.Code, cookies)
	}
}
