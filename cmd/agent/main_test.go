package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigAcceptsUTF8BOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := append([]byte{0xef, 0xbb, 0xbf}, []byte(`{"panelUrl":"https://panel.example.test","agentId":"agent-1","hostId":"host-1","credential":"secret","agentVersion":"test"}`)...)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(path)
	if err != nil {
		t.Fatalf("load BOM-prefixed config: %v", err)
	}
	if config.PanelURL != "https://panel.example.test" || config.AgentID != "agent-1" || config.HostID != "host-1" {
		t.Fatalf("unexpected config: %+v", config)
	}
}
