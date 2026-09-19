package ai

import (
	"strings"
	"testing"
	"time"
)

func TestAIContextEnvelopeCarriesBoundedScopeAndEvidence(t *testing.T) {
	value := newAIContext("u1", "admin", "h1", "docker", strings.Repeat("x", 20000), time.Date(2026, 9, 16, 0, 0, 0, 0, time.UTC))
	encoded, err := encodeAIContext(value)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(encoded, `"currentPage":"docker"`) || !strings.Contains(encoded, `"hostId":"h1"`) || len(value.Evidence) != 12000 {
		t.Fatalf("unexpected context envelope: %s", encoded[:min(len(encoded), 180)])
	}
}

func TestAIContextExtractsCapabilityAndResourceScopeWithoutLeakingControlChars(t *testing.T) {
	evidence := "host=web-01 os=linux currentTaskId=task-42 currentAlertId=alert-7 currentAppId=app-3 currentContainerId=container-9\n" +
		"agent: status=online version=1.0\nagent capability: remoteDesktopSupported=true protocols=[vnc,rdp]\n"
	value := newAIContext("u1\nsecret", "admin", "h1", "docker", evidence, time.Now())
	if value.UserID != "u1secret" || value.HostName != "web-01" || value.HostOS != "linux" || value.HostOnline == nil || !*value.HostOnline {
		t.Fatalf("identity fields = %#v", value)
	}
	if value.CurrentTaskID != "task-42" || value.CurrentAlertID != "alert-7" || value.CurrentAppID != "app-3" || value.CurrentContainerID != "container-9" {
		t.Fatalf("resource scope = %#v", value)
	}
	want := map[string]bool{"remote_desktop": true, "remote_desktop:vnc": true, "remote_desktop:rdp": true}
	for _, capability := range value.HostCapabilities {
		delete(want, capability)
	}
	if len(want) != 0 {
		t.Fatalf("capabilities = %#v missing %#v", value.HostCapabilities, want)
	}
}
