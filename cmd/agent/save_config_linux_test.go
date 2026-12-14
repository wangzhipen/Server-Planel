//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
)

// A Linux install leaves the config directory root-owned and read-only to
// the Agent while the file itself is the Agent's: switching to HTTPS must
// still save the new address (web02 kept failing with "permission denied").
func TestSaveConfigRewritesInPlaceWhenDirectoryIsReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := saveConfig(path, agentclient.Config{PanelURL: "http://panel:8080", Credential: "c"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := saveConfig(path, agentclient.Config{PanelURL: "https://panel:8443", Credential: "c"}); err != nil {
		t.Fatalf("save with a read-only directory: %v", err)
	}
	saved, err := loadConfig(path)
	if err != nil || saved.PanelURL != "https://panel:8443" {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
}
