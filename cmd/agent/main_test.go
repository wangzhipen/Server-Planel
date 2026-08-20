package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfigAcceptsUTF8BOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := append([]byte{0xef, 0xbb, 0xbf}, []byte(`{"panelUrl":"http://panel.example.test","agentId":"agent-1","hostId":"host-1","credential":"secret","agentVersion":"test"}`)...)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(path)
	if err != nil {
		t.Fatalf("load BOM-prefixed config: %v", err)
	}
	if config.PanelURL != "http://panel.example.test" || config.AgentID != "agent-1" || config.HostID != "host-1" {
		t.Fatalf("unexpected config: %+v", config)
	}
}

func TestUpdatePanelURLPreservesEnrollmentAndRemovesLegacyTLSFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"panelUrl":"https://old-panel.example.test","agentId":"agent-1","hostId":"host-1","credential":"secret","agentVersion":"test","caFile":"old-ca.pem","spkiPin":"old-pin"}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := migratePanelURL(path, "http://panel.example.test"); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.PanelURL != "http://panel.example.test" || config.AgentID != "agent-1" || config.HostID != "host-1" || config.Credential != "secret" {
		t.Fatalf("unexpected migrated config: %+v", config)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "caFile") || strings.Contains(string(raw), "spkiPin") {
		t.Fatalf("legacy TLS fields remained in config: %s", raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeTokenHandlesWhitespaceCRLFAndBOM(t *testing.T) {
	const want = "tok_en-abc123"
	cases := []string{
		want,                                  // plain
		"  " + want + "  ",                   // spaces
		want + "\n",                          // LF
		want + "\r\n",                        // CRLF
		"\ufeff" + want,                      // UTF-8 BOM
		"\ufeff  " + want + " \r\n",          // BOM + spaces + CRLF
	}
	for _, in := range cases {
		if got := normalizeToken(in); got != want {
			t.Fatalf("normalizeToken(%q)=%q want %q", in, got, want)
		}
	}
}
