package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestDesktopSessionResponseNeverContainsCredentialOrTarget(t *testing.T) {
	session := remote.Session{ID: "opaque", HostID: "host-1", Protocol: remote.ProtocolVNC, Provider: "vnc", Status: "connecting", WebSocketPath: "/ws/v8/desktop/opaque", Target: "127.0.0.1:5900", Credential: remote.Credential{Username: "root", Password: "secret"}, CreatedAt: time.Unix(1, 0), ExpiresAt: time.Unix(2, 0)}
	body, err := json.Marshal(mapDesktopSession(session))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, "secret") || strings.Contains(text, "127.0.0.1") || strings.Contains(text, "root") {
		t.Fatalf("desktop response leaked sensitive data: %s", text)
	}
}
