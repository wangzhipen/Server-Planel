package agentclient

import (
	"path/filepath"
	"testing"
)

func TestLogShipDirPrefersTheAgentStateDirectory(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	state := t.TempDir()
	t.Setenv("SERVER_PANEL_AGENT_STATE_DIR", state)
	if got := logShipDir(config); got != filepath.Join(state, "logship") {
		t.Fatalf("state directory ignored: %s", got)
	}
	t.Setenv("SERVER_PANEL_AGENT_STATE_DIR", "relative/dir")
	if got := logShipDir(config); got != filepath.Join(filepath.Dir(config), "logship") {
		t.Fatalf("a relative state directory was used: %s", got)
	}
	t.Setenv("SERVER_PANEL_AGENT_STATE_DIR", "")
	if got := logShipDir(config); got != filepath.Join(filepath.Dir(config), "logship") {
		t.Fatalf("no fallback next to the configuration: %s", got)
	}
}
