package main

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeSaysWhyItCouldNotConnect(t *testing.T) {
	if got := unreachableWhy(&net.DNSError{Err: "no such host", Name: "nosuch.invalid", IsNotFound: true}); got != "dns" {
		t.Fatalf("dns = %q", got)
	}
	if got := unreachableWhy(errors.New("dial tcp 127.0.0.1:9: connectex: No connection could be made because the target machine actively refused it.")); got != "refused" {
		t.Fatalf("refused = %q", got)
	}
	if got := unreachableWhy(errors.New("Get \"https://10.255.255.1:8443/login\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)")); got != "timeout" {
		t.Fatalf("timeout = %q", got)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + listener.Addr().String()
	listener.Close()
	if code, _ := probePanel(closed, ""); code != "unreachable" || probeReason(closed, code) != "refused" {
		t.Fatalf("closed port = %q %q", code, probeReason(closed, code))
	}
}

func TestPlainHTTPToAnHTTPSPortIsNamed(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Api-Version", "8")
	}))
	defer server.Close()
	plain := "http://" + strings.TrimPrefix(server.URL, "https://")
	if code, _ := probePanel(plain, ""); code != "httpsOnly" {
		t.Fatalf("code = %q", code)
	}
}
