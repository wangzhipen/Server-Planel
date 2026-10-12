package docker

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestNormalizeMirrors(t *testing.T) {
	got, err := NormalizeMirrors([]string{" https://docker.m.daocloud.io/ ", "https://docker.m.daocloud.io", "http://10.0.0.5:5000", ""})
	if err != nil || strings.Join(got, ",") != "https://docker.m.daocloud.io,http://10.0.0.5:5000" {
		t.Fatalf("got %v err %v", got, err)
	}
	for _, bad := range []string{"ftp://x", "https://user:pw@x", "https://x/?a=1", "docker.m.daocloud.io", "https://x;rm -rf /", "https://"} {
		if _, err := NormalizeMirrors([]string{bad}); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
	if _, err := NormalizeMirrors(make([]string, MaxRegistryMirrors+1)); err == nil {
		t.Fatal("too many mirrors must be rejected")
	}
}

func TestMergeRegistryMirrorsKeepsOtherKeys(t *testing.T) {
	merged, err := MergeRegistryMirrors([]byte(`{"log-driver":"journald","registry-mirrors":["https://old"]}`), []string{"https://new"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(merged), `"log-driver": "journald"`) || !strings.Contains(string(merged), `"https://new"`) || strings.Contains(string(merged), "old") {
		t.Fatalf("merged = %s", merged)
	}
	cleared, _ := MergeRegistryMirrors(merged, nil)
	if strings.Contains(string(cleared), "registry-mirrors") || len(ConfiguredMirrors(cleared)) != 0 {
		t.Fatalf("cleared = %s", cleared)
	}
	if _, err := MergeRegistryMirrors([]byte("{broken"), []string{"https://x"}); err == nil {
		t.Fatal("invalid JSON must not be overwritten")
	}
	if fresh, _ := MergeRegistryMirrors(nil, []string{"https://x"}); strings.Join(ConfiguredMirrors(fresh), ",") != "https://x" {
		t.Fatalf("fresh = %s", fresh)
	}
}

func TestParseRegistryMirrorsOutput(t *testing.T) {
	response := ParseRegistryMirrorsOutput("__CONFIG__\n{\"registry-mirrors\":[\"https://a\"]}\n__ACTIVE__\n[\"https://a/\"]\n__SYSCONFIG__\n")
	if !response.Success || response.RestartRequired || len(response.ActiveMirrors) != 1 || response.Output != "" {
		t.Fatalf("response = %#v", response)
	}
	response = ParseRegistryMirrorsOutput("__CONFIG__\n{\"registry-mirrors\":[\"https://a\",\"https://b\"]}\n__ACTIVE__\nnull\n__SYSCONFIG__\nOPTIONS='--registry-mirror=https://c'\n")
	if !response.RestartRequired || response.Output == "" {
		t.Fatalf("response = %#v", response)
	}
}

func TestPullReferenceAndErrors(t *testing.T) {
	if ref, err := ValidPullReference("nginx"); err != nil || ref != "nginx:latest" {
		t.Fatalf("ref=%q err=%v", ref, err)
	}
	if ref, err := ValidPullReference("registry.example.com:5000/team/app"); err != nil || ref != "registry.example.com:5000/team/app:latest" {
		t.Fatalf("ref=%q err=%v", ref, err)
	}
	for _, bad := range []string{"", "nginx;id", "https://x/y:1", "../x:1"} {
		if _, err := ValidPullReference(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
	if message := FriendlyPullError("error pulling image configuration: unsupported manifest media type and no default available: application/vnd.oci.image.index.v1+json"); !strings.Contains(message, "OCI") {
		t.Fatalf("message = %s", message)
	}
	if message := FriendlyPullError("Get https://registry-1.docker.io/v2/: net/http: TLS handshake timeout"); !strings.Contains(message, "mirror") {
		t.Fatalf("message = %s", message)
	}
}

func TestRegistryActionsValidation(t *testing.T) {
	cases := []struct {
		request protocol.DockerRequest
		ok      bool
	}{
		{protocol.DockerRequest{Action: "registry_mirrors"}, true},
		{protocol.DockerRequest{Action: "registry_mirrors_set", Mirrors: []string{"https://x"}}, false},
		{protocol.DockerRequest{Action: "registry_mirrors_set", Mirrors: []string{"https://x"}, Confirm: true}, true},
		{protocol.DockerRequest{Action: "registry_mirrors_set", Mirrors: []string{"x"}, Confirm: true}, false},
		{protocol.DockerRequest{Action: "image_pull", ImageRef: "nginx:1.25-alpine", Confirm: true}, true},
		{protocol.DockerRequest{Action: "image_pull", ImageRef: "nginx:1.25-alpine"}, false},
		{protocol.DockerRequest{Action: "image_pull", ImageRef: "nginx;id", Confirm: true}, false},
	}
	for _, item := range cases {
		err := ValidateRequest(item.request)
		if (err == nil) != item.ok {
			t.Fatalf("%#v: err=%v", item.request, err)
		}
	}
	if RegistryActionTimeout("image_pull") != ImagePullTimeout || RegistryActionTimeout("status") != 0 {
		t.Fatal("timeouts")
	}
}

func TestPullFailureExplainsLegacyDaemons(t *testing.T) {
	timeout := "Get https://registry-1.docker.io/v2/: net/http: request canceled while waiting for connection (Client.Timeout exceeded while awaiting headers)"
	if message := PullFailure(timeout, "1.13.1\n"); !strings.HasPrefix(message, PullFailurePrefix) || !strings.Contains(message, "OCI") || !strings.Contains(message, "1.13.1") {
		t.Fatalf("message = %s", message)
	}
	if message := PullFailure(timeout, "24.0.7"); strings.Contains(message, "OCI") || !strings.Contains(message, "mirror") {
		t.Fatalf("message = %s", message)
	}
}
