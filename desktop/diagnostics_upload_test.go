//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"testing"
)

func TestDiagnosticsRouteAsksEveryTimeAndGivesTheRedactedZip(t *testing.T) {
	gateway, client, _ := gatewayFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	gateway.diagnostics = func() (string, map[string]string) {
		return "Server Panel test\npanel-1-address-1 https://panel.example:8443\n", map[string]string{"https://panel.example:8443": "panel-1-address-1"}
	}
	allow := false
	asked := 0
	gateway.allow = func(capability, detail string) bool { asked++; return capability == "diagnostics" && allow }
	get := func() (*http.Response, []byte) {
		response, err := client.Get(gateway.origin + "/__local/diagnostics")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response, body
	}
	if response, _ := get(); response.StatusCode != http.StatusForbidden {
		t.Fatalf("refused: %d", response.StatusCode)
	}
	allow = true
	response, body := get()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("allowed: %d %v", response.StatusCode, response.Header)
	}
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(archive.File) == 0 || archive.File[0].Name != "summary.txt" {
		t.Fatalf("zip: %v", err)
	}
	if asked != 2 {
		t.Fatalf("asked %d times, want every time", asked)
	}
	gateway.diagnostics = nil
	if response, _ := get(); response.StatusCode != http.StatusForbidden || asked != 2 {
		t.Fatalf("a gateway without the collector: %d, asked %d", response.StatusCode, asked)
	}
}
