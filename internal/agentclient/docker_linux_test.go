//go:build linux

package agentclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
)

func TestDockerRequestUsesClosedArgumentVocabulary(t *testing.T) {
	cases := []struct {
		name string
		in   protocol.DockerRequest
		want []string
	}{
		{name: "containers", in: protocol.DockerRequest{Action: "containers"}, want: []string{"ps", "-a", "--format", dockerservice.ContainerListFormat}},
		{name: "logs", in: protocol.DockerRequest{Action: "logs", ContainerID: "web-1", Tail: 50}, want: []string{"logs", "--tail", "50", "web-1"}},
		{name: "inspect", in: protocol.DockerRequest{Action: "inspect", ContainerID: "web-1"}, want: []string{"inspect", "--format", "{{json .}}", "web-1"}},
		{name: "compose", in: protocol.DockerRequest{Action: "compose_ps", ComposeFile: "/opt/server-panel/compose/deployments/task-1/compose.yml"}, want: []string{"-f", "/opt/server-panel/compose/deployments/task-1/compose.yml", "ps", "--all", "--format", "json"}},
		{name: "compose pull", in: protocol.DockerRequest{Action: "compose_pull", ComposeFile: "/opt/server-panel/compose/deployments/task-1/compose.yml", Confirm: true}, want: []string{"-f", "/opt/server-panel/compose/deployments/task-1/compose.yml", "pull"}},
		{name: "compose start", in: protocol.DockerRequest{Action: "compose_start", ComposeFile: "/opt/server-panel/compose/deployments/task-1/compose.yml", Confirm: true}, want: []string{"-f", "/opt/server-panel/compose/deployments/task-1/compose.yml", "start"}},
		{name: "compose stop", in: protocol.DockerRequest{Action: "compose_stop", ComposeFile: "/opt/server-panel/compose/deployments/task-1/compose.yml", Confirm: true}, want: []string{"-f", "/opt/server-panel/compose/deployments/task-1/compose.yml", "stop"}},
		{name: "compose restart", in: protocol.DockerRequest{Action: "compose_restart", ComposeFile: "/opt/server-panel/compose/deployments/task-1/compose.yml", Confirm: true}, want: []string{"-f", "/opt/server-panel/compose/deployments/task-1/compose.yml", "restart"}},
	}
	for _, testCase := range cases {
		if err := dockerservice.ValidateRequest(testCase.in); err != nil {
			t.Fatalf("%s request validation: %v", testCase.name, err)
		}
		got := dockerArgs(testCase.in)
		if len(got) != len(testCase.want) {
			t.Fatalf("%s args = %#v, want %#v", testCase.name, got, testCase.want)
		}
		for i := range got {
			if got[i] != testCase.want[i] {
				t.Fatalf("%s args = %#v, want %#v", testCase.name, got, testCase.want)
			}
		}
	}
	if err := dockerservice.ValidateRequest(protocol.DockerRequest{Action: "logs", ContainerID: "web;id"}); err == nil {
		t.Fatal("shell metacharacter was accepted as a container identifier")
	}
	if args := dockerArgs(protocol.DockerRequest{Action: "echo arbitrary command"}); args != nil {
		t.Fatalf("unknown action produced executable args: %#v", args)
	}
}

func TestDockerCreateUsesDockerCompatibleNoNewPrivilegesSyntax(t *testing.T) {
	request := protocol.DockerRequest{Action: "create", Confirm: true, ContainerName: "server-panel-acceptance-safe", ImageRef: "alpine:3.20", CommandProfile: dockerservice.AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 64}
	if err := dockerservice.ValidateRequest(request); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(dockerArgs(request), " ")
	if !strings.Contains(joined, "--security-opt no-new-privileges ") || strings.Contains(joined, "no-new-privileges:") || strings.Contains(joined, "no-new-privileges=") {
		t.Fatalf("Docker create has incompatible no-new-privileges syntax: %s", joined)
	}
}

func TestAgentDockerRequestUsesConfiguredComposeRoots(t *testing.T) {
	root := t.TempDir()
	compose := filepath.Join(root, "compose.yml")
	if err := os.WriteFile(compose, []byte("services: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PANEL_AGENT_DOCKER_COMPOSE_ROOTS", root)
	if err := validateAgentDockerRequest(protocol.DockerRequest{Action: "compose_ps", ComposeFile: compose}); err != nil {
		t.Fatalf("configured compose root rejected at tunnel boundary: %v", err)
	}
}

func TestDockerOutputParsersBoundLogsAndRows(t *testing.T) {
	containers := parseContainers(`{"ID":"abc","Names":"web","Image":"nginx:latest","Status":"Up","Ports":"80/tcp","CreatedAt":"2026-08-22T00:00:00Z"}`)
	if len(containers) != 1 || containers[0].ContainerID != "abc" {
		t.Fatalf("containers = %#v", containers)
	}
	images := parseImages(`{"ID":"sha256:abc","Repository":"nginx","Tag":"latest","Size":"12MB","CreatedAt":"2026-08-22T00:00:00Z"}`)
	if len(images) != 1 || images[0].ImageID != "sha256:abc" {
		t.Fatalf("images = %#v", images)
	}
	lines := make([]byte, 0, dockerservice.MaxLogLines*2)
	for i := 0; i < dockerservice.MaxLogLines+100; i++ {
		lines = append(lines, 'x', '\n')
	}
	if got := len(splitDockerLogs(string(lines))); got != dockerservice.MaxLogLines {
		t.Fatalf("log lines = %d, want %d", got, dockerservice.MaxLogLines)
	}
}

func TestDockerInspectReturnsOnlySafeSummary(t *testing.T) {
	output := sanitizeDockerInspect(`{"Id":"abc","Name":"/web","Created":"2026-08-22T00:00:00Z","Config":{"Image":"nginx","Env":["API_KEY=secret-value"]},"State":{"Status":"running","Health":{"Status":"healthy"}},"NetworkSettings":{"Ports":{"80/tcp":[{"HostPort":"8080"}]}}}`)
	if output == "" || !strings.Contains(output, `"image":"nginx"`) || strings.Contains(output, "API_KEY") || strings.Contains(output, "secret-value") {
		t.Fatalf("inspect summary leaked or was empty: %s", output)
	}
}

func TestSafeDockerErrorIsBoundedAndSecretFree(t *testing.T) {
	for _, value := range []string{"password=secret-value", strings.Repeat("x", 600), "https://user:pass@example.invalid/image", "-----BEGIN PRIVATE KEY-----", "Bearer opaque-value", "vendor_payload=opaque-value"} {
		if got := safeDockerError(value); got != "docker operation failed" {
			t.Fatalf("sensitive docker error %q was returned as %q", value, got)
		}
	}
	if got := safeDockerError("Error response from daemon: network has active endpoints"); got != "docker network is in use; disconnect containers before removal" {
		t.Fatalf("in-use network error = %q", got)
	}
}

func TestHTTPHealthProbeUsesExpectedStatusWithoutReturningBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
		_, _ = writer.Write([]byte("password=must-not-cross-agent-boundary"))
	}))
	defer server.Close()
	response := runHTTPHealth(context.Background(), protocol.DockerRequest{Action: "health_http", HealthURL: server.URL, HealthMethod: "GET", ExpectedStatus: http.StatusNoContent, HealthTimeout: 5})
	if !response.Success || response.StatusCode != http.StatusNoContent || response.Output != "" || response.Error != "" {
		t.Fatalf("unexpected health response: %+v", response)
	}
}

func TestHTTPHealthProbeFailureIsStructuredAndBodyFree(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusServiceUnavailable)
		_, _ = writer.Write([]byte("token=must-not-cross-agent-boundary"))
	}))
	defer server.Close()
	response := runHTTPHealth(context.Background(), protocol.DockerRequest{Action: "health_http", HealthURL: server.URL, HealthMethod: "GET", ExpectedStatus: http.StatusOK, HealthTimeout: 5})
	if response.Success || response.StatusCode != http.StatusServiceUnavailable || response.Output != "" || response.Error != "health probe returned unexpected status" {
		t.Fatalf("unexpected failed health response: %+v", response)
	}
}

// Compose files outside the configured roots are allowed on purpose when they
// are standard compose files outside the protected system directories
// (managing existing Compose projects). A symlink is judged by its target, so
// it cannot reach a file the same request could not name directly.
func TestAgentComposePathJudgesSymlinkByTarget(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	t.Setenv("PANEL_AGENT_DOCKER_COMPOSE_ROOTS", root)
	write := func(name string) string {
		path := filepath.Join(outside, name)
		if err := os.WriteFile(path, []byte("services: {}"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(name, target string) string {
		path := filepath.Join(root, name)
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		return path
	}
	valid := func(file string) bool {
		return agentComposePathValid(protocol.DockerRequest{Action: "compose_ps", ComposeFile: file})
	}
	if valid(link("other.yml", write("other.yml"))) {
		t.Fatal("symlink to a non-compose file outside the configured root was accepted")
	}
	if valid(link("passwd.yml", "/etc/passwd")) {
		t.Fatal("symlink to a system file was accepted")
	}
	if valid(link("missing.yml", filepath.Join(outside, "missing", "compose.yml"))) {
		t.Fatal("dangling compose symlink was accepted")
	}
	target := write("compose.yml")
	if valid(target) != valid(link("compose.yml", target)) {
		t.Fatal("symlink was not judged by its target")
	}
}
