package main

import (
	"strings"
	"testing"
	"time"

	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
)

func TestParseDirectFileRootsKeepsHostScopedAbsoluteValuesForRuntimeValidation(t *testing.T) {
	roots := parseDirectFileRoots("linux=/srv/panel| /var/www ;windows=C:/panel;ignored;linux=/tmp")
	if len(roots["linux"]) != 3 || roots["linux"][0] != "/srv/panel" || roots["linux"][1] != "/var/www" || roots["linux"][2] != "/tmp" {
		t.Fatalf("linux roots = %#v", roots["linux"])
	}
	if len(roots["windows"]) != 1 || roots["windows"][0] != "C:/panel" {
		t.Fatalf("windows roots = %#v", roots["windows"])
	}
}

func TestFormatAILogEntryExcludesUntrustedMessage(t *testing.T) {
	entry := logcenter.Entry{
		CreatedAt: time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC),
		Source:    "agent",
		Level:     "error",
		HostID:    "host-1",
		TaskID:    "task-1",
		Message:   "Authorization: Bearer sensitive-value",
	}
	context := formatAILogEntry(entry)
	if strings.Contains(context, entry.Message) || strings.Contains(context, "sensitive-value") {
		t.Fatalf("AI log context leaked message: %q", context)
	}
	for _, marker := range []string{"source=agent", "level=error", "hostId=host-1", "taskId=task-1"} {
		if !strings.Contains(context, marker) {
			t.Fatalf("AI log context missing %q: %q", marker, context)
		}
	}
}

func TestFormatAIDockerSnapshotIncludesOperationalContext(t *testing.T) {
	context := formatAIDockerSnapshot(dockerservice.Snapshot{
		Host:       dockerservice.Host{Installed: true, Running: true, DockerVersion: "28.0.1", ComposeVersion: "2.27.0", AccessMode: "agent", Status: "running"},
		Containers: []dockerservice.Container{{Name: "web", Image: "nginx:latest", Status: "Up (healthy)", Ports: "0.0.0.0:8080->80/tcp"}},
		Images:     []dockerservice.Image{{Repository: "nginx", Tag: "latest", Size: "187MB"}},
	}, 3)
	for _, marker := range []string{
		"containers=1", "images=1", "composeStatus=available", "health=healthy",
		"docker container: name=web", "image=nginx:latest", "ports=0.0.0.0:8080->80/tcp",
		"docker image: repository=nginx", "recentViewedEvents=3",
	} {
		if !strings.Contains(context, marker) {
			t.Fatalf("Docker AI context missing %q: %q", marker, context)
		}
	}
}

func TestFormatAIDockerSnapshotRedactsForbiddenMetadata(t *testing.T) {
	context := formatAIDockerSnapshot(dockerservice.Snapshot{
		Host:       dockerservice.Host{Installed: true, Running: true, DockerVersion: "password=hidden", ComposeVersion: "2.27", AccessMode: "agent", Status: "running"},
		Containers: []dockerservice.Container{{Name: "token=hidden", Image: "private key=hidden", Status: "env=hidden", Ports: "secret=hidden"}},
		Images:     []dockerservice.Image{{Repository: "api_key=hidden", Tag: "latest", Size: "1MB"}},
	}, 0)
	lower := strings.ToLower(context)
	for _, forbidden := range []string{"password", "token", "secret", "private key", "api_key", "env="} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("Docker AI context leaked forbidden marker %q: %q", forbidden, context)
		}
	}
	if !strings.Contains(context, "[REDACTED]") {
		t.Fatalf("Docker AI context did not redact unsafe metadata: %q", context)
	}
}
